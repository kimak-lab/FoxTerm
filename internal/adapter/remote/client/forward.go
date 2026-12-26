package client

// The ports that are on. All of them of a computer share one connection to it, next to the one for
// terminals: it is made when the first port is turned on, and closed after the last one is turned off.
// It only lives as long as the connection for terminals. Nothing of this is kept, so after the app has
// started again, no port is on.
//
// A port that was on stays open here while the connection is made again, so that no other program
// takes its number. Connections to it are closed at once meanwhile.
//
// Only the app window may turn a port on. Agents never get a way to this, see Backend and Agents.

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"slices"
	"sync"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/wire"
	"foxterm/internal/domain/session"
)

// ForwardStatus is what a port that the user has turned on does now.
type ForwardStatus string

const (
	// ForwardConnecting waits for the other computer for the first time. The port is not open here yet.
	ForwardConnecting ForwardStatus = "connecting"
	ForwardOn         ForwardStatus = "on"
	// ForwardWaiting keeps the number of a port here while there is no connection.
	ForwardWaiting ForwardStatus = "waiting"
	// ForwardOff is for a port that was turned off by something else than the user. Message says why.
	ForwardOff ForwardStatus = "off"
)

// Forward is what the app window shows about a port that is on, or that was turned off for a reason.
// A port that is not in State.Ports is off.
type Forward struct {
	ProjectID string `json:"projectId"`
	// Remote is the number on the other computer, and Local the one here, which is 0 while the port
	// is not open here.
	Remote int           `json:"remote"`
	Local  int           `json:"local"`
	Status ForwardStatus `json:"status"`
	// Moved and Blocked are those of LocalPort.
	Moved   MoveReason `json:"moved"`
	Blocked bool       `json:"blocked"`
	// Message says what is wrong. A port that is on has one if the last connection to it failed.
	Message string `json:"message"`
}

// offTimeout is how long turning a port off waits for the host. Closing the connection does the same.
const offTimeout = time.Second

// busyAfter is when a port is tried again that the host did not turn on because it was asked too often.
// It is a variable for the tests.
var busyAfter = 10 * time.Second

// forwarder has the ports of one computer that are on. The host knows them by api.PortArgs, with its
// own IDs of the projects.
type forwarder struct {
	client *Client
	ctx    context.Context // ends with close
	cancel context.CancelFunc
	wake   chan struct{}
	work   sync.WaitGroup // for run

	mu      sync.Mutex
	on      map[api.PortArgs]*forward
	off     map[api.PortArgs]string // why a port that is not on anymore was turned off
	ending  []api.PortArgs          // to turn off on the host, over link
	link    *link                   // the connection for ports, nil while there is none
	running bool                    // run is
	hurry   bool                    // the user waits, so do not wait before the next attempt
	closed  bool
}

// forward is a port that the user has turned on.
type forward struct {
	port  Port
	local *LocalPort // nil until the host has turned the port on for the first time
	on    *link      // the connection on which the host has the port on
	// again is set once the host may have turned the port on. After that, it is turned on without the
	// user asking, which the host refuses if its user has turned it off, see api.PortOnArgs.
	again   bool
	retry   time.Time // not before, if the host was busy
	message string
	streams map[uint32]bool // the ones of on
}

func newForwarder(c *Client) *forwarder {
	ctx, cancel := context.WithCancel(context.Background())
	return &forwarder{
		client: c, ctx: ctx, cancel: cancel, wake: make(chan struct{}, 1),
		on: map[api.PortArgs]*forward{}, off: map[api.PortArgs]string{},
	}
}

func (f *forwarder) signal() {
	select {
	case f.wake <- struct{}{}:
	default:
	}
}

// changed must be called without a lock.
func (f *forwarder) changed() { f.client.cfg.OnChange() }

// name is the name of the other computer, for messages.
func (f *forwarder) name() string {
	f.client.mu.Lock()
	defer f.client.mu.Unlock()
	return f.client.host.Name
}

func (f *forwarder) tooOld() string {
	return fmt.Sprintf("FoxTerm on %s is too old for this.", f.name())
}

// turnOn takes the ID that the host has for the project.
func (f *forwarder) turnOn(project string, port Port) error {
	f.mu.Lock()
	err := f.turnOnLocked(api.PortArgs{ProjectID: project, Port: port.Remote}, port)
	f.mu.Unlock()
	if err != nil {
		return err
	}
	f.signal()
	f.changed()
	return nil
}

