package host

// Ports let a device reach what listens on the loopback of this computer. A connection for ports turns
// one on for a project, and then opens streams to it, one for each TCP connection, see wire.Mux.
// Package access gives these operations to the owner only.
//
// A device has one connection for ports: the newest one ends the one before it. So the limits of a
// connection are those of a device.

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/wire"
	"foxterm/internal/domain/access"
)

const (
	// maxPorts is how many ports a connection can have on at the same time.
	maxPorts = 64
	// maxDialing limits the streams that are being connected, also the ones that were broken off and
	// have not noticed yet.
	maxDialing = 2 * wire.MaxStreams

	// fallbackAfter is how long ::1 may take before 127.0.0.1 is tried as well. Windows takes a while
	// to say that nothing listens.
	fallbackAfter = 250 * time.Millisecond
	// dialTimeout is how long connecting to a port may take. Nothing is limited after that.
	dialTimeout = 5 * time.Second

	// A device can turn a port on maxPorts times at once, as after it has connected again, and then once
	// in every portOnEvery. Each time is in the log, which must keep the rest of what happened.
	portOnEvery = 10 * time.Second
)

// onPort is a port that is on.
type onPort struct {
	since time.Time
	// entry is the start of the entries of the log about the port. It is made when the port is turned
	// on, because the device may be gone when it is turned off.
	entry access.Event
}

// turnedOff is a port that the user has turned off for a device.
type turnedOff struct {
	device string
	port   api.PortArgs
}

// budget is how often a device may still do something that is logged each time, such as turn a port on.
type budget struct {
	left float64
	at   time.Time
}

// portStream is a stream to a port.
type portStream struct {
	port api.PortArgs
	// cancel stops connecting.
	cancel context.CancelFunc
}

// ActivePort is a port of this computer that a device has on.
type ActivePort struct {
	DeviceID  string `json:"deviceId"`
	ProjectID string `json:"projectId"`
	// Project is the name of the project.
	Project string    `json:"project"`
	Port    int       `json:"port"`
	Since   time.Time `json:"since"`
}

var (
	errNoSuchProject = &api.Error{Code: api.NotFound, Message: "There is no such project on the other computer."}
	errPortNotOn     = &api.Error{Code: api.PortNotOn, Message: "This port is not on."}
	errPortsBusy     = &api.Error{Code: api.Busy, Message: wire.ErrTooManyStreams.Error()}
	errPortsOften    = &api.Error{Code: api.Busy, Message: "Ports were turned on too often. Wait a moment."}
	errPortTurnedOff = &api.Error{Code: api.PortTurnedOff, Message: "This port was turned off on the other computer."}
)

func (c *conn) projectName(id string) (name string, ok bool) {
	for _, p := range c.server.cfg.Manager.Projects() {
		if p.ID == id {
			return p.Name, true
		}
	}
	return "", false
}

func (c *conn) portOn(args api.PortOnArgs) (any, error) {
	a := args.PortArgs
	c.mu.Lock()
	_, on := c.ports[a]
	full := len(c.ports) >= maxPorts
	c.mu.Unlock()
	if on {
		return struct{}{}, nil
	}
	e := c.event(api.PortOn, "ok")
	name, found := c.projectName(a.ProjectID)
	e.Project = name
	if a.Port >= 1 && a.Port <= 65535 {
		e.Port = a.Port
	}
	var err error
	switch {
	case e.Port == 0:
		err = errors.New("Enter a port number from 1 to 65535.")
	case !found:
		err = errNoSuchProject
	case args.Again && c.server.isTurnedOff(c.device, a):
		err = errPortTurnedOff
	case full:
		err = errors.New("Too many ports are on at the same time.")
	case !c.server.spendBudget(api.PortOn, c.device):
		err = errPortsOften
	}
	if err != nil {
		// Only the first one, so that a client that keeps trying does not fill the log.
		if !c.portFailed {
			c.portFailed = true
			e.Result = "failed"
			c.server.cfg.Access.Log.Add(e)
		}
		return nil, err
	}
	if !args.Again {
		c.server.setTurnedOff(c.device, a, false) // the user of the client asks for it
	}
	portChecked()
	var mux *wire.Mux
	if c.mux == nil {
		if !c.server.takePorts(c) {
			return nil, errPortNotOn // the connection has ended
		}
		mux = c.newMux(api.PortWindow, api.PortClose)
	}
	// Before the port is on, so that the log cannot say that it was turned off first.
	c.server.cfg.Access.Log.Add(e)
	c.mu.Lock()
	if mux != nil {
		c.mux = mux
	}
	c.ports[a] = onPort{since: time.Now(), entry: e}
	c.mu.Unlock()
	// Again, because the project may have been removed before the port was there to be turned off.
	if _, found := c.projectName(a.ProjectID); !found {
		c.turnOff(a, "ok: the project was removed")
		return nil, errNoSuchProject
	}
	// The same for a port that the user here has turned off meanwhile.
	if c.server.isTurnedOff(c.device, a) {
		c.turnOff(a, "ok: turned off here")
		return nil, errPortTurnedOff
	}
	c.server.cfg.OnChange()
	return struct{}{}, nil
}

