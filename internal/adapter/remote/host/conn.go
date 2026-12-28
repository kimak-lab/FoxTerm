package host

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"sync"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/wire"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/editor"
	"foxterm/internal/domain/session"
	"foxterm/internal/usecase/sessions"
)

const (
	// maxRunning limits the requests of a connection that run side by side.
	maxRunning = 16
	// maxAgentRunning is the same for agents. They have their own limit, because they wait for a long
	// time, which must not keep the user from typing or the client from getting its pings answered.
	maxAgentRunning = 16
	maxWatches      = 64
	// history is how many lines above the screen a device gets.
	history = 2000
	// window is how much output can be on its way. The network would take much more, and an
	// answer to a request would have to wait behind it.
	window = 512 << 10
	// maxOutput is the size of one frame of output, so that an answer can go in between.
	maxOutput = 32 << 10
	// staleAfter is the age at which a request is refused. The clock of the host can also be set back.
	staleAfter = 5 * time.Second
	// projectsEvery limits how often the list of projects is sent.
	projectsEvery = 50 * time.Millisecond
)

// conn is a connection with one device, approved or not.
type conn struct {
	server  *Server
	raw     net.Conn
	tls     *wire.Conn
	device  string // see access.DeviceID
	address string
	since   time.Time
	// portsOnly is what the client has said in its hello, see api.FeaturePortsOnly.
	portsOnly bool
	// screenOnly is the same for api.FeatureScreenOnly.
	screenOnly bool
	// editorOnly is the same for api.FeatureEditorOnly, and editor is the one that uses it, under mu.
	editorOnly bool
	editor     editor.ID
	// clipKnown means that it also has api.FeatureScreenClipboard.
	clipKnown bool
	// presenceKnown means that the client has api.FeaturePresence, on a connection for terminals.
	presenceKnown bool
	// followKnown means that it also has api.FeatureFollow.
	followKnown bool
	// quiet and typist are about this device for others, see presence.go.
	quiet  quiet
	typist typist
	people chan struct{} // the list of people may have changed
	sent   []byte        // the last one, only for the goroutine that writes
	// link tells this connection apart for control of the terminals, see session.Seat.
	link         string
	controlKnown bool          // the client has api.FeatureControl, on a connection for terminals
	controls     chan struct{} // what the device is told about control may have changed
	sentControls []byte        // the last one, only for the goroutine that writes
	drafts       *draftReader  // the shared drafts that the device has open, see shared.go
	comments     commentsFeed  // see comments.go

	ctx     context.Context // ends with the connection
	cancel  context.CancelFunc
	done    <-chan struct{}
	running chan struct{}
	agents  chan struct{} // like running, for agents
	changed chan struct{}
	// Answers and events are sent before output.
	first chan func(*wire.Writer) error
	later chan func(*wire.Writer) error

	mu           sync.Mutex
	watches      map[uint32]*watch
	subscribed   bool
	place        api.PresenceArgs
	asked        bool              // the client has asked for the list of people
	queued       bool              // the list of people waits to be written
	controlled   bool              // the list of who has control waits to be written
	draftsQueued bool              // what has changed in shared drafts waits to be written
	refused      map[api.Code]bool // what is in the log already
	read         map[string]bool   // sessions whose reading by an agent is in the log already
	browsed      map[string]bool   // projects whose files the log says were looked at, see files.go
	unread       int               // bytes of output without an ack
	acked        *sync.Cond

	// The ports that are on for this connection, and their streams, see ports.go. Only the goroutine
	// that reads sets mux, which is nil until the first port is turned on. On a connection for the screen,
	// the streams are for the clipboard, see clip.go.
	mux     *wire.Mux
	ports   map[api.PortArgs]onPort
	streams map[uint32]portStream
	dialing chan struct{}
	// portsChanged is like changed, for the ports.
	portsChanged chan struct{}
	portFailed   bool // a failure to turn a port on is in the log already

	// screenWindow is for the pictures of the screen, see screen.go. It belongs to screens.mu.
	screenWindow wire.Window
}

type watch struct {
	terminal string
	viewer   *sessions.Viewer
	seat     session.Seat // of the viewer
}

