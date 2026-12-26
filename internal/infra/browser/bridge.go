package browser

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"foxterm/internal/domain/browser"
	"foxterm/internal/infra/realpath"
	"foxterm/internal/infra/storage"
)

// The bridge is how agents reach a browser of FoxTerm: a WebSocket on loopback for chrome-devtools-mcp,
// which the bridge passes on to the debugging pipe of the browser. FoxTerm is the only one that holds
// the pipe, so it decides who gets through, and can cut an agent off at any moment.
//
// Each session of an AI CLI that may use a profile has its own token. It is only kept here, and in the
// configuration file of the session, which is deleted with it. Who holds the token controls every login
// of the profile, so it is never logged, and never put in arguments or environments, which other
// processes can read. A program that runs as the same user can still read the file.
//
// The listener also is the address that refuses everything, for the list of refused sites: whatever
// asks it to be a proxy gets 403. A browser with such a list is started with a script that sends it the
// requests for those sites (see sites.go). Before an agent gets such a browser, FoxTerm makes it ask
// for a name that is on every list: if the bridge does not hear of it, the browser does not use the
// list, for example because a policy or an extension chooses its proxy, and the agent gets no browser.

const (
	bridgePath = "/devtools/browser/foxterm"
	// agentsFolder, in the folder of the profiles, has a folder for each session: its configuration,
	// and its temporary files.
	agentsFolder = "agents"
	configFile   = "mcp-config.json"
	// stoppedFile, in the folder of a session, says why the user has cut it off. The guard of its tools
	// watches for it (see proxy.go), and answers in their place from then on.
	stoppedFile = "stopped"
	// maxCommand is the largest message that an agent can send, and maxElements the most values in it.
	maxCommand  = 8 << 20
	maxElements = 100_000
	// maxQueued is how much of what the browser says can wait for an agent that does not read it fast
	// enough, before the agent is cut off.
	maxQueued = 192 << 20
	// How much of the commands of an agent can be in the browser without an answer. The next one waits,
	// so that a command of FoxTerm is never behind more than this.
	maxUnanswered      = maxCommand
	maxUnansweredCount = 1000
	// How long an agent gets to take one message of the browser before it is cut off.
	writeTimeout = 30 * time.Second
	// maxConnections is how many a session can have: the agent, and two that are only told why they
	// get nothing. Those can send little, and do not stay.
	maxConnections = 3
	maxExplaining  = 2
	explainLimit   = 64 << 10
	explainFor     = 10 * time.Second
	// How long a browser gets to show that it uses the list of refused sites.
	checkTimeout = 10 * time.Second
)

// Why a session cannot use the browser. The agent gets these texts.
const (
	whyStopped  = "The user stopped the browser in FoxTerm. Do not try again."
	whyRevoked  = "The user no longer lets agents use this browser profile in FoxTerm. Do not try again."
	whyEnded    = "This session no longer has a browser in FoxTerm."
	whyClosing  = "FoxTerm is closing."
	whyTwice    = "This session is already connected to the browser."
	whyOpen     = "The browser of this profile is already open. Ask the user to close its windows, then try again."
	whyNotAgent = "This browser profile can no longer be used by agents."
	whyNoList   = "The list of sites that agents may not open is damaged, so FoxTerm gives no agent a browser. Ask the user to check Settings > Browser in FoxTerm."
)

// refusal is what a browser gets for a site that it asks the bridge for as a proxy. The user can see it
// in the window of the browser.
const refusal = "The user does not let agents open this website (FoxTerm, Settings > Browser)."

var errBridgeClosed = errors.New(whyClosing)

// Grant is the proof that the user lets one session use one profile. Its fields are not exported, so
// only this package can make one that counts: it is what keeps everything else, such as MCP, the
// control socket, another computer, or the page of the app, from starting a browser for an agent.
type Grant struct {
	// profile is the ID of the profile.
	profile string
	// holder is the name of the session, which others get to see while it uses the profile.
	holder string
	// folder is the one of the project of the session, the only one whose files the agent can upload.
	// It can be empty.
	folder string
	// stands reports whether the user still allows it. It is asked before every connection.
	stands func() bool
}

func (g *Grant) valid() bool {
	return g != nil && g.profile != "" && g.holder != "" && g.stands != nil && (g.folder == "" || filepath.IsAbs(g.folder))
}

// BridgeConfig is what a bridge needs.
type BridgeConfig struct {
	Profiles *Profiles
	// Browser returns the browser to start, as the settings say now.
	Browser func() (browser.Browser, error)
	// UserBrowser returns the browser to start for the panel with a profile that agents cannot use.
	// It can be nil, for the same as Browser.
	UserBrowser func() (browser.Browser, error)
	// Env is the environment of the app, for the browser.
	Env []string
	// Private are folders of FoxTerm whose files no agent may upload, besides the one that holds the
	// profiles.
	Private []string
	// Sites returns the refused sites, as they are when a browser starts. It can be nil, or return
	// nil, if there are none.
	Sites func() Sites
	// OnChange is called when an agent starts or stops using a profile. It must not block.
	OnChange func()
}

// Bridge gives agents the browser of a profile.
type Bridge struct {
	config BridgeConfig
	// extra are more arguments of the browser, and refused is told about each command that is refused.
	// keepAttached leaves the agent attached to a tab that leaves the web, to prove what holds then.
	// Only tests set these.
	extra        []string
	refused      func(method, why string)
	keepAttached bool
	// The limits, which tests lower.
	queueLimit, messageLimit int
	explaining, checking     time.Duration

	// connecting is held while a connection is set up, so that one profile gets one browser and one
	// agent.
	connecting sync.Mutex

	mu       sync.Mutex
	closed   bool
	server   *http.Server
	host     string
	sessions map[*Session]bool
	browsers map[string]*controlled // by the ID of the profile
	// panel is the one that the page of the app has connected, nil if there is none, and hidden means
	// that the window of the app cannot be seen.
	panel  *view
	hidden bool
	// checks are closed when the bridge is asked, as a proxy, for their host.
	checks map[string]chan struct{}
	wg     sync.WaitGroup
}

