package browser

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"time"

	"foxterm/internal/domain/browser"
	"foxterm/internal/infra/procenv"
)

// The browser that agents use is controlled through its debugging pipe only: two pipes that only
// FoxTerm and the browser hold, so that there is no port for another program to control it through.
// Messages of the Chrome DevTools Protocol are JSON, each ended by a zero byte. The browser ends by
// itself when the pipe closes, so also when FoxTerm ends suddenly.

const (
	// The ids from here on are those of the commands of FoxTerm. An agent may only use lower ones.
	ownIDs = 1 << 30

	startTimeout = 20 * time.Second
	callTimeout  = 5 * time.Second
	// How long a browser gets to end before something stronger is tried.
	closeTimeout = 5 * time.Second

	// maxMessage is the largest message of the browser that is read. The largest that agents need are
	// screenshots of whole pages, which are tens of megabytes.
	maxMessage = 128 << 20
)

var errBrowserGone = errors.New("The browser has ended.")

// inbound is a message of the browser. It has an ID if it answers a command, and else it is an event.
type inbound struct {
	ID        *int64          `json:"id"`
	Method    string          `json:"method"`
	SessionID string          `json:"sessionId"`
	Params    json.RawMessage `json:"params"`
	Result    json.RawMessage `json:"result"`
	Error     json.RawMessage `json:"error"`
}

// targetInfo is what the browser says about a tab, frame, or worker.
type targetInfo struct {
	TargetID string `json:"targetId"`
	Type     string `json:"type"`
	URL      string `json:"url"`
}

// controlled is one running browser that FoxTerm controls.
type controlled struct {
	cmd *exec.Cmd
	// to and from are the ends of FoxTerm of the two pipes.
	to, from *os.File
	// sites is the list of refused sites that the browser was started with, nil if there is none.
	sites Sites

	writeMu sync.Mutex

	mu      sync.Mutex
	nextID  int64
	waiting map[int64]chan inbound
	// pages is the address of each tab, frame, and worker, by the ID of the target.
	pages map[string]string
	// watched is the tab of each session of the protocol that FoxTerm has made to watch one, and
	// leaving the tabs that are on their way to something else than a website, or are there.
	watched map[string]string
	leaving map[string]bool
	// limit is the largest message of the browser that is read.
	limit int
	// client is the connected agent, nil if there is none.
	client *client
	// last is the session that connected last.
	last *Session
	// users are the sessions that have connected and have not ended, and opened means that the user has
	// opened a page in the browser too. panel is the one that shows the browser in the app, and ended
	// says why FoxTerm has closed it, for the panel. All are guarded by Bridge.mu.
	users  map[*Session]bool
	opened bool
	panel  *view
	ended  string
	// viewer is told what the browser says, for the panel. Guarded by mu.
	viewer *view
	// headless is a browser without a window, which the panel has started. private is one of a profile
	// that agents cannot use: it has no list of refused sites, and no agent may connect to it. Neither
	// changes.
	headless, private bool
	// closing is set as soon as the browser is to be closed, so that no agent connects to it any more.
	closing bool

	closeOnce sync.Once
	gone      chan struct{} // closed when nothing more can come through the pipe
	exited    chan struct{} // closed when the process has ended
	done      chan struct{} // closed when the bridge has also given the profile back
}

// startControlled starts b with the options, controlled through a pipe, and waits until it answers on
// it. env is the environment of the app, and limit the largest message of the browser that is read.
func startControlled(b browser.Browser, options []string, env []string, sites Sites, limit int) (*controlled, error) {
	cmd, to, from, err := startPiped(b.Path, options, []string{"about:blank"}, func(cmd *exec.Cmd) {
		// Nothing that reaches the output of the browser is kept: it can name the pages.
		cmd.Env = procenv.ShellEnv(env)
		// Not the folder that FoxTerm was started in, which Windows would keep the browser holding.
		if home, err := os.UserHomeDir(); err == nil {
			if info, err := os.Stat(home); err == nil && info.IsDir() {
				cmd.Dir = home
			}
		}
	})
	if err != nil {
		return nil, fmt.Errorf("Cannot start %s: %w", b.Name, err)
	}
	c := &controlled{
		cmd: cmd, to: to, from: from, sites: sites,
		waiting: map[int64]chan inbound{}, pages: map[string]string{},
		watched: map[string]string{}, leaving: map[string]bool{}, limit: limit, users: map[*Session]bool{},
		gone: make(chan struct{}), exited: make(chan struct{}), done: make(chan struct{}),
	}
	go func() {
		_ = cmd.Wait()
		close(c.exited)
		_ = to.Close()
		// A process that the browser has left behind may still hold the other end.
		select {
		case <-c.gone:
		case <-time.After(closeTimeout):
			_ = from.Close()
		}
	}()
	go c.read()
	_, err = c.call("", "Browser.getVersion", nil, startTimeout)
	if err == nil {
		// So that FoxTerm knows the address of every page, whatever the agent asks for. The filter
		// also asks for the tabs, which are left out otherwise.
		_, err = c.call("", "Target.setDiscoverTargets", map[string]any{"discover": true, "filter": []any{map[string]any{}}}, callTimeout)
	}
	if err != nil {
		go c.close()
		return nil, fmt.Errorf("FoxTerm cannot control %s. If a window of this profile is open, close it, then try again. (%w)", b.Name, err)
	}
	return c, nil
}

