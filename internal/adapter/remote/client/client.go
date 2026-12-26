package client

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/wire"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/session"
)

const (
	// inputTimeout is how long the host accepts what was typed. After that it is not worth waiting.
	inputTimeout = 6 * time.Second
	// maxInput is the size of one request with typing. A larger paste is sent in parts.
	maxInput = 128 << 10
	// hostWindow stands for the app window on the host in Info.Controller.
	hostWindow = "host"
	// maxCols and maxRows are more than sessions.Manager.Resize allows.
	maxCols, maxRows = 1000, 1000
)

// retryAfter is the time between attempts to connect again. The last one repeats.
var retryAfter = []time.Duration{time.Second, 2 * time.Second, 5 * time.Second, 10 * time.Second, 30 * time.Second}

// Open connects to "foxterm connect" on a host. SSH.Open is the real one.
type Open func(ctx context.Context, address, command string) (conn net.Conn, usedCommand string, err error)

type Config struct {
	Host Host
	// Key is the one that the host has approved.
	Key ed25519.PrivateKey
	// App is the version of this app.
	App  string
	Open Open
	// OnOutput is called in order for each viewer.
	OnOutput func(session.Output)
	// OnChange is called when State has changed.
	OnChange func()
	// OnCommand is told which command has worked.
	OnCommand func(command string)
	// OnProjects is told all projects of the host, with its IDs, each time the host sends them.
	OnProjects func(projects []session.Project)
	// OnPresence is called when People has changed.
	OnPresence func()
	// OnControl is called when Controls has changed.
	OnControl func()
	// OnControlNews is told what has happened to the control of a terminal for this computer, with its ID.
	OnControlNews func(api.News)
	// OnDraft is told, in order, what has changed in a shared draft that was opened, with the ID of the
	// terminal.
	OnDraft func(api.DraftState)
	// OnComments is called when CommentCounts has changed.
	OnComments func()

	// desk is the clipboard of this computer, or nil if FoxTerm cannot use it.
	desk *clipDesk
}

// Status is the state of the connection.
type Status string

const (
	Connecting Status = "connecting"
	Online     Status = "online"
	// Waiting means that the app tries again by itself.
	Waiting Status = "waiting"
	// Stopped means that the user has to do something first, and then choose to connect.
	Stopped Status = "stopped"
)

// State is what the app window shows about a host.
type State struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Address string `json:"address"`
	// OS is the runtime.GOOS there, or empty before the first connection.
	OS     string `json:"os"`
	Status Status `json:"status"`
	// Message says why there is no connection.
	Message string `json:"message"`
	// Login means that ssh needs the user, in a terminal.
	Login    bool              `json:"login"`
	Projects []session.Project `json:"projects"`
	// Fresh means that the host has sent Projects over the current connection. Otherwise they are from an
	// earlier one, also for a moment while Status is Online.
	Fresh bool `json:"-"`
	// Ports are the ports that are on, and those that were turned off for a reason, see Forward.
	Ports []Forward `json:"ports"`
}

// Client keeps a connection to one host. Its methods take and return IDs that start with the ID of
// the host.
type Client struct {
	cfg    Config
	prefix string
	ctx    context.Context // ends with Close
	cancel context.CancelFunc
	ended  chan struct{}
	retry  chan struct{}

	mu       sync.Mutex
	host     Host
	os       string
	status   Status
	message  string
	login    bool
	projects []session.Project // with the IDs of the host
	fresh    bool              // projects are from the current connection, or from the last one
	link     *link             // nil while offline
	watches  []*watch
	last     uint32 // number of the last watch
	// started has the terminals that were opened from here. They get the size of this window.
	started map[string]bool
	// forward has the ports that are on, see forward.go. It has its own lock, which is taken before
	// mu if both are.
	forward *forwarder
	// place is where the user is on the host, and people is who the host says is there, see presence.go.
	// Both have the IDs of the host.
	place  api.PresenceArgs
	people []api.Someone
	// controls is who the host says has control of terminals, with its IDs, see control.go.
	controls []api.Control
	// nextDraft is when changes of a shared draft can be sent again, see shared.go.
	nextDraft time.Time
	// comments is what the host says about the comments on its terminals, with its IDs, see comments.go. It
	// is nil while offline, and for a host without them.
	comments []api.CommentCount
	// screen is the window that shows the screen of the host, or nil, see screen.go.
	screen *screenViewer
}