// Session is the access of one session of an AI CLI to the browser of a profile.
type Session struct {
	bridge *Bridge
	grant  Grant
	digest [sha256.Size]byte
	dir    string
	// The folders of the session as they were when it was opened, however they are named later.
	temp, project os.FileInfo
	// Their paths without links, which chrome-devtools-mcp gives for a file in them.
	realTemp, realProject string

	// Guarded by bridge.mu.
	why    string // why it cannot use the browser any more, "" if it can
	client *client
	// explaining ends the connections that are only told why.
	explaining  map[*websocket.Conn]context.CancelFunc
	connections int
}

// Use is a profile that an agent is using at this moment.
type Use struct {
	Profile string `json:"profile"`
	Holder  string `json:"holder"`
	// Session is the one whose agent it is. It tells which terminal that is, whatever it is named now.
	Session *Session `json:"-"`
}

// NewBridge makes the bridge of the profiles. It deletes what an earlier FoxTerm that ended suddenly
// has left: its tokens are of no use any more.
func NewBridge(config BridgeConfig) (*Bridge, error) {
	if config.Profiles == nil || config.Browser == nil {
		return nil, errors.New("the bridge needs profiles and a browser")
	}
	if err := removeAgentFiles(config.Profiles.folder, ""); err != nil {
		return nil, errors.New("Cannot delete the old files of the browser for agents.")
	}
	return &Bridge{
		config: config, sessions: map[*Session]bool{}, browsers: map[string]*controlled{}, checks: map[string]chan struct{}{},
		queueLimit: maxQueued, messageLimit: maxMessage, explaining: explainFor, checking: checkTimeout,
	}, nil
}

// removeAgentFiles deletes the folder of one session, or of all of them. No link leads it elsewhere.
func removeAgentFiles(folder, session string) error {
	root, err := os.OpenRoot(folder)
	if err != nil {
		return err
	}
	defer root.Close()
	return root.RemoveAll(filepath.Join(agentsFolder, session))
}

// Open gives the session of a grant access to the browser. The browser only starts when the agent first
// connects, and the profile is taken for as long as the agent is connected.
func (b *Bridge) Open(g *Grant) (*Session, error) {
	if !g.valid() || !g.stands() {
		return nil, errors.New("The user has not allowed this session to use a browser.")
	}
	if p, ok := b.config.Profiles.Get(g.profile); !ok {
		return nil, browser.ErrNoProfile
	} else if !p.CanAllowAgents() {
		return nil, browser.ErrWasPersonal
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, errBridgeClosed
	}
	if err := b.listen(); err != nil {
		return nil, err
	}
	random := make([]byte, 8+32)
	rand.Read(random)
	name, token := hex.EncodeToString(random[:8]), base64.RawURLEncoding.EncodeToString(random[8:])
	s := &Session{
		bridge: b, grant: *g, digest: sha256.Sum256([]byte(token)),
		dir:        filepath.Join(b.config.Profiles.folder, agentsFolder, name),
		explaining: map[*websocket.Conn]context.CancelFunc{},
	}
	if g.folder != "" {
		s.project, _ = os.Stat(g.folder)
		s.realProject, _ = realpath.Resolve(g.folder)
	}
	if err := s.write(b.host, token); err != nil {
		_ = removeAgentFiles(b.config.Profiles.folder, name)
		return nil, err
	}
	b.sessions[s] = true
	return s, nil
}

// write makes the folder of the session, with the configuration of chrome-devtools-mcp.
func (s *Session) write(host, token string) error {
	for _, dir := range []string{filepath.Dir(s.dir), s.dir, s.Temp()} {
		if err := makePrivate(dir); err != nil {
			return errors.New("Cannot create the folder for the browser of the session.")
		}
	}
	var err error
	if s.temp, err = os.Stat(s.Temp()); err != nil {
		return errors.New("Cannot create the folder for the browser of the session.")
	}
	s.realTemp, _ = realpath.Resolve(s.Temp())
	headers, err := json.Marshal(map[string]string{"Authorization": "Bearer " + token})
	if err != nil {
		return err
	}
	return s.configure(map[string]any{
		"wsEndpoint": "ws://" + host + bridgePath,
		"wsHeaders":  string(headers),
		// Nothing about the pages goes anywhere else.
		"usageStatistics":      false,
		"performanceCrux":      false,
		"redactNetworkHeaders": true,
		"fileNavigations":      false,
		"devtoolsComments":     false,
		// So that a change of sourceMaps also reaches tools that are already running.
		"watchConfig": true,
	})
}

// configure writes the configuration of the session, with source maps as the list of refused sites
// allows them now: chrome-devtools-mcp fetches them itself, in Node.js, where the browser cannot refuse
// a site. The caller holds bridge.mu.
func (s *Session) configure(config map[string]any) error {
	if sites := s.bridge.config.Sites; sites != nil && sites() != nil {
		config["sourceMaps"] = false
	} else {
		delete(config, "sourceMaps")
	}
	body, err := json.MarshalIndent(config, "", "  ")
	if err == nil {
		err = storage.WriteFile(s.Config(), body)
	}
	if err != nil {
		return errors.New("Cannot write the configuration of the browser for the session.")
	}
	return nil
}

// reconfigure writes the configuration of every session anew, after the list of refused sites has
// changed. One that cannot be written keeps what it had.
func (b *Bridge) reconfigure() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for s := range b.sessions {
		// One that was stopped has no configuration any more, and gets none back.
		if s.why != "" {
			continue
		}
		var config map[string]any
		if body, err := os.ReadFile(s.Config()); err == nil && json.Unmarshal(body, &config) == nil {
			_ = s.configure(config)
		}
	}
}

// Config is the path of the file for the --config option of chrome-devtools-mcp. It holds the token.
func (s *Session) Config() string { return filepath.Join(s.dir, configFile) }

// Temp is a folder for the temporary files of chrome-devtools-mcp, such as large screenshots. It is
// deleted with the session, and the agent can upload from it.
func (s *Session) Temp() string { return filepath.Join(s.dir, "tmp") }

// Stop cuts the agent off for good. When it returns, nothing more of the agent reaches the browser, and
// its token no longer works. The browser is closed too, if this session used it last, because scripts
// that the agent has left in a page would go on running.
func (s *Session) Stop() { s.bridge.end(s, whyStopped) }