// post sends a command of FoxTerm itself without waiting for its answer, which is dropped.
func (c *controlled) post(sessionID, method string, params map[string]any) {
	c.mu.Lock()
	c.nextID++
	id := ownIDs + c.nextID
	c.mu.Unlock()
	message := map[string]any{"id": id, "method": method}
	if params != nil {
		message["params"] = params
	}
	if sessionID != "" {
		message["sessionId"] = sessionID
	}
	if data, err := json.Marshal(message); err == nil {
		_ = c.send(data, nil)
	}
}

// send writes one message. from is the agent that it comes from, nil for FoxTerm itself: once an agent
// is cut off, nothing of it reaches the browser any more.
func (c *controlled) send(data []byte, from *client) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if from != nil && from.dead.Load() {
		return errBrowserGone
	}
	// JSON that Go has written has no zero byte, so this is exactly one message.
	_, err := c.to.Write(append(data, 0))
	return err
}

// call sends a command of FoxTerm itself, in the session if one is given, and returns its result.
func (c *controlled) call(sessionID, method string, params map[string]any, timeout time.Duration) (json.RawMessage, error) {
	c.mu.Lock()
	c.nextID++
	id := ownIDs + c.nextID
	answer := make(chan inbound, 1)
	c.waiting[id] = answer
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.waiting, id)
		c.mu.Unlock()
	}()
	message := map[string]any{"id": id, "method": method}
	if params != nil {
		message["params"] = params
	}
	if sessionID != "" {
		message["sessionId"] = sessionID
	}
	data, err := json.Marshal(message)
	if err != nil {
		return nil, err
	}
	// Aside, because a browser that does not read would keep the write waiting for ever.
	sent := make(chan error, 1)
	go func() { sent <- c.send(data, nil) }()
	deadline := time.After(timeout)
	for {
		select {
		case err := <-sent:
			if err != nil {
				return nil, errBrowserGone
			}
			sent = nil
		case m := <-answer:
			if m.Error != nil {
				return nil, fmt.Errorf("the browser refused %s: %s", method, m.Error)
			}
			return m.Result, nil
		case <-c.gone:
			return nil, errBrowserGone
		case <-deadline:
			return nil, fmt.Errorf("the browser did not answer %s", method)
		}
	}
}

// read passes on what the browser says, until the pipe ends. Nothing in it waits for an agent: an
// agent that does not read must not keep FoxTerm from hearing what the browser does.
func (c *controlled) read() {
	defer func() {
		_ = c.from.Close()
		close(c.gone)
		c.mu.Lock()
		client := c.client
		c.mu.Unlock()
		if client != nil {
			client.cut()
		}
	}()
	r := bufio.NewReaderSize(c.from, 1<<16)
	for {
		data, fits, err := readMessage(r, c.limit)
		if err != nil {
			return
		}
		if !fits {
			// An agent waits for it for ever.
			c.mu.Lock()
			client := c.client
			c.mu.Unlock()
			if client != nil {
				client.cut()
			}
			continue
		}
		var m inbound
		if json.Unmarshal(data, &m) != nil {
			continue
		}
		c.mu.Lock()
		if m.ID != nil && *m.ID >= ownIDs {
			if answer := c.waiting[*m.ID]; answer != nil {
				select {
				case answer <- m:
				default:
				}
			}
			c.mu.Unlock()
			continue
		}
		c.observe(m)
		left := c.navigation(m)
		client, viewer := c.client, c.viewer
		c.mu.Unlock()
		if viewer != nil && m.ID == nil {
			viewer.fromBrowser(m)
		}
		if left != "" && client != nil {
			client.leaving(left)
		}
		// Without a session it is an event for FoxTerm itself.
		if m.SessionID != "" && client != nil {
			client.fromBrowser(m, data)
		}
	}
}