// watch is a terminal that the app window shows. It stays the same when the connection is made again.
type watch struct {
	terminal string // the ID of the host
	id       string // of the viewer in this app
	number   uint32
	viewer   string // the ID that the host has for the viewer
	seq      uint64
	// first gets the size of the first screen.
	first chan api.SizeArgs
}

// Start connects to a host, and keeps the connection until Close.
func Start(cfg Config) *Client {
	ctx, cancel := context.WithCancel(context.Background())
	c := &Client{
		cfg: cfg, prefix: cfg.Host.ID + ":", ctx: ctx, cancel: cancel, ended: make(chan struct{}), retry: make(chan struct{}, 1),
		host: cfg.Host, status: Connecting, started: map[string]bool{},
	}
	c.forward = newForwarder(c)
	go c.run(ctx)
	return c
}

// Close ends the connection, and turns the ports off. The terminals on the host keep running.
func (c *Client) Close() {
	c.forward.close()
	c.cancel()
	<-c.ended
}

// Retry connects right away, also after an error that waits for the user.
func (c *Client) Retry() {
	select {
	case c.retry <- struct{}{}:
	default:
	}
}

func (c *Client) run(ctx context.Context) {
	defer close(c.ended)
	for attempt := 0; ; attempt++ {
		select {
		case <-c.retry:
		default:
		}
		online, err := c.session(ctx)
		if ctx.Err() != nil {
			return
		}
		if online {
			attempt = 0
		}
		var e *Error
		permanent := errors.As(err, &e) && e.Permanent
		if permanent {
			// The user has to do something first, such as after this computer was removed there.
			c.forward.offAll(err.Error())
		}
		c.set(func() {
			c.status, c.message, c.login = Waiting, err.Error(), e != nil && e.Login
			if permanent {
				c.status = Stopped
			}
		})
		var wait <-chan time.Time
		if !permanent {
			wait = time.After(retryAfter[min(attempt, len(retryAfter)-1)])
		}
		select {
		case <-wait:
		case <-c.retry:
			attempt = -1
		case <-ctx.Done():
			return
		}
		if permanent {
			c.set(func() { c.status, c.message, c.login = Connecting, "", false })
		}
	}
}

func (c *Client) set(fn func()) {
	c.mu.Lock()
	fn()
	c.mu.Unlock()
	c.cfg.OnChange()
	c.signalScreen() // its window says why there is no connection
}

// dial connects, and proves both computers to each other.
func dial(ctx context.Context, cfg Config, accept wire.Accept) (conn *wire.Conn, command string, hello wire.Hello, err error) {
	raw, command, err := cfg.Open(ctx, cfg.Host.Address, cfg.Host.Command)
	if err != nil {
		return nil, "", hello, err
	}
	conn, err = wire.Client(ctx, raw, cfg.Key, accept)
	if err != nil {
		raw.Close()
		return nil, "", hello, err
	}
	_ = conn.SetDeadline(time.Now().Add(OpenTimeout))
	mine := api.Hello(cfg.App)
	if own, ok := ctx.Value(ownConnection{}).(wire.Hello); ok {
		mine = own
	}
	_, hello, err = wire.Greet(conn, mine)
	if err != nil {
		raw.Close()
		var version *wire.VersionError
		if errors.As(err, &version) {
			err = &Error{Permanent: true, Message: err.Error()}
		}
		return nil, "", hello, err
	}
	_ = conn.SetDeadline(time.Time{})
	return conn, command, hello, nil
}