// Close ends the access when the session of the AI CLI has ended, and deletes its files. The browser
// is closed too, if no other session that has used it is left: scripts that agents have left in its
// pages would go on running, with nothing in FoxTerm to show or stop them. It stays if the user has
// opened a page in it.
func (s *Session) Close() {
	b := s.bridge
	b.mu.Lock()
	delete(b.sessions, s)
	if s.why == "" {
		s.why = whyEnded
	}
	c := s.client
	for _, cancel := range s.explaining {
		cancel()
	}
	var closing *controlled
	if browser := b.browsers[s.grant.profile]; browser != nil && browser.users[s] {
		delete(browser.users, s)
		if len(browser.users) == 0 && !browser.opened && browser.panel == nil && !b.closed {
			closing = browser
			closing.retire()
			b.wg.Add(1)
		}
	}
	b.mu.Unlock()
	if c != nil {
		b.drop(c)
	}
	_ = removeAgentFiles(b.config.Profiles.folder, filepath.Base(s.dir))
	if closing != nil {
		// It takes a while, which the session that ends does not wait for.
		go func() {
			defer b.wg.Done()
			closing.close()
		}()
	}
}

// end stops a session for a reason, which the agent is told from now on.
func (b *Bridge) end(s *Session, why string) {
	b.mu.Lock()
	if s.why != "" {
		b.mu.Unlock()
		return
	}
	s.why = why
	// Before the connection is cut, so that the guard of the tools gives the reason, not the tools an
	// error about the connection. Under mu, so that Close cannot delete the folder meanwhile.
	_ = storage.WriteFile(filepath.Join(s.dir, stoppedFile), []byte(why))
	c := s.client
	browser := b.browsers[s.grant.profile]
	var closing *controlled
	if browser != nil && browser.last == s && (browser.client == nil || browser.client == c) && !b.closed {
		closing = browser
		closing.ended = endedText(why)
		closing.retire()
		b.wg.Add(1)
	}
	b.mu.Unlock()
	if c != nil {
		b.drop(c)
	}
	_ = os.Remove(s.Config())
	if closing != nil {
		go func() {
			defer b.wg.Done()
			closing.close()
		}()
	}
}

// Stop stops every session of the profile, also one whose agent has just disconnected, so that its
// token does not get back in, and closes the browser.
func (b *Bridge) Stop(profile string) {
	b.endAll(profile, whyStopped)
	b.mu.Lock()
	defer b.mu.Unlock()
	if browser := b.browsers[profile]; browser != nil && !b.closed {
		browser.ended = endedText(whyStopped)
		browser.retire()
		b.wg.Add(1)
		go func() {
			defer b.wg.Done()
			browser.close()
		}()
	}
}

func (b *Bridge) endAll(profile, why string) {
	b.mu.Lock()
	var sessions []*Session
	for s := range b.sessions {
		if s.grant.profile == profile {
			sessions = append(sessions, s)
		}
	}
	b.mu.Unlock()
	for _, s := range sessions {
		b.end(s, why)
	}
}

// Revoke ends every access to the profile and closes its browser, when the user takes the grant back.
func (b *Bridge) Revoke(profile string) {
	b.mu.Lock()
	if browser := b.browsers[profile]; browser != nil {
		browser.ended = endedText(whyRevoked)
	}
	b.mu.Unlock()
	b.endAll(profile, whyRevoked)
	b.CloseBrowser(profile)
}

// CloseBrowser closes the browser that agents use for the profile, and waits until it has ended. The
// sessions keep their access: the next command of one starts the browser again, for example with a new
// list of refused sites.
func (b *Bridge) CloseBrowser(profile string) {
	b.mu.Lock()
	browser := b.browsers[profile]
	var c *client
	if browser != nil {
		c = browser.client
		if browser.ended == "" {
			browser.ended = endedText(whyRevoked)
		}
	}
	b.mu.Unlock()
	if c != nil {
		b.drop(c)
	}
	if browser != nil {
		browser.close()
		<-browser.done
	}
}

// CloseBrowsers closes every browser that agents use, after the list of refused sites has changed. The
// sessions keep their access, and the next command of one starts a browser with the list as it is then.
func (b *Bridge) CloseBrowsers() {
	// Also one that is starting at this moment, with the list from before.
	b.connecting.Lock()
	defer b.connecting.Unlock()
	b.reconfigure()
	b.mu.Lock()
	profiles := make([]string, 0, len(b.browsers))
	for profile, browser := range b.browsers {
		// Those of profiles that agents cannot use have no list.
		if !browser.private {
			profiles = append(profiles, profile)
			browser.ended = "The list of sites that agents may not open has changed. Load the page again."
		}
	}
	b.mu.Unlock()
	for _, profile := range profiles {
		b.CloseBrowser(profile)
	}
}

// Uses returns the profiles that agents are using at this moment.
func (b *Bridge) Uses() []Use {
	b.mu.Lock()
	defer b.mu.Unlock()
	uses := []Use{}
	for profile, browser := range b.browsers {
		if browser.client != nil {
			uses = append(uses, Use{Profile: profile, Holder: browser.client.session.grant.holder, Session: browser.client.session})
		}
	}
	slices.SortFunc(uses, func(a, b Use) int { return strings.Compare(a.Profile, b.Profile) })
	return uses
}

// Controlled returns the profiles whose browser is running under the control of FoxTerm, whether an
// agent is connected to it at this moment or not. A page that the user opens with one of them is in that
// browser, where agents can see it. A browser without a window, which the panel has started, is not
// one: it is closed before a window opens (see UserOpens).
func (b *Bridge) Controlled() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	profiles := []string{}
	for profile, browser := range b.browsers {
		if !browser.headless && !browser.ending() {
			profiles = append(profiles, profile)
		}
	}
	slices.Sort(profiles)
	return profiles
}

// UserOpens runs open, which opens a window or a page of the user with the profile. If FoxTerm controls
// the browser of the profile, the page goes into that browser, which then stays when the last session
// that used it ends. A browser without a window, which the panel has started, cannot show it: it is
// closed first, unless an agent is using it at this moment.
func (b *Bridge) UserOpens(profile string, open func() error) error {
	// So that no browser is started for an agent or the panel between closing one and opening.
	b.connecting.Lock()
	defer b.connecting.Unlock()
	b.mu.Lock()
	browser := b.browsers[profile]
	if browser != nil && browser.headless {
		if browser.client != nil {
			b.mu.Unlock()
			return errors.New("An agent is using the browser of this profile, which has no window. Stop it first, or wait until it has finished.")
		}
		browser.ended = "This browser was closed to open the profile in a window."
		b.mu.Unlock()
		browser.close()
		<-browser.done
		return open()
	}
	var before bool
	if browser != nil {
		// Noted first, so that a session that ends meanwhile does not take the page with it.
		before, browser.opened = browser.opened, true
	}
	b.mu.Unlock()
	err := open()
	if err != nil && browser != nil {
		b.mu.Lock()
		browser.opened = before
		b.mu.Unlock()
	}
	return err
}