// readMessage reads the next message, which a zero byte ends. fits is false for one that is longer
// than limit, which is read and dropped.
func readMessage(r *bufio.Reader, limit int) (data []byte, fits bool, err error) {
	fits = true
	for {
		part, err := r.ReadSlice(0)
		if fits && len(data)+len(part) <= limit+1 {
			data = append(data, part...)
		} else {
			data, fits = nil, false
		}
		switch {
		case errors.Is(err, bufio.ErrBufferFull):
		case err != nil:
			return nil, false, err
		case !fits:
			return nil, false, nil
		default:
			return data[:len(data)-1], true, nil
		}
	}
}

// observe keeps the address of every target, and starts to watch every tab. The caller holds mu.
func (c *controlled) observe(m inbound) {
	switch m.Method {
	case "Target.targetCreated", "Target.targetInfoChanged":
		var p struct {
			TargetInfo targetInfo `json:"targetInfo"`
		}
		if json.Unmarshal(m.Params, &p) == nil && p.TargetInfo.TargetID != "" {
			c.pages[p.TargetInfo.TargetID] = p.TargetInfo.URL
			if m.Method == "Target.targetCreated" && p.TargetInfo.Type == "page" {
				go c.watch(p.TargetInfo.TargetID)
			}
		}
	case "Target.targetDestroyed":
		var p struct {
			TargetID string `json:"targetId"`
		}
		if json.Unmarshal(m.Params, &p) == nil {
			delete(c.pages, p.TargetID)
			delete(c.leaving, p.TargetID)
		}
	case "Target.detachedFromTarget":
		var p struct {
			SessionID string `json:"sessionId"`
		}
		if json.Unmarshal(m.Params, &p) == nil {
			delete(c.watched, p.SessionID)
		}
	}
}

// watch makes a session of FoxTerm for a tab, so that it hears where the tab goes, whatever the agent
// does.
func (c *controlled) watch(target string) {
	result, err := c.call("", "Target.attachToTarget", map[string]any{"targetId": target, "flatten": true}, callTimeout)
	var attached struct {
		SessionID string `json:"sessionId"`
	}
	if err != nil || json.Unmarshal(result, &attached) != nil || attached.SessionID == "" {
		return
	}
	c.mu.Lock()
	c.watched[attached.SessionID] = target
	c.mu.Unlock()
	_, _ = c.call(attached.SessionID, "Page.enable", nil, callTimeout)
}

// navigation notes that a tab starts to go somewhere, which the browser says before it loads anything
// of it. It returns the tab if that is not a website. The caller holds mu.
func (c *controlled) navigation(m inbound) string {
	target, watched := c.watched[m.SessionID]
	if !watched || m.Method != "Page.frameStartedNavigating" {
		return ""
	}
	var p struct {
		FrameID        string `json:"frameId"`
		URL            string `json:"url"`
		NavigationType string `json:"navigationType"`
	}
	// The main frame of a tab has the ID of its target. The list of refused sites is left out: the
	// browser itself does not load those.
	if json.Unmarshal(m.Params, &p) != nil || p.FrameID != target {
		return ""
	}
	if !(gate{}).pageAllowed(p.URL) {
		c.leaving[target] = true
		return target
	}
	// Within the same document it goes nowhere.
	if p.NavigationType != "sameDocument" && p.NavigationType != "historySameDocument" {
		delete(c.leaving, target)
	}
	return ""
}

// address returns where a target is. ok is false for one that is not known, or that is leaving the web.
func (c *controlled) address(target string) (address string, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	address, ok = c.pages[target]
	return address, ok && !c.leaving[target]
}

// retire keeps agents from connecting to a browser that is about to be closed.
func (c *controlled) retire() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closing = true
}

// close ends the browser the way that keeps everything in its profile, and returns when it has ended.
// A browser that is stopped with a signal loses the logins of the last half minute.
func (c *controlled) close() {
	c.retire()
	c.closeOnce.Do(c.shutDown)
	<-c.exited
}

func (c *controlled) shutDown() {
	c.mu.Lock()
	client := c.client
	c.mu.Unlock()
	if client != nil {
		client.cut()
	}
	_, _ = c.call("", "Browser.close", nil, closeTimeout)
	select {
	case <-c.exited:
		return
	case <-time.After(closeTimeout):
	}
	// Closing the pipe also ends it, and also keeps what it has.
	_ = c.to.Close()
	select {
	case <-c.exited:
		return
	case <-time.After(closeTimeout):
	}
	kill(c.cmd)
}

// ending reports whether the browser is on its way out.
func (c *controlled) ending() bool {
	select {
	case <-c.gone:
		return true
	case <-c.exited:
		return true
	default:
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closing
}