// session connects once, and returns when the connection has ended. online tells whether it was made.
func (c *Client) session(ctx context.Context) (online bool, err error) {
	cfg := c.cfg
	c.mu.Lock()
	cfg.Host = c.host
	c.mu.Unlock()
	otherKey := false
	conn, command, hello, err := dial(ctx, cfg, func(key ed25519.PublicKey) error {
		err := wire.Pin(cfg.Host.Key)(key)
		otherKey = err != nil
		return err
	})
	if otherKey {
		return false, &Error{Permanent: true, Message: "The other computer has a different key than before. " +
			"If you have replaced its key, remove the computer here and add it again. Otherwise, this may be another computer."}
	} else if err != nil {
		return false, err
	}
	l := newLink(conn, c.event, c.output)
	l.features = hello.Features
	defer func() {
		l.close(errLost)
		<-l.done
	}()
	stop := context.AfterFunc(ctx, func() { l.close(ctx.Err()) })
	defer stop()
	c.mu.Lock()
	c.fresh = false
	c.mu.Unlock()
	// Deferred before the next one, so that it runs after it: nothing puts the list of a lost connection
	// back.
	defer c.setPeople(nil)
	defer c.setControls(nil)
	defer c.setComments(nil)
	read := make(chan struct{})
	go func() { l.run(); close(read) }()
	// Nothing of this connection may arrive after the next one has started.
	defer func() { l.close(errLost); <-read }()

	if err := l.ping(ctx); err != nil {
		return false, err
	}
	list, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	if err := l.call(list, "projects", nil, nil); err != nil {
		var e *api.Error
		if errors.As(err, &e) && e.Code == api.UnknownDevice {
			err = &Error{Permanent: true, Message: "This computer is not approved on the other one anymore. Remove the other computer here and add it again."}
		}
		return false, err
	}
	go l.keepAlive()
	if slices.Contains(l.features, api.FeatureComments) {
		l.tell(api.CommentCounts, nil) // the counts come as events from now on
	}
	if command != cfg.Host.Command && c.cfg.OnCommand != nil {
		c.cfg.OnCommand(command)
	}
	c.mu.Lock()
	c.host.Command, c.os = command, hello.OS
	c.link, c.status, c.message, c.login = l, Online, "", false
	watches := slices.Clone(c.watches)
	c.mu.Unlock()
	c.cfg.OnChange()
	c.forward.signal()
	c.signalScreen()
	if slices.Contains(hello.Features, api.FeaturePresence) {
		go c.present(l)
	}
	for _, w := range watches {
		go func() {
			if err := c.begin(ctx, l, w); err != nil && l.running() {
				c.forget(w) // the terminal is gone
			}
		}()
	}
	select {
	case <-l.done:
	case <-c.retry:
		// The user has a reason not to trust that the connection still works.
	}
	c.mu.Lock()
	c.link = nil
	for _, w := range c.watches {
		w.viewer, w.number = "", 0
	}
	c.mu.Unlock()
	return true, errLost
}

func (l *link) running() bool {
	select {
	case <-l.done:
		return false
	default:
		return true
	}
}

// State returns the last known projects also while there is no connection.
func (c *Client) State() State {
	ports := c.forward.states()
	c.mu.Lock()
	defer c.mu.Unlock()
	return State{
		ID: c.host.ID, Name: c.host.Name, Address: c.host.Address, OS: c.os,
		Status: c.status, Message: c.message, Login: c.login, Projects: c.projectsLocked(), Fresh: c.status == Online && c.fresh,
		Ports: ports,
	}
}

func (c *Client) Projects() []session.Project {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.projectsLocked()
}

func (c *Client) projectsLocked() []session.Project {
	out := make([]session.Project, len(c.projects))
	for i, p := range c.projects {
		out[i] = c.projectLocked(p)
	}
	return out
}

func (c *Client) projectLocked(p session.Project) session.Project {
	p.ID = c.prefix + p.ID
	p.Terminals = slices.Clone(p.Terminals)
	for i := range p.Terminals {
		p.Terminals[i] = c.infoLocked(p.Terminals[i])
	}
	return p
}

// infoLocked changes the IDs, and sees control from this computer: Controller is "" if it has it.
func (c *Client) infoLocked(t session.Info) session.Info {
	switch {
	case t.Controller == "":
		t.Controller = hostWindow
	case slices.ContainsFunc(c.watches, func(w *watch) bool { return w.viewer == t.Controller }):
		t.Controller = ""
	}
	t.ID, t.ProjectID = c.prefix+t.ID, c.prefix+t.ProjectID
	return t
}