func (s *Server) isTurnedOff(device string, port api.PortArgs) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.turnedOff[turnedOff{device, port}]
}

func (s *Server) setTurnedOff(device string, port api.PortArgs, off bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if off {
		s.turnedOff[turnedOff{device, port}] = true
	} else {
		delete(s.turnedOff, turnedOff{device, port})
	}
}

// spendBudget reports whether a device may do an operation now. Each has its own budget.
func (s *Server) spendBudget(op, device string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	key := op + " " + device
	b, ok := s.budgets[key]
	if !ok {
		b = budget{left: maxPorts}
	} else {
		b.left = min(maxPorts, b.left+float64(now.Sub(b.at))/float64(portOnEvery))
	}
	b.at = now
	may := b.left >= 1
	if may {
		b.left--
	}
	s.budgets[key] = b
	return may
}

// takePorts makes c the connection for ports of its device, and ends the one that was it. It reports
// false if c has ended, which must not take the place of another one.
func (s *Server) takePorts(c *conn) bool {
	s.mu.Lock()
	if c.ctx.Err() != nil {
		s.mu.Unlock()
		return false
	}
	before := s.ports[c.device]
	s.ports[c.device] = c
	s.mu.Unlock()
	if before != nil {
		before.turnAllOff("ok: replaced by a new connection")
		before.close()
	}
	return true
}

// turnAllOff turns off all ports of a connection.
func (c *conn) turnAllOff(result string) {
	c.mu.Lock()
	on := make([]api.PortArgs, 0, len(c.ports))
	for port := range c.ports {
		on = append(on, port)
	}
	c.mu.Unlock()
	for _, port := range on {
		c.turnOff(port, result)
	}
}

func (c *conn) portOff(a api.PortArgs) (any, error) {
	if c.turnOff(a, "ok") {
		c.server.cfg.OnChange()
	}
	return struct{}{}, nil
}

// turnOff turns a port off, and breaks off its streams. It reports whether the port was on.
func (c *conn) turnOff(port api.PortArgs, result string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	p, on := c.ports[port]
	if !on {
		return false
	}
	delete(c.ports, port)
	for id, s := range c.streams {
		if s.port == port {
			delete(c.streams, id)
			s.cancel()
			c.mux.Reset(id)
		}
	}
	e := p.entry // without a time, so it gets the one of now
	e.Event, e.Result = api.PortOff, result
	// Under the lock, so that endPorts cannot return before this is in the log.
	c.server.cfg.Access.Log.Add(e)
	return true
}

// tellPortOff tells the client that the host has turned a port off, and whether because its project is
// gone. It does not wait for a connection that is busy.
func (c *conn) tellPortOff(port api.PortArgs, gone bool) {
	go c.message(api.PortOff, api.PortOffEvent{PortArgs: port, Gone: gone})
}

// TurnOffPort turns off a port that a device has on, and closes its connections at once. The user of
// the device may turn it on again, but its app may not do that by itself, see api.PortOnArgs. Only the
// app window may call this.
func (s *Server) TurnOffPort(deviceID, projectID string, port int) {
	key, off := api.PortArgs{ProjectID: projectID, Port: port}, false
	// First, so that the port cannot be turned on again between this and the loop.
	s.setTurnedOff(deviceID, key, true)
	s.mu.Lock()
	conns := slices.Clone(s.conns)
	s.mu.Unlock()
	for _, c := range conns {
		if c.device == deviceID && c.turnOff(key, "ok: turned off here") {
			c.tellPortOff(key, false)
			off = true
		}
	}
	if off {
		s.cfg.OnChange()
	}
}

// watchPorts keeps the ports up to date with the projects. It has its own goroutine, and never waits
// for something to be sent, so that a device cannot hold it up by not reading.
func (c *conn) watchPorts() {
	for {
		select {
		case <-c.portsChanged:
		case <-c.done:
			return
		}
		c.syncPorts()
	}
}