func (f *forwarder) turnOnLocked(key api.PortArgs, port Port) error {
	// Under f.mu, so that keep cannot miss a project that is removed meanwhile.
	f.client.mu.Lock()
	l, name := f.client.link, f.client.host.Name
	there := slices.ContainsFunc(f.client.projects, func(p session.Project) bool { return p.ID == key.ProjectID })
	f.client.mu.Unlock()
	switch {
	case f.closed || l == nil:
		return errOffline
	case !slices.Contains(l.features, api.FeaturePorts):
		return fmt.Errorf("FoxTerm on %s is too old for this.", name)
	case !there:
		return errors.New("This project is no longer there.")
	}
	delete(f.off, key)
	if f.on[key] == nil {
		f.on[key] = &forward{port: port, streams: map[uint32]bool{}}
		f.hurry = true
	}
	if !f.running {
		f.running = true
		f.work.Go(f.run)
	}
	return nil
}

// turnOff is what the user does.
func (f *forwarder) turnOff(project string, remote int) {
	key := api.PortArgs{ProjectID: project, Port: remote}
	f.mu.Lock()
	f.turnOffLocked(key, "")
	delete(f.off, key)
	f.mu.Unlock()
	f.signal()
	f.changed()
}

// turnOffLocked frees the number of a port here, and breaks off its connections. A reason is kept to
// be shown.
func (f *forwarder) turnOffLocked(key api.PortArgs, reason string) {
	p := f.on[key]
	if p == nil {
		return
	}
	delete(f.on, key)
	// The streams first: a Mux does not notice each connection that is closed from outside.
	for id := range p.streams {
		p.on.mux.Reset(id)
	}
	if p.local != nil {
		p.local.Close()
	}
	if f.link != nil {
		f.ending = append(f.ending, key)
	}
	if reason != "" {
		f.off[key] = reason
	}
}

// change takes over another choice of the user for the number here.
func (f *forwarder) change(project string, port Port) {
	key := api.PortArgs{ProjectID: project, Port: port.Remote}
	f.mu.Lock()
	switch p := f.on[key]; {
	case p == nil:
	// Another number than the one the port has, or no choice anymore for one that has the chosen number.
	case p.local != nil && port.Local != p.local.Number && (port.Local != 0 || p.local.Moved == MovedChosen):
		f.turnOffLocked(key, "")
	default:
		p.port = port
	}
	f.mu.Unlock()
	f.signal()
}

// keep turns off the ports of projects that are gone.
func (f *forwarder) keep(projects []session.Project) {
	there := map[string]bool{}
	for _, p := range projects {
		there[p.ID] = true
	}
	f.mu.Lock()
	gone := false
	for _, key := range slices.Collect(maps.Keys(f.on)) {
		if !there[key.ProjectID] {
			f.turnOffLocked(key, "")
			gone = true
		}
	}
	maps.DeleteFunc(f.off, func(key api.PortArgs, _ string) bool { return !there[key.ProjectID] })
	f.mu.Unlock()
	if gone {
		f.signal()
		f.changed()
	}
}

// offAll turns all ports off, because of something that does not end by itself.
func (f *forwarder) offAll(reason string) {
	f.mu.Lock()
	n := len(f.on)
	for _, key := range slices.Collect(maps.Keys(f.on)) {
		f.turnOffLocked(key, reason)
	}
	f.mu.Unlock()
	if n > 0 {
		f.signal()
		f.changed()
	}
}

// close frees all numbers at once, and then waits until the connection has ended.
func (f *forwarder) close() {
	f.mu.Lock()
	f.closed = true
	for _, key := range slices.Collect(maps.Keys(f.on)) {
		f.turnOffLocked(key, "")
	}
	clear(f.off)
	f.mu.Unlock()
	f.cancel()
	f.work.Wait()
}