func newConn(s *Server, raw net.Conn, tls *wire.Conn, address string) *conn {
	c := &conn{
		server: s, raw: raw, tls: tls, device: access.DeviceID(tls.Peer), address: address, since: time.Now(),
		running: make(chan struct{}, maxRunning), agents: make(chan struct{}, maxAgentRunning), changed: make(chan struct{}, 1),
		first: make(chan func(*wire.Writer) error, maxRunning), later: make(chan func(*wire.Writer) error),
		watches: map[uint32]*watch{}, refused: map[api.Code]bool{}, read: map[string]bool{}, browsed: map[string]bool{},
		ports: map[api.PortArgs]onPort{}, streams: map[uint32]portStream{}, dialing: make(chan struct{}, maxDialing), portsChanged: make(chan struct{}, 1),
		people: make(chan struct{}, 1), controls: make(chan struct{}, 1), link: rand.Text(), screenWindow: wire.NewWindow(),
	}
	c.drafts = newDraftReader(c.device)
	c.comments.wake = make(chan struct{}, 1)
	c.quiet = quiet{r: tls, changed: func() {
		s.presenceChanged()
		s.screens.silent(c)
	}}
	c.ctx, c.cancel = context.WithCancel(context.Background())
	c.done = c.ctx.Done()
	c.acked = sync.NewCond(&c.mu)
	return c
}

// close ends the connection at once. Closing tls instead could wait for the other side.
func (c *conn) close() {
	c.cancel()
	c.raw.Close()
	c.mu.Lock()
	c.acked.Broadcast()
	mux := c.mux
	c.mu.Unlock()
	if mux != nil {
		mux.Close() // resets the connections to the ports at once
	}
}

// event starts an entry of the log about this device.
func (c *conn) event(name, result string) access.Event {
	e := access.Event{Event: name, Result: result, DeviceID: c.device, Address: c.address}
	if d, ok := c.server.cfg.Access.Device(c.device); ok {
		e.Device, e.Person = d.Name, string(d.Role)
	}
	return e
}

// okResult is the result of an entry of the log about the connection itself.
func (c *conn) okResult() string {
	if c.portsOnly {
		return "ok: for ports"
	}
	if c.screenOnly {
		return "ok: for the screen"
	}
	if c.editorOnly {
		return "ok: for an editor"
	}
	return "ok"
}

// forPortsToo reports whether a connection that is only for ports may ask for an operation.
func forPortsToo(op string) bool {
	switch op {
	case api.Ping, api.PortOn, api.PortOff, api.PortOpen, api.PortWindow, api.PortClose:
		return true
	}
	return false
}

// forScreen reports whether an operation is about the screen. Such ones are only taken on a connection
// that is only for them.
func forScreen(op string) bool {
	switch op {
	case api.ScreenOpen, api.ScreenClose, api.ScreenAck, api.ScreenPointer, api.ScreenControl, api.ScreenInput,
		api.ScreenClipOffer, api.ScreenClipOpen, api.ScreenClipRefuse, api.ScreenClipWindow, api.ScreenClipClose:
		return true
	}
	return false
}

// run handles requests until the connection ends.
func (c *conn) run() {
	defer func() {
		c.close()
		c.endPorts()
		c.server.screens.leave(c)
	}()
	go c.write()
	go c.sendProjects()
	go c.watchPorts()
	go c.sendPeople()
	go c.sendControls()
	go c.sendDrafts()
	go c.sendComments()
	var from io.Reader = c.tls
	if c.presenceKnown || c.screenOnly {
		from = &c.quiet // only such a client sends a sign of life often enough
	}
	r := wire.NewReader(from, wire.MaxToHost)
	for {
		_ = c.raw.SetReadDeadline(time.Now().Add(idleTimeout))
		kind, body, err := r.Next()
		if err != nil {
			return
		}
		if kind == wire.Stream {
			if c.mux.Data(body) != nil {
				return
			}
			continue
		}
		var req api.Request
		if kind != wire.JSON || wire.Decode(body, &req) != nil {
			return // this is not a client that follows the protocol
		}
		c.handle(req)
		if c.mux != nil {
			r.AllowStreams() // only now, so that c.mux is set if a stream frame arrives
		}
	}
}

func (c *conn) write() {
	defer c.close()
	w := wire.NewWriter(c.tls, wire.MaxToClient)
	for {
		var send func(*wire.Writer) error
		select {
		case send = <-c.first:
		default:
			select {
			case send = <-c.first:
			case send = <-c.later:
			case <-c.done:
				return
			}
		}
		_ = c.raw.SetWriteDeadline(time.Now().Add(idleTimeout))
		if send(w) != nil {
			return
		}
	}
}