func (c *Client) event(name string, data []byte) {
	switch name {
	case api.Projects:
		var list []session.Project
		if json.Unmarshal(data, &list) == nil {
			list = distinct(list)
			if c.cfg.OnProjects != nil {
				c.cfg.OnProjects(list)
			}
			c.set(func() { c.projects, c.fresh = list, true })
			c.forward.keep(list) // after the projects are set, see forwarder.turnOn
		}
	case api.Screen, api.Size:
		var size api.SizeArgs
		if json.Unmarshal(data, &size) != nil {
			return
		}
		// The window reserves memory for this size, so it does not take any number from elsewhere.
		size.Cols, size.Rows = min(max(size.Cols, 1), maxCols), min(max(size.Rows, 1), maxRows)
		c.mu.Lock()
		w := c.byNumberLocked(size.Watch)
		if w == nil {
			c.mu.Unlock()
			return
		}
		if w.first != nil {
			w.first <- size
			w.first = nil
			c.mu.Unlock()
			return
		}
		w.seq++
		by := size.By
		if by != "" && by == w.viewer {
			by = w.id
		}
		o := session.Output{ID: c.prefix + w.terminal, Viewer: w.id, Seq: w.seq, Reset: name == api.Screen,
			Size: &session.Size{Cols: size.Cols, Rows: size.Rows, By: by}}
		c.mu.Unlock()
		c.cfg.OnOutput(o)
	case api.PeopleChanged:
		var list api.People
		if json.Unmarshal(data, &list) == nil {
			c.setPeople(cleanPeople(list.People))
		}
	case api.ControlChanged:
		var list api.Controls
		if json.Unmarshal(data, &list) == nil {
			c.setControls(cleanControls(list.Terminals))
		}
	case api.CommentsChanged:
		var list api.CommentCountList
		if json.Unmarshal(data, &list) == nil {
			c.setComments(cleanComments(list.Terminals))
		}
	case api.DraftChanged:
		var draft api.DraftState
		if json.Unmarshal(data, &draft) == nil {
			c.draftChanged(draft)
		}
	case api.ControlNews:
		var news api.News
		if json.Unmarshal(data, &news) == nil {
			c.controlNews(news)
		}
	case api.End:
		var end api.OfWatch
		if json.Unmarshal(data, &end) != nil {
			return
		}
		c.mu.Lock()
		w := c.byNumberLocked(end.Watch)
		c.mu.Unlock()
		if w != nil {
			c.forget(w)
		}
	}
}

// distinct removes projects and terminals that the window could not tell apart. An app never sends
// such a list, but the window would stop working with one.
func distinct(list []session.Project) []session.Project {
	seen := map[string]bool{}
	repeated := func(key string) bool {
		again := seen[key]
		seen[key] = true
		return again
	}
	list = slices.DeleteFunc(list, func(p session.Project) bool { return repeated(p.ID) })
	for i, p := range list {
		list[i].Terminals = slices.DeleteFunc(p.Terminals, func(t session.Info) bool {
			return repeated(p.ID+" "+t.Name) || repeated("terminal "+t.ID)
		})
	}
	return list
}

func (c *Client) output(number uint32, data []byte) {
	c.mu.Lock()
	w := c.byNumberLocked(number)
	if w == nil {
		c.mu.Unlock()
		return
	}
	w.seq++
	o := session.Output{ID: c.prefix + w.terminal, Viewer: w.id, Seq: w.seq, Data: data}
	c.mu.Unlock()
	c.cfg.OnOutput(o)
}

func (c *Client) byNumberLocked(number uint32) *watch {
	if i := slices.IndexFunc(c.watches, func(w *watch) bool { return w.number == number && number != 0 }); i >= 0 {
		return c.watches[i]
	}
	return nil
}

func (c *Client) forget(w *watch) {
	c.mu.Lock()
	c.watches = slices.DeleteFunc(c.watches, func(o *watch) bool { return o == w })
	c.mu.Unlock()
}