func (f *forwarder) states() []Forward {
	prefix := f.client.prefix
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []Forward{}
	for key, p := range f.on {
		s := Forward{ProjectID: prefix + key.ProjectID, Remote: key.Port, Status: ForwardConnecting, Message: p.message}
		if p.local != nil {
			s.Local, s.Moved, s.Blocked, s.Status = p.local.Number, p.local.Moved, p.local.Blocked, ForwardWaiting
			if p.on != nil {
				s.Status = ForwardOn
			}
		}
		out = append(out, s)
	}
	for key, reason := range f.off {
		out = append(out, Forward{ProjectID: prefix + key.ProjectID, Remote: key.Port, Status: ForwardOff, Message: reason})
	}
	slices.SortFunc(out, func(a, b Forward) int {
		return cmp.Or(cmp.Compare(a.ProjectID, b.ProjectID), cmp.Compare(a.Remote, b.Remote))
	})
	return out
}

// idle ends run if there is nothing left to do.
func (f *forwarder) idle() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.closed && len(f.on) > 0 {
		return false
	}
	f.running = false
	return true
}

// run keeps a connection for ports while ports are on.
func (f *forwarder) run() {
	var failed *link // the connection for terminals at the time of the last failure
	var wait <-chan time.Time
	attempt := 0
	for !f.idle() {
		f.mu.Lock()
		if f.hurry {
			f.hurry, wait, attempt = false, nil, 0
		}
		f.mu.Unlock()
		// A new connection for terminals means that the network works again, so try at once.
		if terminals, err := f.client.online(); err == nil && (terminals != failed || wait == nil) {
			if terminals != failed {
				attempt = 0
			}
			started := time.Now()
			err := f.connect(terminals)
			if err == nil {
				failed, wait = nil, nil
				continue
			}
			if f.ctx.Err() != nil {
				continue
			}
			// The host ends the connection for ports of a device when the same device makes another one.
			// Only one that has lasted starts over, so that two apps with the same key do not take turns
			// every second.
			if time.Since(started) >= retryAfter[len(retryAfter)-1] {
				attempt = 0
			}
			f.lost(err)
			failed, wait = terminals, time.After(retryAfter[min(attempt, len(retryAfter)-1)])
			attempt++
		}
		select {
		case <-wait:
			wait = nil
		case <-f.wake:
		case <-f.ctx.Done():
		}
	}
}

// lost notes why the ports that are on have no connection.
func (f *forwarder) lost(err error) {
	var e *Error
	if errors.As(err, &e) && e.Permanent {
		f.offAll(e.Message)
		return
	}
	name := f.name()
	message := lostMessage(name)
	if errors.Is(err, ErrNoAnswer) || errors.Is(err, errTimeout) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) {
		message = fmt.Sprintf("%s did not answer in time. FoxTerm tries again.", name)
	}
	f.mu.Lock()
	for _, p := range f.on {
		p.message = message
	}
	f.mu.Unlock()
	f.changed()
}

// connect makes the connection for ports, and turns the ports on over it until it ends. It returns nil
// once no port is left.
func (f *forwarder) connect(terminals *link) error {
	if !slices.Contains(terminals.features, api.FeaturePorts) {
		f.offAll(f.tooOld())
		return nil
	}
	f.client.mu.Lock()
	cfg := f.client.cfg
	cfg.Host = f.client.host // with the command that has worked
	f.client.mu.Unlock()

	ctx, cancel := context.WithCancel(f.ctx)
	defer cancel()
	// It goes over the same network as the connection for terminals, and ends with that one.
	go func() {
		select {
		case <-terminals.done:
			cancel()
		case <-ctx.Done():
		}
	}()
	conn, _, hello, err := dial(WithOwnConnection(ctx, api.PortsHello(cfg.App)), cfg, wire.Pin(cfg.Host.Key))
	if err != nil {
		return err
	}
	if !slices.Contains(hello.Features, api.FeaturePorts) {
		conn.NetConn().Close()
		f.offAll(f.tooOld())
		return nil
	}
	l := newLink(conn, nil, func(uint32, []byte) {})
	l.features = hello.Features
	l.event = func(name string, data []byte) { f.event(l, name, data) }
	l.mux = wire.NewMux(wire.MuxConfig{
		Data: func(id uint32, data []byte) error {
			err := l.w.Stream(id, data)
			if err != nil {
				l.close(errLost)
			}
			return err
		},
		Window: func(id uint32, n int) { l.tell(api.PortWindow, api.PortWindowArgs{Stream: id, Bytes: n}) },
		Abort:  func(id uint32) { l.tell(api.PortClose, api.PortStreamArgs{Stream: id}) },
	})
	stop := context.AfterFunc(ctx, func() { l.close(errLost) })
	defer stop()
	read := make(chan struct{})
	go func() { l.run(); close(read) }()
	defer func() {
		l.close(errLost)
		<-read
		l.mux.Wait()
	}()
	if err := l.ping(ctx); err != nil {
		return err
	}
	go l.keepAlive()

	f.mu.Lock()
	f.link, f.ending, f.hurry = l, nil, false
	f.mu.Unlock()
	defer f.down(l)
	for {
		if l.running() {
			// Ports that were turned off first, so that one that was turned on again stays on.
			f.mu.Lock()
			ending := f.ending
			f.ending = nil
			f.mu.Unlock()
			for _, key := range ending {
				done, cancel := context.WithTimeout(ctx, offTimeout)
				_ = l.call(done, api.PortOff, key, nil)
				cancel()
			}
		}

		f.mu.Lock()
		var key api.PortArgs
		var next *forward
		var later <-chan time.Time
		var soonest time.Time
		for k, p := range f.on {
			switch {
			case p.on == l && p.local != nil:
			case time.Now().Before(p.retry):
				if soonest.IsZero() || p.retry.Before(soonest) {
					soonest, later = p.retry, time.After(time.Until(p.retry))
				}
			default:
				key, next = k, p
			}
		}
		left, ending := len(f.on), len(f.ending)
		f.mu.Unlock()
		switch {
		case !l.running():
			return errLost
		case ending > 0:
			continue
		case left == 0:
			return nil
		case next != nil:
			if err := f.portOn(ctx, l, key, next); err != nil {
				return err
			}
			continue
		}
		select {
		case <-f.wake:
		case <-later:
		case <-l.done:
			return errLost
		}
	}
}