// CloseShown closes the browser of a profile that has no window and that no agent is connected to, and
// waits until it has ended. The panel has started it, and it would keep the profile from being deleted,
// with no window for the user to close.
func (b *Bridge) CloseShown(profile string) {
	// So that the panel does not start another one meanwhile.
	b.connecting.Lock()
	defer b.connecting.Unlock()
	b.mu.Lock()
	browser := b.browsers[profile]
	if browser == nil || !browser.headless || browser.client != nil {
		b.mu.Unlock()
		return
	}
	browser.ended = "This browser was closed to delete its profile."
	b.mu.Unlock()
	browser.close()
	<-browser.done
}

// Close cuts every agent off, closes the browsers, and deletes the tokens. It returns when the browsers
// have ended.
func (b *Bridge) Close() {
	b.mu.Lock()
	b.closed = true
	server, panel := b.server, b.panel
	sessions := make([]*Session, 0, len(b.sessions))
	for s := range b.sessions {
		sessions = append(sessions, s)
	}
	b.mu.Unlock()
	if server != nil {
		_ = server.Close()
	}
	for _, s := range sessions {
		s.Close()
	}
	// The wait below is for it too.
	if panel != nil {
		_ = panel.conn.Close()
	}
	// A connection that was being set up has finished, and sees that the bridge is closed.
	b.connecting.Lock()
	b.connecting.Unlock()
	b.mu.Lock()
	browsers := make([]*controlled, 0, len(b.browsers))
	for _, browser := range b.browsers {
		browsers = append(browsers, browser)
	}
	b.mu.Unlock()
	var wg sync.WaitGroup
	for _, browser := range browsers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			browser.close()
		}()
	}
	wg.Wait()
	b.wg.Wait()
	_ = removeAgentFiles(b.config.Profiles.folder, "")
}

// listen starts the listener, the first time that it is needed. The caller holds mu.
func (b *Bridge) listen() error {
	if b.server != nil {
		return nil
	}
	// Loopback only, on a port that the system chooses.
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return errors.New("Cannot open the connection for the browser of agents.")
	}
	b.host = l.Addr().String()
	b.server = &http.Server{
		Handler:           http.HandlerFunc(b.serve),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    16 << 10,
		ErrorLog:          log.New(io.Discard, "", 0),
	}
	go func(server *http.Server) { _ = server.Serve(l) }(b.server)
	return nil
}

func (b *Bridge) serve(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	host := b.host
	b.mu.Unlock()
	switch {
	case r.URL.IsAbs() || r.Method == http.MethodConnect:
		// What asks for a proxy, as a browser does for a refused site.
		b.asked(r.URL.Hostname())
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, refusal, http.StatusForbidden)
		return
	case r.Method != http.MethodGet || r.URL.Host != "" || r.Host != host:
		// Also a website that its name leads here.
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	case r.Header["Origin"] != nil:
		// A browser always says which page connects. chrome-devtools-mcp is not a browser.
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	case r.URL.Path != bridgePath:
		http.NotFound(w, r)
		return
	}
	s := b.session(r.Header.Get("Authorization"))
	if s == nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	b.mu.Lock()
	full := s.connections >= maxConnections
	if !full {
		s.connections++
	}
	b.mu.Unlock()
	if full {
		http.Error(w, "too many connections", http.StatusTooManyRequests)
		return
	}
	defer func() {
		b.mu.Lock()
		s.connections--
		b.mu.Unlock()
	}()
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(maxCommand)
	c, why := b.connect(s, conn)
	if why != "" {
		b.explain(s, conn, why)
		return
	}
	b.changed()
	go c.write()
	c.read()
	b.drop(c)
}

// asked notes that the bridge has been asked for a host as a proxy.
func (b *Bridge) asked(host string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if seen := b.checks[host]; seen != nil {
		close(seen)
		delete(b.checks, host)
	}
}