// send queues a message. It returns false if the connection has ended.
func (c *conn) send(queue chan func(*wire.Writer) error, fn func(*wire.Writer) error) bool {
	select {
	case queue <- fn:
		return true
	case <-c.done:
		return false
	}
}

func (c *conn) answer(id uint64, result any, err error) { c.answerIn(c.first, id, result, err) }

// answerIn is answer with a choice of the queue: in c.later, an answer takes turns with the output.
func (c *conn) answerIn(queue chan func(*wire.Writer) error, id uint64, result any, err error) {
	if id == 0 {
		return
	}
	m := api.Message{ID: id}
	if err == nil {
		m.Result, err = json.Marshal(result)
	}
	if err == nil && len(m.Result) > wire.MaxToClient/2 {
		err = errors.New("The answer is too large.")
	}
	if err != nil {
		m.Result = nil
		if !errors.As(err, &m.Error) {
			m.Error = &api.Error{Code: api.Failed, Message: err.Error()}
		}
	}
	c.send(queue, func(w *wire.Writer) error { return w.JSON(m) })
}

// handle runs a request. Requests that depend on the order run right away, and the others side by side.
func (c *conn) handle(req api.Request) {
	// So that the log does not have "for ports" for a connection that does something else.
	if c.portsOnly && !forPortsToo(req.Op) || c.screenOnly && req.Op != api.Ping && !forScreen(req.Op) ||
		c.editorOnly && req.Op != api.Ping && !forEditor(req.Op) {
		c.refuse(req, access.ErrNoRight)
		return
	}
	switch req.Op {
	case api.Ping:
		c.answer(req.ID, api.Pong{Now: time.Now().UnixMilli()}, nil)
		return
	case api.Enroll:
		var args api.EnrollArgs
		if err := wire.Decode(req.Args, &args); err != nil {
			c.answer(req.ID, nil, err)
			return
		}
		c.start(func() { c.answer(req.ID, struct{}{}, c.server.enroll(c, args.Name)) })
		return
	}

	// The list of devices is asked every time, so that a device that was removed is refused even if
	// its connection is still open.
	if err := c.server.cfg.Access.Can(c.device, permission(req.Op)); err != nil {
		c.refuse(req, err)
		return
	}
	if forScreen(req.Op) && !c.screenOnly || forEditor(req.Op) && !c.editorOnly {
		c.refuse(req, access.ErrNoRight)
		return
	}
	if req.Op == api.Ack {
		var args api.AckArgs
		if wire.Decode(req.Args, &args) == nil {
			c.ack(args.Bytes)
		}
		return
	}
	o, ok := ops[req.Op]
	if !ok {
		c.refuse(req, access.ErrNoRight)
		return
	}
	if age := time.Since(time.UnixMilli(req.At)); !o.late && (age > staleAfter || age < -staleAfter) {
		if req.Op == api.ScreenInput || req.Op == api.ScreenControl {
			c.server.screens.tooLate(c)
		}
		c.answer(req.ID, nil, &api.Error{Code: api.Stale, Message: "This arrived too late on the other computer, so it was not done."})
		return
	}
	run := func() {
		// Again, because it may have waited for others while the device was removed.
		if err := c.server.cfg.Access.Can(c.device, req.Op); err != nil {
			c.refuse(req, err)
			return
		}
		if result, err := o.run(c, req); err != errAnswerLater {
			queue := c.first
			// A piece of a file must not go ahead of the output that shows what was typed.
			if o.files {
				queue = c.later
			}
			c.answerIn(queue, req.ID, result, err)
		}
	}
	switch {
	case o.ordered:
		run()
	case o.files:
		c.startFiles(req.ID, run)
	case o.agent:
		select {
		case c.agents <- struct{}{}:
			c.server.work.Go(func() {
				defer func() { <-c.agents }()
				run()
			})
		default:
			c.answer(req.ID, nil, errAgentBusy)
		}
	default:
		c.start(run)
	}
}

// permission returns the operation whose right is needed. An ack only makes sense with a watch.
func permission(op string) string {
	if op == api.Ack {
		return "watch"
	}
	return op
}