// lostMessage is for a port whose connection to the computer with a name has ended.
func lostMessage(name string) string {
	return fmt.Sprintf("The connection to %s was lost. FoxTerm connects again.", name)
}

// down forgets a connection that has ended.
func (f *forwarder) down(l *link) {
	message := lostMessage(f.name())
	f.mu.Lock()
	if f.link == l {
		f.link, f.ending = nil, nil
	}
	for _, p := range f.on {
		if p.on == l {
			p.on, p.message = nil, message
			clear(p.streams) // the Mux of l resets them
		}
	}
	f.mu.Unlock()
	f.changed()
}

// portOn asks the host to turn a port on, and then opens it here. An error ends the connection.
func (f *forwarder) portOn(ctx context.Context, l *link, key api.PortArgs, p *forward) error {
	f.mu.Lock()
	if f.on[key] != p {
		f.mu.Unlock()
		return nil
	}
	args := api.PortOnArgs{PortArgs: key, Again: p.again}
	p.again = true
	f.mu.Unlock()

	call, cancel := context.WithTimeout(ctx, callTimeout)
	err := l.call(call, api.PortOn, args, nil)
	cancel()
	if err != nil {
		return f.refused(key, p, args.Again, err)
	}

	f.mu.Lock()
	if f.on[key] != p {
		f.mu.Unlock()
		return nil // turned off meanwhile, so it is in f.ending
	}
	p.on, p.message = l, ""
	port, open := p.port, p.local == nil
	f.mu.Unlock()
	if open {
		// Not under the lock, because it can take a while.
		local, err := OpenLocal(port, func(conn *net.TCPConn) { f.carry(key, p, conn) })
		f.mu.Lock()
		switch {
		case f.on[key] != p || p.port != port:
			if local != nil {
				local.Close() // with another choice, it is opened again
			}
		case err != nil:
			f.turnOffLocked(key, err.Error())
		default:
			p.local = local
		}
		f.mu.Unlock()
	}
	f.changed()
	return nil
}

// refused handles a port that the host did not turn on.
func (f *forwarder) refused(key api.PortArgs, p *forward, again bool, err error) error {
	var e *api.Error
	// PortNotOn means that the connection has ended.
	if !errors.As(err, &e) || e.Code == api.PortNotOn {
		return err
	}
	switch e.Code {
	case api.UnknownDevice, api.NoRight:
		f.offAll(e.Message)
		return nil
	}
	name := f.name()
	f.mu.Lock()
	if f.on[key] == p {
		switch e.Code {
		case api.Busy:
			// The host has not turned it on, so the next time is like this one.
			p.again, p.retry = again, time.Now().Add(busyAfter)
			p.message = "Ports were turned on too often. FoxTerm tries again in a moment."
		case api.Stale:
			p.again, p.retry = again, time.Now().Add(time.Second)
		case api.PortTurnedOff:
			f.turnOffLocked(key, fmt.Sprintf("%s turned this port off.", name))
		case api.NotFound:
			f.turnOffLocked(key, fmt.Sprintf("This project is no longer on %s.", name))
		default:
			f.turnOffLocked(key, e.Message)
		}
	}
	f.mu.Unlock()
	f.changed()
	return nil
}