// enforces makes a browser with a list of refused sites ask for a name that is on the list, and reports
// whether the request came to the bridge. It also empties the cache of the browser, which could show a
// listed site without asking for it.
func (b *Bridge) enforces(browser *controlled) error {
	random := make([]byte, 8)
	rand.Read(random)
	name, seen := hex.EncodeToString(random)+"."+checkDomain, make(chan struct{})
	b.mu.Lock()
	b.checks[name] = seen
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		delete(b.checks, name)
		b.mu.Unlock()
	}()
	// In a tab of its own, which the user sees for a moment at most.
	var page struct {
		TargetID  string `json:"targetId"`
		SessionID string `json:"sessionId"`
	}
	for _, step := range []struct {
		method string
		params func() map[string]any
	}{
		{"Target.createTarget", func() map[string]any { return map[string]any{"url": "about:blank", "background": true} }},
		{"Target.attachToTarget", func() map[string]any { return map[string]any{"targetId": page.TargetID, "flatten": true} }},
	} {
		result, err := browser.call("", step.method, step.params(), callTimeout)
		if err == nil {
			err = json.Unmarshal(result, &page)
		}
		if err != nil {
			return err
		}
	}
	defer func() {
		_, _ = browser.call("", "Target.closeTarget", map[string]any{"targetId": page.TargetID}, callTimeout)
		// The answer comes before the tab is gone, and the panel must not take it for one of the user.
		for range 200 {
			browser.mu.Lock()
			_, there := browser.pages[page.TargetID]
			browser.mu.Unlock()
			if !there {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	if _, err := browser.call(page.SessionID, "Network.clearBrowserCache", nil, callTimeout); err != nil {
		return err
	}
	if _, err := browser.call(page.SessionID, "Runtime.evaluate",
		map[string]any{"expression": `fetch("http://` + name + `/", {mode: "no-cors"}).then(() => 0, () => 0)`}, callTimeout); err != nil {
		return err
	}
	select {
	case <-seen:
		return nil
	case <-browser.gone:
		return errBrowserGone
	case <-time.After(b.checking):
		return errors.New("it did not ask FoxTerm")
	}
}

// session returns the session of the token in an Authorization header, nil if there is none. It takes
// the same time for every wrong token.
func (b *Bridge) session(authorization string) *Session {
	token, ok := strings.CutPrefix(authorization, "Bearer ")
	digest := sha256.Sum256([]byte(token))
	b.mu.Lock()
	defer b.mu.Unlock()
	var found *Session
	for s := range b.sessions {
		if subtle.ConstantTimeCompare(digest[:], s.digest[:]) == 1 && ok {
			found = s
		}
	}
	return found
}

// connect makes the agent of a session the one that uses the browser of its profile, and starts the
// browser if it does not run. why says why it cannot, and the agent is told.
func (b *Bridge) connect(s *Session, conn *websocket.Conn) (c *client, why string) {
	b.connecting.Lock()
	defer b.connecting.Unlock()
	profile := s.grant.profile
	// refused is why the session cannot use the browser, as things are now. The caller holds mu.
	refused := func() string {
		switch {
		case b.closed:
			return whyClosing
		case s.why != "":
			return s.why
		case s.client != nil:
			return whyTwice
		}
		if running := b.browsers[profile]; running != nil && running.client != nil {
			return "The browser profile is in use by " + running.client.session.grant.holder + ". Try again after that session has ended."
		}
		return ""
	}
	b.mu.Lock()
	why = refused()
	running := b.browsers[profile]
	b.mu.Unlock()
	if why != "" {
		return nil, why
	}
	if !s.grant.stands() {
		return nil, whyRevoked
	}
	if p, ok := b.config.Profiles.Get(profile); !ok || !p.CanAllowAgents() {
		return nil, whyNotAgent
	}
	if running != nil && running.ending() {
		running.close()
		<-running.done
		running = nil
	}
	// Its profile cannot change while it runs, so this cannot happen.
	if running != nil && running.private {
		return nil, whyNotAgent
	}
	if running == nil {
		var err error
		if running, err = b.launch(profile, false); errors.Is(err, browser.ErrInUse) {
			return nil, whyOpen
		} else if err != nil {
			return nil, err.Error()
		}
	}
	result, err := running.call("", "Target.attachToBrowserTarget", nil, callTimeout)
	var attached struct {
		SessionID string `json:"sessionId"`
	}
	if err != nil || json.Unmarshal(result, &attached) != nil || attached.SessionID == "" {
		return nil, "The browser does not answer."
	}
	ctx, cancel := context.WithCancel(context.Background())
	c = &client{
		conn: conn, browser: running, session: s, root: attached.SessionID,
		ctx: ctx, cancel: cancel, limit: b.queueLimit, more: make(chan struct{}, 1),
		sessions:   map[string]*cdpSession{attached.SessionID: {}},
		unanswered: map[string]request{}, answered: make(chan struct{}, 1),
	}
	b.mu.Lock()
	why = refused()
	if why == "" {
		s.client = c
		running.users[s] = true
		running.mu.Lock()
		running.client, running.last = c, s
		running.mu.Unlock()
	}
	b.mu.Unlock()
	if why == "" && running.ending() {
		b.drop(c)
		why = "The browser has ended."
	}
	b.mu.Lock()
	// One that was started for a session that has ended meanwhile.
	unused := why != "" && len(running.users) == 0 && !running.opened && running.panel == nil
	b.mu.Unlock()
	if why == whyStopped || why == whyRevoked || unused {
		// It was stopped while the browser was starting.
		running.close()
	}
	if why != "" {
		cancel()
		return nil, why
	}
	return c, ""
}

// launch starts the browser of a profile: for an agent, or with headless for the panel of the app. A
// profile that agents can use gets the list of refused sites either way, because an agent can connect to
// the browser later. The caller holds connecting.
func (b *Bridge) launch(profile string, headless bool) (*controlled, error) {
	p, ok := b.config.Profiles.Get(profile)
	if !ok {
		return nil, browser.ErrNoProfile
	}
	private := headless && !p.CanAllowAgents()
	choose, hold := b.config.Browser, b.config.Profiles.holdForAgents
	if private {
		hold = b.config.Profiles.holdForPanel
		if b.config.UserBrowser != nil {
			choose = b.config.UserBrowser
		}
	}
	chosen, err := choose()
	if err != nil {
		return nil, err
	}
	// From here until the browser has ended, the profile cannot be changed or deleted.
	folder, release, err := hold(profile)
	if err != nil {
		return nil, err
	}
	var sites Sites
	if b.config.Sites != nil && !private {
		sites = b.config.Sites()
	}
	b.mu.Lock()
	// The listener refuses what a browser with a list asks of it as a proxy. One that agents have not
	// opened it for yet needs it now.
	if sites != nil {
		if err := b.listen(); err != nil {
			b.mu.Unlock()
			release()
			return nil, err
		}
	}
	host := b.host
	b.mu.Unlock()
	options := []string{"--user-data-dir=" + folder, "--no-first-run", "--no-default-browser-check"}
	if headless {
		options = append(options, "--headless")
	}
	list, listed := sites.(*banList)
	switch {
	case listed && list.lost:
		release()
		return nil, errors.New(whyNoList)
	case sites != nil:
		if err := forgetStored(folder); err != nil {
			release()
			return nil, errors.New("FoxTerm cannot delete what websites have stored in the profile, so it cannot refuse the sites of the list. Close the windows of this profile, then try again.")
		}
		options = append(options, sites.Arguments(host)...)
	}
	browser, err := startControlled(chosen, append(options, b.extra...), b.config.Env, sites, b.messageLimit)
	if err != nil {
		release()
		return nil, err
	}
	if listed {
		if err := b.enforces(browser); err != nil {
			browser.close()
			release()
			return nil, fmt.Errorf("%s does not use the list of sites that agents may not open, so FoxTerm does not give agents this browser. An extension or a policy that chooses its proxy can cause this. (%w)", chosen.Name, err)
		}
	}
	browser.headless, browser.private = headless, private
	b.mu.Lock()
	b.browsers[profile] = browser
	b.wg.Add(1)
	b.mu.Unlock()
	go func() {
		defer b.wg.Done()
		<-browser.exited
		release()
		b.mu.Lock()
		if b.browsers[profile] == browser {
			delete(b.browsers, profile)
		}
		b.mu.Unlock()
		close(browser.done)
		b.changed()
	}()
	return browser, nil
}

// drop cuts a connected agent off. The browser stays.
func (b *Bridge) drop(c *client) {
	c.cut()
	b.mu.Lock()
	if c.session.client == c {
		c.session.client = nil
	}
	c.browser.mu.Lock()
	connected := c.browser.client == c
	if connected {
		c.browser.client = nil
	}
	c.browser.mu.Unlock()
	b.mu.Unlock()
	if !connected {
		return
	}
	// Detaching undoes what the client has set up: its sessions in the pages, the pausing of new
	// tabs, emulation, and rules for the network. The answer can take long, so nothing waits for it.
	go func() {
		_, _ = c.browser.call("", "Target.detachFromTarget", map[string]any{"sessionId": c.root}, callTimeout)
	}()
	b.changed()
}

func (b *Bridge) changed() {
	b.mu.Lock()
	panel := b.panel
	b.mu.Unlock()
	if panel != nil {
		panel.wake()
	}
	if b.config.OnChange != nil {
		b.config.OnChange()
	}
}

// explain answers every command of a connection with why nothing works, because the agent is told
// nothing but the status code of a refused connection.
func (b *Bridge) explain(s *Session, conn *websocket.Conn, why string) {
	conn.SetReadLimit(explainLimit)
	ctx, cancel := context.WithTimeout(context.Background(), b.explaining)
	defer cancel()
	b.mu.Lock()
	if !b.sessions[s] || len(s.explaining) >= maxExplaining {
		b.mu.Unlock()
		return
	}
	s.explaining[conn] = cancel
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		delete(s.explaining, conn)
		b.mu.Unlock()
	}()
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		c, err := parseCommand(data)
		if err != nil || conn.Write(ctx, websocket.MessageText, errorReply(c, -32000, why)) != nil {
			return
		}
	}
}