func (c *conn) refuse(req api.Request, err error) {
	e := refused(err)
	c.logRefused("request "+access.CleanName(req.Op), e.Code)
	c.answer(req.ID, nil, e)
}

// refused returns an error of devices.Store.Can for the client.
func refused(err error) *api.Error {
	code := api.NoRight
	switch {
	case errors.Is(err, access.ErrUnknownDevice):
		code = api.UnknownDevice
	case errors.Is(err, access.ErrAgentsOff):
		code = api.AgentsOff
	case errors.Is(err, access.ErrEditorsOff):
		code = api.EditorsOff
	}
	return &api.Error{Code: code, Message: err.Error()}
}

// logRefused writes each reason only once for a connection. A client that keeps trying must not push
// everything else out of the log.
func (c *conn) logRefused(event string, code api.Code) {
	c.mu.Lock()
	logged := c.refused[code]
	c.refused[code] = true
	c.mu.Unlock()
	if !logged {
		c.server.cfg.Access.Log.Add(c.event(event, "refused: "+string(code)))
	}
}

func (c *conn) start(fn func()) {
	select {
	case c.running <- struct{}{}:
	case <-c.done:
		return
	}
	c.server.work.Go(func() {
		defer func() { <-c.running }()
		fn()
	})
}

func (c *conn) markChanged() {
	for _, changed := range []chan struct{}{c.changed, c.portsChanged, c.controls, c.comments.wake} {
		select {
		case changed <- struct{}{}:
		default:
		}
	}
}

// sendProjects sends the list of projects after every change, once the client has asked for it.
func (c *conn) sendProjects() {
	for {
		select {
		case <-c.changed:
		case <-c.done:
			return
		}
		c.mu.Lock()
		subscribed := c.subscribed
		c.mu.Unlock()
		if !subscribed || c.server.cfg.Access.Can(c.device, "projects") != nil {
			continue
		}
		data := marshal(c.projects())
		if len(data) > wire.MaxToClient/2 {
			log.Print("the list of projects is too large for a device")
			continue
		}
		c.send(c.first, func(w *wire.Writer) error { return w.JSON(api.Message{Event: api.Projects, Data: data}) })
		select {
		case <-time.After(projectsEvery):
		case <-c.done:
			return
		}
	}
}

// projects leaves out what clients do not show, because it can be large.
func (c *conn) projects() []session.Project {
	list := c.server.cfg.Manager.Projects()
	for _, p := range list {
		for i := range p.Terminals {
			p.Terminals[i].LastMessage = ""
		}
	}
	return list
}

func (c *conn) ack(n int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.unread = max(0, c.unread-max(0, n))
	c.acked.Broadcast()
}

// follow sends what a terminal shows until the watch ends.
func (c *conn) follow(number uint32, w *watch) {
	event := func(name string, data any) bool {
		m := api.Message{Event: name, Data: marshal(data)}
		return c.send(c.later, func(w *wire.Writer) error { return w.JSON(m) })
	}
	defer event(api.End, api.OfWatch{Watch: number})
	defer c.unwatch(number, w)
	for {
		u, err := w.viewer.Next(c.ctx)
		if err != nil {
			return
		}
		ok := true
		switch {
		case u.Screen != nil:
			ok = event(api.Screen, api.SizeArgs{Watch: number, Cols: u.Screen.Cols, Rows: u.Screen.Rows}) &&
				c.output(number, []byte(u.Screen.Data))
		case u.Size != nil:
			ok = event(api.Size, api.SizeArgs{Watch: number, Cols: u.Size.Cols, Rows: u.Size.Rows, By: u.Size.By})
		default:
			ok = c.output(number, u.Output)
		}
		if !ok {
			return
		}
	}
}

// output sends output, and waits while the client is behind. If that takes long, the viewer drops
// output and goes on with the screen, so the program never waits.
func (c *conn) output(number uint32, data []byte) bool {
	for len(data) > 0 {
		part := data[:min(len(data), maxOutput)]
		data = data[len(part):]
		c.mu.Lock()
		for c.unread >= window && c.ctx.Err() == nil {
			c.acked.Wait()
		}
		c.unread += len(part)
		c.mu.Unlock()
		if !c.send(c.later, func(w *wire.Writer) error { return w.Output(number, part) }) {
			return false
		}
	}
	return true
}