// begin asks the host for a terminal.
func (c *Client) begin(ctx context.Context, l *link, w *watch) error {
	c.mu.Lock()
	c.last++
	number := c.last
	w.number = number
	c.mu.Unlock()
	var result api.WatchResult
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	if err := l.call(ctx, "watch", api.WatchArgs{Watch: number, Terminal: w.terminal}, &result); err != nil {
		return err
	}
	c.set(func() {
		if w.number == number {
			w.viewer = result.Viewer
		}
	})
	return nil
}

// online returns the connection.
func (c *Client) online() (*link, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.link == nil {
		return nil, errOffline
	}
	return c.link, nil
}

func (c *Client) call(op string, args, result any) error {
	l, err := c.online()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	return l.call(ctx, op, args, result)
}

// own removes the ID of the host from an ID.
func (c *Client) own(id string) string { return strings.TrimPrefix(id, c.prefix) }

// Attach shows a terminal. The first screen has no contents: they follow as output.
func (c *Client) Attach(id string) (session.Attached, error) {
	l, err := c.online()
	if err != nil {
		return session.Attached{}, err
	}
	first := make(chan api.SizeArgs, 1)
	c.mu.Lock()
	w := &watch{terminal: c.own(id), id: c.prefix + rand.Text(), first: first}
	c.watches = append(c.watches, w)
	c.mu.Unlock()
	if err := c.begin(context.Background(), l, w); err != nil {
		c.forget(w)
		return session.Attached{}, err
	}
	c.mu.Lock()
	started := c.started[w.terminal]
	delete(c.started, w.terminal)
	c.mu.Unlock()
	if started {
		_ = c.TakeControl(id, w.id)
	}
	select {
	case size := <-first:
		return session.Attached{Screen: session.Screen{Cols: size.Cols, Rows: size.Rows}, Viewer: w.id}, nil
	case <-l.done:
		// The watch goes on with the next connection, but the window does not know its ID.
		c.forget(w)
		return session.Attached{}, errLost
	}
}

func (c *Client) watched(viewer string) *watch {
	c.mu.Lock()
	defer c.mu.Unlock()
	if i := slices.IndexFunc(c.watches, func(w *watch) bool { return w.id == viewer }); i >= 0 {
		return c.watches[i]
	}
	return nil
}

// number returns the number of a viewer on the current connection.
func (c *Client) number(viewer string) (uint32, error) {
	w := c.watched(viewer)
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case c.link == nil:
		return 0, errOffline
	case w == nil || w.number == 0:
		return 0, errors.New("The terminal is no longer shown here.")
	}
	return w.number, nil
}

func (c *Client) Detach(viewer string) {
	number, err := c.number(viewer)
	if w := c.watched(viewer); w != nil {
		c.forget(w)
	}
	if err == nil {
		_ = c.call("unwatch", api.OfWatch{Watch: number}, nil)
	}
}

// Input types into a terminal. While there is no connection nothing is typed, also not later.
func (c *Client) Input(id, viewer, data, confirmID string) error {
	for part := range parts(data) {
		number, err := c.number(viewer)
		if err != nil {
			return err
		}
		l, err := c.online()
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), inputTimeout)
		err = l.call(ctx, "input", api.InputArgs{Watch: number, Data: part, ConfirmID: confirmID}, nil)
		cancel()
		if err != nil {
			return err
		}
	}
	return nil
}

// parts splits text between two characters.
func parts(data string) func(func(string) bool) {
	return func(yield func(string) bool) {
		for len(data) > maxInput {
			n := maxInput
			for n > maxInput-utf8.UTFMax && !utf8.RuneStart(data[n]) {
				n--
			}
			if !yield(data[:n]) {
				return
			}
			data = data[n:]
		}
		yield(data)
	}
}

func (c *Client) Resize(id, viewer string, cols, rows int) (ok bool, err error) {
	number, err := c.number(viewer)
	if err != nil {
		return false, err
	}
	err = c.call("resize", api.SizeArgs{Watch: number, Cols: cols, Rows: rows}, &ok)
	return ok, err
}