// emptyReply is the answer to a command that returns nothing.
func emptyReply(c command) []byte {
	reply := map[string]any{"id": c.id, "result": map[string]any{}}
	if c.sessionID != "" {
		reply["sessionId"] = c.sessionID
	}
	data, _ := json.Marshal(reply)
	return data
}

// errorReply is the answer to a command that failed.
func errorReply(c command, code int, message string) []byte {
	reply := map[string]any{"id": c.id, "error": map[string]any{"code": code, "message": message}}
	if c.sessionID != "" {
		reply["sessionId"] = c.sessionID
	}
	data, _ := json.Marshal(reply)
	return data
}

// client is one connected agent. It has a session of its own for the browser, which FoxTerm makes, and
// reaches nothing but what is below that one.
type client struct {
	conn    *websocket.Conn
	browser *controlled
	session *Session
	root    string
	ctx     context.Context
	cancel  context.CancelFunc
	dead    atomic.Bool

	// out is what is to be written to the agent, queued bytes of it, never more than limit.
	outMu  sync.Mutex
	out    [][]byte
	queued int
	limit  int
	more   chan struct{}

	mu       sync.Mutex
	sessions map[string]*cdpSession // the sessions of the protocol that are its own
	// unanswered are its commands in the browser, by session and ID, unansweredBytes of them.
	unanswered      map[string]request
	unansweredBytes int
	answered        chan struct{}
}

// cdpSession is a session of the protocol: what it is attached to, and through which other one.
type cdpSession struct {
	target, parent string
	// contexts are the places where JavaScript can run in a website there, by their ID, with the ID
	// that no other document can have. main is that of the document itself.
	contexts map[string]string
	main     string
}

// request is a command of the agent in the browser.
type request struct {
	method string
	size   int
	target string // of Target.attachToTarget
}

// cut ends the connection. When it returns, nothing more of the agent reaches the browser.
func (c *client) cut() {
	if c.dead.Swap(true) {
		return
	}
	c.cancel()
	c.outMu.Lock()
	c.out = nil
	c.outMu.Unlock()
	// Closing can wait for a message that is being written, and nothing has to wait for that.
	go func() { _ = c.conn.CloseNow() }()
}

// queue gives a message to the writer. It never waits, because the reader of the browser calls it: an
// agent that lets too much wait is cut off.
func (c *client) queue(data []byte) {
	// Many small messages take more than their bytes.
	size := len(data) + 128
	c.outMu.Lock()
	fits := c.queued+size <= c.limit
	if fits && !c.dead.Load() {
		c.out = append(c.out, data)
		c.queued += size
	}
	c.outMu.Unlock()
	if !fits {
		c.cut()
		return
	}
	select {
	case c.more <- struct{}{}:
	default:
	}
}

func (c *client) write() {
	for {
		var data []byte
		c.outMu.Lock()
		if len(c.out) > 0 {
			data, c.out[0] = c.out[0], nil
			c.out = c.out[1:]
		}
		c.outMu.Unlock()
		if data == nil {
			select {
			case <-c.more:
				continue
			case <-c.ctx.Done():
				return
			}
		}
		ctx, cancel := context.WithTimeout(c.ctx, writeTimeout)
		err := c.conn.Write(ctx, websocket.MessageText, data)
		cancel()
		if err != nil {
			c.cut()
			return
		}
		c.outMu.Lock()
		c.queued -= len(data) + 128
		c.outMu.Unlock()
	}
}

// read takes the commands of the agent until the connection ends.
func (c *client) read() {
	for {
		_, data, err := c.conn.Read(c.ctx)
		if err != nil {
			return
		}
		if !c.fromAgent(data) {
			return
		}
	}
}