// syncPorts turns off the ports of projects that are gone, and notes new names.
func (c *conn) syncPorts() {
	c.mu.Lock()
	on := make([]api.PortArgs, 0, len(c.ports))
	for port := range c.ports {
		on = append(on, port)
	}
	c.mu.Unlock()
	if len(on) == 0 {
		return
	}
	changed := false
	for _, port := range on {
		name, found := c.projectName(port.ProjectID)
		if !found {
			if c.turnOff(port, "ok: the project was removed") {
				c.tellPortOff(port, true)
				changed = true
			}
			continue
		}
		c.mu.Lock()
		if p, ok := c.ports[port]; ok && p.entry.Project != name {
			p.entry.Project = name
			c.ports[port] = p
			changed = true
		}
		c.mu.Unlock()
	}
	if changed {
		c.server.cfg.OnChange()
	}
}

// endPorts turns off the ports of a connection that has ended. c.close has been called.
func (c *conn) endPorts() {
	if c.mux == nil {
		return
	}
	c.mux.Close()
	c.turnAllOff("ok: the connection ended")
	c.mux.Wait()
}

// forPorts reports whether the connection is one for ports.
func (c *conn) forPorts() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.mux != nil && !c.screenOnly && !c.editorOnly
}

func (c *conn) appendPorts(list []ActivePort) []ActivePort {
	c.mu.Lock()
	defer c.mu.Unlock()
	for port, p := range c.ports {
		list = append(list, ActivePort{DeviceID: c.device, ProjectID: port.ProjectID, Project: p.entry.Project, Port: port.Port, Since: p.since})
	}
	return list
}

// sortPorts puts the ports in the order in which they were turned on, and keeps one of those that a
// device has on in two connections, as after it has connected again.
func sortPorts(list []ActivePort) []ActivePort {
	slices.SortFunc(list, func(a, b ActivePort) int {
		return cmp.Or(a.Since.Compare(b.Since), cmp.Compare(a.DeviceID, b.DeviceID), cmp.Compare(a.ProjectID, b.ProjectID), cmp.Compare(a.Port, b.Port))
	})
	type key struct {
		device, project string
		port            int
	}
	seen := map[key]bool{}
	return slices.DeleteFunc(list, func(p ActivePort) bool {
		k := key{p.DeviceID, p.ProjectID, p.Port}
		again := seen[k]
		seen[k] = true
		return again
	})
}

// newMux returns the streams of this connection.
func (c *conn) newMux(window, end string) *wire.Mux {
	return wire.NewMux(wire.MuxConfig{
		Data: func(id uint32, data []byte) error {
			data = slices.Clone(data) // it is written after this returns
			if !c.send(c.later, func(w *wire.Writer) error { return w.Stream(id, data) }) {
				return net.ErrClosed
			}
			return nil
		},
		Window: func(id uint32, n int) { c.message(window, api.PortWindowArgs{Stream: id, Bytes: n}) },
		Abort:  func(id uint32) { c.message(end, api.PortStreamArgs{Stream: id}) },
	})
}

// message sends an event before any output.
func (c *conn) message(event string, data any) {
	m := api.Message{Event: event, Data: marshal(data)}
	c.send(c.first, func(w *wire.Writer) error { return w.JSON(m) })
}

// portOpen takes the number of a new stream, and connects it in the background.
func (c *conn) portOpen(req api.Request) (any, error) {
	var a api.PortOpenArgs
	if err := wire.Decode(req.Args, &a); err != nil {
		return nil, err
	}
	mux := c.mux
	if mux == nil {
		return nil, errPortNotOn
	}
	// First, so that the number is taken also if the stream is refused. The client may break it off
	// before it has the answer.
	switch err := mux.Accept(a.Stream); {
	case errors.Is(err, wire.ErrTooManyStreams):
		return nil, errPortsBusy
	case err != nil:
		c.close() // the client does not follow the protocol
		return nil, err
	}
	refuse := func(err error) (any, error) {
		_ = mux.Drop(a.Stream) // the number was accepted, so this cannot fail
		return nil, err
	}
	select {
	case c.dialing <- struct{}{}:
	default:
		return refuse(errPortsBusy)
	}
	ctx, cancel := context.WithCancel(c.ctx)
	c.mu.Lock()
	_, on := c.ports[a.PortArgs]
	if on {
		c.streams[a.Stream] = portStream{a.PortArgs, cancel}
	}
	c.mu.Unlock()
	if !on {
		cancel()
		<-c.dialing
		return refuse(errPortNotOn)
	}
	c.server.work.Go(func() {
		defer cancel()
		done, err := c.connectStream(ctx, mux, a)
		c.answer(req.ID, struct{}{}, err)
		<-c.dialing
		if done == nil {
			return
		}
		<-done
		c.mu.Lock()
		delete(c.streams, a.Stream)
		c.mu.Unlock()
	})
	return nil, errAnswerLater
}