func (c *Client) TakeControl(id, viewer string) error {
	number, err := c.number(viewer)
	if err != nil {
		return err
	}
	return c.call("take-control", api.OfWatch{Watch: number}, nil)
}

func (c *Client) Answer(id, confirmID string, a session.Answer) error {
	return c.call("confirm", api.ConfirmArgs{Terminal: c.own(id), ConfirmID: confirmID, OK: a.OK, Shown: a.Shown, Empty: a.Empty}, nil)
}

// opened is for the operations that open a terminal.
func (c *Client) opened(op string, args any) (session.Info, error) {
	var out session.Info
	if err := c.call(op, args, &out); err != nil {
		return session.Info{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.started[out.ID] = true
	return c.infoLocked(out), nil
}

func (c *Client) Start(o session.StartOptions) (session.Info, error) {
	return c.opened("start", api.StartArgs{ProjectID: c.own(o.ProjectID), Kind: o.Kind, Name: o.Name, Model: o.Model, PermissionMode: o.PermissionMode})
}

func (c *Client) Open(id string) (session.Info, error) {
	return c.opened("open", api.OfTerminal{Terminal: c.own(id)})
}

func (c *Client) Remove(id string) error {
	return c.call("remove", api.OfTerminal{Terminal: c.own(id)}, nil)
}

func (c *Client) project(op string, args api.ProjectArgs) (session.Project, error) {
	var out session.Project
	if err := c.call(op, args, &out); err != nil {
		return session.Project{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.projectLocked(out), nil
}

func (c *Client) CreateProject(name, path string) (session.Project, error) {
	return c.project("create-project", api.ProjectArgs{Name: name, Path: path})
}

func (c *Client) RenameProject(id, name string) (session.Project, error) {
	return c.project("rename-project", api.ProjectArgs{ProjectID: c.own(id), Name: name})
}

func (c *Client) ChangeProjectFolder(id, path string) (session.Project, error) {
	return c.project("change-folder", api.ProjectArgs{ProjectID: c.own(id), Path: path})
}

func (c *Client) MoveProject(id, before string, pinned bool) error {
	return c.call("move-project", api.MoveArgs{ProjectID: c.own(id), Before: c.own(before), Pinned: pinned}, nil)
}

func (c *Client) RemoveProject(id string) error {
	return c.call("remove-project", api.ProjectArgs{ProjectID: c.own(id)}, nil)
}

func (c *Client) Models(_ context.Context, kind session.Kind) (out []session.Model, err error) {
	err = c.call("models", api.ModelsArgs{Kind: kind}, &out)
	return out, err
}

// Defaults returns what the settings of the host say a new terminal starts with.
func (c *Client) Defaults() (out api.Defaults, err error) {
	err = c.call("defaults", nil, &out)
	return out, err
}

// ListFolder returns the folders in a folder on the host. See api.FolderArgs.
func (c *Client) ListFolder(path, child string) (out api.Folder, err error) {
	err = c.call("list-folder", api.FolderArgs{Path: path, Child: child}, &out)
	return out, err
}

// Pair asks for approval on a host that is not known yet. onCode gets the code to compare with the
// one on the host. The connection to the host was made by ssh, which has checked its key, so the key
// of the app there is accepted and kept.
func Pair(ctx context.Context, cfg Config, deviceName string, onCode func(code string)) (Host, error) {
	host := cfg.Host
	if host.Name != access.CleanName(host.Name) || host.Name == "" {
		return Host{}, errors.New("Enter a name for the computer.")
	}
	conn, command, _, err := dial(ctx, cfg, func(ed25519.PublicKey) error { return nil })
	if err != nil {
		return Host{}, err
	}
	l := newLink(conn, func(string, []byte) {}, func(uint32, []byte) {})
	defer l.close(errLost)
	go l.run()
	go l.keepAlive()
	onCode(conn.Code)
	if err := l.call(ctx, api.Enroll, api.EnrollArgs{Name: deviceName}, nil); err != nil {
		if ctx.Err() != nil {
			return Host{}, ctx.Err()
		}
		return Host{}, err
	}
	host.ID, host.Key, host.Command = strings.ToLower(rand.Text()[:10]), conn.Peer, command
	return host, nil
}