// fromAgent passes one command on to the browser, if the agent may send it. It reports whether the
// connection goes on.
func (c *client) fromAgent(data []byte) bool {
	cmd, err := parseCommand(data)
	if err != nil {
		return false
	}
	id := cmd.sessionID
	if id == "" {
		id = c.root
	}
	c.mu.Lock()
	_, mine := c.sessions[id]
	c.mu.Unlock()
	if !mine {
		c.queue(errorReply(cmd, -32001, "Session with given id not found."))
		return true
	}
	err = c.gate(id).check(cmd)
	if err == nil {
		err = c.bind(id, cmd)
	}
	if err != nil {
		if told := c.session.bridge.refused; told != nil {
			told(cmd.method, err.Error())
		}
		c.queue(errorReply(cmd, -32000, err.Error()))
		return true
	}
	message := map[string]any{"id": cmd.id, "method": cmd.method, "sessionId": id}
	if cmd.params != nil {
		message["params"] = cmd.params
	}
	out, err := json.Marshal(message)
	if err != nil {
		return false
	}
	r := request{method: cmd.method, size: len(out)}
	if cmd.method == "Target.attachToTarget" {
		r.target, _ = cmd.params["targetId"].(string)
	}
	return c.send(id+"/"+cmd.id.String(), r, out) == nil
}

// send writes a command to the browser, once the browser has answered enough of the earlier ones.
func (c *client) send(key string, r request, data []byte) error {
	for {
		c.mu.Lock()
		_, used := c.unanswered[key]
		room := len(c.unanswered) == 0 || c.unansweredBytes+r.size <= maxUnanswered && len(c.unanswered) < maxUnansweredCount
		if !used && room {
			c.unanswered[key] = r
			c.unansweredBytes += r.size
		}
		c.mu.Unlock()
		switch {
		case used:
			return errors.New("the ID of the command is in use")
		case room:
			return c.browser.send(data, c)
		}
		select {
		case <-c.answered:
		case <-c.ctx.Done():
			return c.ctx.Err()
		}
	}
}

// forget drops a command that has its answer, or gets none. The caller holds mu.
func (c *client) forget(key string) (request, bool) {
	r, ok := c.unanswered[key]
	if ok {
		delete(c.unanswered, key)
		c.unansweredBytes -= r.size
		select {
		case c.answered <- struct{}{}:
		default:
		}
	}
	return r, ok
}