// connectStream connects a stream to its port. The channel is closed when the stream has ended.
func (c *conn) connectStream(ctx context.Context, mux *wire.Mux, a api.PortOpenArgs) (<-chan struct{}, error) {
	var tcp *net.TCPConn
	// The project is checked before connecting, and again after it, like the port and the device:
	// all of them may be gone meanwhile.
	_, found := c.projectName(a.ProjectID)
	err := error(errNoSuchProject)
	if found {
		if tcp, err = dialLoopback(ctx, a.Port); err == nil {
			if _, found = c.projectName(a.ProjectID); !found {
				err = errNoSuchProject
			} else if can := c.server.cfg.Access.Can(c.device, api.PortOpen); can != nil {
				err = refused(can)
			}
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	_, wanted := c.streams[a.Stream]
	if !wanted {
		err = errPortNotOn // turned off, or broken off by the client
	}
	if err != nil {
		if wanted {
			delete(c.streams, a.Stream)
			_ = mux.Drop(a.Stream)
		}
		if tcp != nil {
			tcp.Close()
		}
		return nil, err
	}
	// Under the lock, so that turnOff cannot run between the check and this.
	return mux.Start(a.Stream, tcp), nil
}

func (c *conn) portWindow(a api.PortWindowArgs) (any, error) {
	if c.mux != nil && c.mux.Credit(a.Stream, a.Bytes) != nil {
		c.close() // the client does not follow the protocol
	}
	return struct{}{}, nil
}

func (c *conn) portClose(a api.PortStreamArgs) (any, error) {
	c.mu.Lock()
	if s, ok := c.streams[a.Stream]; ok {
		delete(c.streams, a.Stream)
		s.cancel()
	}
	c.mu.Unlock()
	if c.mux != nil {
		// A number that was never opened is ignored: its request may have been refused before the number
		// was taken, such as one that arrived too late.
		_ = c.mux.Drop(a.Stream)
	}
	return struct{}{}, nil
}

// portChecked runs between the checks of port-on and the port being on. It is a variable so that the
// tests can change something there.
var portChecked = func() {}

// dialTCP is a variable so that the tests can see and delay what is dialed.
var dialTCP = (&net.Dialer{}).DialContext

// dialLoopback connects to a port of this computer. It dials the addresses ::1 and 127.0.0.1, never a
// name such as localhost, which stands for only one of them on some computers. A program may listen
// on only one of them. ::1 comes first, because browsers choose it if two programs have the number.
func dialLoopback(ctx context.Context, port int) (*net.TCPConn, error) {
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()
	type result struct {
		conn net.Conn
		err  error
	}
	results := make(chan result, 2)
	pending := 0
	dial := func(network, host string) {
		pending++
		go func() {
			conn, err := dialTCP(ctx, network, net.JoinHostPort(host, strconv.Itoa(port)))
			results <- result{conn, err}
		}()
	}
	dial("tcp6", "::1")
	fallback := time.After(fallbackAfter)
	timedOut := false
	for {
		select {
		case <-fallback:
		case r := <-results:
			pending--
			if r.err == nil {
				if pending > 0 {
					go func() { // the other one, which may still connect
						if o := <-results; o.err == nil {
							o.conn.Close()
						}
					}()
				}
				return r.conn.(*net.TCPConn), nil
			}
			var timeout net.Error
			timedOut = timedOut || errors.As(r.err, &timeout) && timeout.Timeout()
		}
		if fallback != nil {
			fallback = nil
			dial("tcp4", "127.0.0.1")
		}
		if pending > 0 {
			continue
		}
		if timedOut {
			return nil, &api.Error{Code: api.Failed, Message: fmt.Sprintf("Port %d on the other computer did not answer.", port)}
		}
		return nil, &api.Error{Code: api.NothingListens, Message: fmt.Sprintf("Nothing listens on port %d on the other computer.", port)}
	}
}