// event takes what the host says about ports.
func (f *forwarder) event(l *link, name string, data []byte) {
	var err error
	switch name {
	case api.PortWindow:
		var a api.PortWindowArgs
		if err = json.Unmarshal(data, &a); err == nil {
			err = l.mux.Credit(a.Stream, a.Bytes)
		}
	case api.PortClose:
		var a api.PortStreamArgs
		if err = json.Unmarshal(data, &a); err == nil {
			err = l.mux.Drop(a.Stream)
		}
	case api.PortOff:
		var off api.PortOffEvent
		if err = json.Unmarshal(data, &off); err == nil {
			f.turnedOffThere(off)
		}
	}
	if err != nil {
		l.close(errLost)
	}
}

// turnedOffThere takes a port off that the host has turned off. It is not turned on again by itself.
// It is marked as off if the user of the host has done it, and is just gone like its project otherwise.
func (f *forwarder) turnedOffThere(off api.PortOffEvent) {
	key, message := off.PortArgs, ""
	if !off.Gone {
		message = fmt.Sprintf("%s turned this port off.", f.name())
	}
	f.mu.Lock()
	// Not one that was turned on just now, and that the host has not been asked about.
	if p := f.on[key]; p != nil && p.again {
		f.turnOffLocked(key, message)
	}
	f.mu.Unlock()
	f.signal()
	f.changed()
}

// carry passes one connection on to the port of the host. It is closed at once while there is no
// connection to the host.
func (f *forwarder) carry(key api.PortArgs, p *forward, conn *net.TCPConn) {
	f.mu.Lock()
	l := p.on
	ok := f.on[key] == p && l != nil
	f.mu.Unlock()
	if !ok {
		return
	}
	var answer *pending
	id, err := l.mux.Open(func(id uint32) (err error) {
		answer, err = l.send(api.PortOpen, api.PortOpenArgs{Stream: id, PortArgs: key})
		if err != nil {
			l.close(errLost)
		}
		return err
	})
	if err != nil {
		if errors.Is(err, wire.ErrTooManyStreams) {
			f.note(key, p, l, err.Error())
		}
		return
	}
	f.mu.Lock()
	if f.on[key] != p || p.on != l {
		f.mu.Unlock()
		l.forget(answer)
		l.mux.Reset(id)
		return
	}
	p.streams[id] = true
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		if p.on == l { // another connection numbers its streams from the start
			delete(p.streams, id)
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	if err := l.await(ctx, answer, nil, nil); err != nil {
		var e *api.Error
		switch {
		case errors.As(err, &e):
			_ = l.mux.Drop(id)
			f.failed(key, p, l, e)
		default:
			l.mux.Reset(id)
			if errors.Is(err, errTimeout) {
				f.note(key, p, l, fmt.Sprintf("%s did not answer in time.", f.name()))
			}
		}
		return
	}
	f.note(key, p, l, "")
	<-l.mux.Start(id, conn)
}

// failed says why the host did not connect to a port.
func (f *forwarder) failed(key api.PortArgs, p *forward, l *link, e *api.Error) {
	switch e.Code {
	case api.NothingListens:
		f.note(key, p, l, fmt.Sprintf("Nothing listens on port %d on %s.", key.Port, f.name()))
	case api.PortNotOn, api.NotFound, api.Stale:
		// The host says so in another way, or the next connection works.
	default:
		f.note(key, p, l, e.Message)
	}
}

// note sets the message of a port that is on.
func (f *forwarder) note(key api.PortArgs, p *forward, l *link, message string) {
	f.mu.Lock()
	change := f.on[key] == p && p.on == l && p.message != message
	if change {
		p.message = message
	}
	f.mu.Unlock()
	if change {
		f.changed()
	}
}