// bind rewrites a command that runs JavaScript so that it can only run in the document that the agent
// means, which is one of a website. Without this, one that reaches the browser while the tab goes to
// a file or a settings page would run there.
func (c *client) bind(id string, cmd command) error {
	var numbered string
	switch cmd.method {
	case "Runtime.evaluate":
		numbered = "contextId"
	case "Runtime.callFunctionOn":
		// An object is one of its document.
		if _, there := cmd.params["objectId"]; there {
			delete(cmd.params, "executionContextId")
			delete(cmd.params, "uniqueContextId")
			return nil
		}
		numbered = "executionContextId"
	default:
		return nil
	}
	if cmd.params == nil {
		return errContext
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.sessions[id]
	if s == nil {
		return errContext
	}
	unique := s.main
	if v, there := cmd.params["uniqueContextId"]; there {
		unique = ""
		for _, known := range s.contexts {
			if known == v {
				unique = known
			}
		}
	} else if v, there := cmd.params[numbered]; there {
		n, _ := v.(json.Number)
		unique = s.contexts[n.String()]
	}
	if unique == "" {
		return errContext
	}
	delete(cmd.params, numbered)
	cmd.params["uniqueContextId"] = unique
	return nil
}

// context keeps the places where JavaScript can run, as the browser tells of them. The caller holds mu.
func (s *cdpSession) context(m inbound) {
	var p struct {
		Context struct {
			ID       json.Number `json:"id"`
			UniqueID string      `json:"uniqueId"`
			Origin   string      `json:"origin"`
			AuxData  struct {
				IsDefault *bool  `json:"isDefault"`
				FrameID   string `json:"frameId"`
			} `json:"auxData"`
		} `json:"context"`
		ExecutionContextID       json.Number `json:"executionContextId"`
		ExecutionContextUniqueID string      `json:"executionContextUniqueId"`
	}
	switch m.Method {
	case "Runtime.executionContextCreated":
		// Only those of websites are kept, or of what they made: not of a file or a settings page.
		if json.Unmarshal(m.Params, &p) != nil || p.Context.UniqueID == "" || !webOrigin(p.Context.Origin) {
			return
		}
		if s.contexts == nil {
			s.contexts = map[string]string{}
		}
		s.contexts[p.Context.ID.String()] = p.Context.UniqueID
		// A worker says neither, and has one only.
		aux := p.Context.AuxData
		if (aux.IsDefault == nil || *aux.IsDefault) && (aux.FrameID == "" || aux.FrameID == s.target) {
			s.main = p.Context.UniqueID
		}
	case "Runtime.executionContextDestroyed":
		if json.Unmarshal(m.Params, &p) != nil {
			return
		}
		if gone := s.contexts[p.ExecutionContextID.String()]; gone != "" && gone == s.main {
			s.main = ""
		}
		delete(s.contexts, p.ExecutionContextID.String())
	case "Runtime.executionContextsCleared":
		s.contexts, s.main = nil, ""
	}
}

// webOrigin reports whether an origin, as the browser names it for a context, is that of a website, or
// none at all, as for data: and workers.
func webOrigin(origin string) bool {
	switch scheme(origin) {
	case "http", "https":
		return true
	}
	return origin == "" || origin == "null" || origin == "://"
}

// gate is what a command for a session of the protocol is checked against.
func (c *client) gate(id string) gate {
	g := gate{
		sites:    c.browser.sites,
		upload:   c.session.upload,
		page:     c.browser.address,
		history:  func(entry string) (string, bool) { return c.historyEntry(id, entry) },
		compiles: func(source string) bool { return c.compiles(id, source) },
	}
	g.refusedPage = c.refusedPage(g, id)
	return g
}

// upload returns the real path of a file that the agent of the session may put into a page: one of its
// project folder, or of its temporary folder, and never one of FoxTerm.
func (s *Session) upload(path string) (string, bool) {
	if !filepath.IsAbs(path) || path != filepath.Clean(path) {
		return "", false
	}
	// First as it is written, so that nothing outside is even looked at: a network path of Windows
	// would be opened.
	mine := in(path, s.Temp()) || in(path, s.realTemp)
	if !mine && (s.grant.folder == "" || !in(path, s.grant.folder) && !in(path, s.realProject)) {
		return "", false
	}
	real, err := realpath.Resolve(path)
	if err != nil {
		return "", false
	}
	// The folders are compared as files, not as names: another name, or a link put in the place of
	// one, does not get anything else in.
	if within(real, s.temp) {
		return real, true
	}
	config := s.bridge.config
	for _, folder := range append([]string{filepath.Dir(config.Profiles.folder), config.Profiles.folder}, config.Private...) {
		if info, err := os.Stat(folder); err == nil && within(real, info) {
			return "", false
		}
	}
	return real, within(real, s.project)
}

// within reports whether a path without links is a folder, or in it.
func within(path string, folder os.FileInfo) bool {
	for folder != nil {
		if info, err := os.Stat(path); err == nil && os.SameFile(info, folder) {
			return true
		}
		parent := filepath.Dir(path)
		if parent == path {
			break
		}
		path = parent
	}
	return false
}

// refusedPage reports whether a session of the protocol is in a page that agents may not use, or below
// one.
func (c *client) refusedPage(g gate, id string) bool {
	var targets []string
	c.mu.Lock()
	for range len(c.sessions) {
		s := c.sessions[id]
		if s == nil {
			break
		}
		if s.target != "" {
			targets = append(targets, s.target)
		}
		id = s.parent
	}
	c.mu.Unlock()
	return slices.ContainsFunc(targets, func(target string) bool { return !g.target(target) })
}

// compiles asks the browser whether JavaScript is a whole script, without running it.
func (c *client) compiles(id, source string) bool {
	result, err := c.browser.call(id, "Runtime.compileScript",
		map[string]any{"expression": source, "sourceURL": "", "persistScript": false}, callTimeout)
	var compiled struct {
		ExceptionDetails *json.RawMessage `json:"exceptionDetails"`
	}
	return err == nil && json.Unmarshal(result, &compiled) == nil && compiled.ExceptionDetails == nil
}

// historyEntry asks the browser for the address of an entry in the history of a page.
func (c *client) historyEntry(id, entry string) (string, bool) {
	result, err := c.browser.call(id, "Page.getNavigationHistory", nil, callTimeout)
	var history struct {
		Entries []struct {
			ID  json.Number `json:"id"`
			URL string      `json:"url"`
		} `json:"entries"`
	}
	if err != nil || json.Unmarshal(result, &history) != nil {
		return "", false
	}
	for _, e := range history.Entries {
		if e.ID.String() == entry {
			return e.URL, true
		}
	}
	return "", false
}

// leaving detaches the agent from a tab that is about to show something else than a website, such as a
// file or a settings page that the user types into the window of the agent. That removes what the agent
// has set up in it. It happens as fast as FoxTerm can, but the browser does not wait for it, so
// nothing relies on it alone.
func (c *client) leaving(target string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for id, s := range c.sessions {
		if s.target != target {
			continue
		}
		s.contexts, s.main = nil, ""
		if !c.session.bridge.keepAttached {
			parent := s.parent
			go func() {
				_, _ = c.browser.call(parent, "Target.detachFromTarget", map[string]any{"sessionId": id}, callTimeout)
			}()
		}
	}
}

// remove forgets a session of the protocol, and those below it. Their commands get no answer any more.
// The caller holds mu.
func (c *client) remove(id string) {
	if _, ok := c.sessions[id]; !ok {
		return
	}
	delete(c.sessions, id)
	for key := range c.unanswered {
		if strings.HasPrefix(key, id+"/") {
			c.forget(key)
		}
	}
	for child, s := range c.sessions {
		if s.parent == id {
			c.remove(child)
		}
	}
}

// fromBrowser passes a message of the browser on, if it is for this agent.
func (c *client) fromBrowser(m inbound, data []byte) {
	c.mu.Lock()
	_, mine := c.sessions[m.SessionID]
	c.mu.Unlock()
	if !mine {
		return
	}
	// Nothing that a page shows reaches the agent once it is not a website any more, whether the agent
	// has been detached from it or not: the browser says that a tab goes there before it can answer
	// anything about what is there.
	refused := c.refusedPage(c.gate(m.SessionID), m.SessionID)
	reply := m.Method == "" && m.ID != nil
	var answered request
	c.mu.Lock()
	switch {
	case m.Method == "Target.attachedToTarget":
		var p struct {
			SessionID  string     `json:"sessionId"`
			TargetInfo targetInfo `json:"targetInfo"`
		}
		if json.Unmarshal(m.Params, &p) == nil && p.SessionID != "" {
			c.sessions[p.SessionID] = &cdpSession{target: p.TargetInfo.TargetID, parent: m.SessionID}
			c.browser.mu.Lock()
			if _, known := c.browser.pages[p.TargetInfo.TargetID]; !known {
				c.browser.pages[p.TargetInfo.TargetID] = p.TargetInfo.URL
			}
			c.browser.mu.Unlock()
		}
	case m.Method == "Target.detachedFromTarget":
		var p struct {
			SessionID string `json:"sessionId"`
		}
		if json.Unmarshal(m.Params, &p) == nil && p.SessionID != c.root {
			c.remove(p.SessionID)
		}
	case strings.HasPrefix(m.Method, "Runtime.executionContext"):
		if s := c.sessions[m.SessionID]; s != nil {
			s.context(m)
		}
	case reply:
		var ok bool
		if answered, ok = c.forget(m.SessionID + "/" + strconv.FormatInt(*m.ID, 10)); ok && answered.method == "Target.attachToTarget" {
			var result struct {
				SessionID string `json:"sessionId"`
			}
			if json.Unmarshal(m.Result, &result) == nil && result.SessionID != "" && c.sessions[result.SessionID] == nil {
				c.sessions[result.SessionID] = &cdpSession{target: answered.target, parent: m.SessionID}
			}
		}
	}
	c.mu.Unlock()
	if refused {
		g := gate{sites: c.browser.sites}
		switch {
		case reply && !onRefusedPage[answered.method]:
			cmd := command{id: json.Number(strconv.FormatInt(*m.ID, 10))}
			if m.SessionID != c.root {
				cmd.sessionID = m.SessionID
			}
			c.queue(errorReply(cmd, -32000, errPage.Error()))
			return
		case !reply && !g.passesFromRefusedPage(m.Method, m.Params):
			return
		}
	}
	// The agent does not know the session that FoxTerm made for it: for it, that one is the browser.
	if m.SessionID == c.root {
		var message map[string]json.RawMessage
		if json.Unmarshal(data, &message) != nil {
			return
		}
		delete(message, "sessionId")
		var err error
		if data, err = json.Marshal(message); err != nil {
			return
		}
	}
	c.queue(data)
}
