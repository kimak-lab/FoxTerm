// Package host lets approved devices use the terminals of this computer. The connections come from package h3,
// which listens only while the user has turned remote access on. Anyone in the local network can open one, so
// nothing is trusted before the device has proven its key.
package host

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/netip"
	"slices"
	"sync"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/wire"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/editor"
	"foxterm/internal/domain/files"
	"foxterm/internal/domain/screen"
	"foxterm/internal/domain/session"
	"foxterm/internal/usecase/comments"
	"foxterm/internal/usecase/devices"
	"foxterm/internal/usecase/guests"
	"foxterm/internal/usecase/sessions"
)

const (
	// startTimeout limits everything before the first request.
	startTimeout = 15 * time.Second
	// idleTimeout ends a connection that is silent. Clients send a ping much more often.
	idleTimeout = 30 * time.Second
	// strangerTimeout is how long a device that is not approved may stay without asking for approval.
	strangerTimeout = time.Minute
	// closeTimeout limits how long Close waits. Closing a terminal can take a few seconds, but listing a
	// folder of a network that is gone could take forever.
	closeTimeout = 4 * time.Second

	maxConns     = 64 // of approved devices
	maxStrangers = 8
	maxWaiting   = 32 // that have not proven a key yet
)

type Config struct {
	Manager *sessions.Manager
	Access  *devices.Store
	// App is the version of this app.
	App string
	// Defaults is what the settings say a new terminal starts with.
	Defaults func() api.Defaults
	// OnChange is called when State has changed.
	OnChange func()
	// OnPresence is called when People may have changed.
	OnPresence func()
	// OnControl is called when Controls may have changed.
	OnControl func()
	// OnNews is told what the app window is asked to do, such as to send a shared draft. It can be nil.
	OnNews func(api.News)
	// Identify tells which person uses an approved device. It is nil until there are guests: then every
	// device is one of the owner's.
	Identify func(access.Device) session.Person
	// drafts has the shared drafts, which the Switch keeps while there is no server.
	drafts *drafts
	// comments is like drafts, for the comments. OnComments is called when a device has changed them.
	comments   *commentKeeper
	OnComments func()
	// Screen shares the screen of this computer. It is nil on a system where that is not possible.
	Screen screen.System
	// ClipFiles copies files between the clipboards of the two computers. Without it, only text and images are.
	ClipFiles screen.ClipFileSystem
	// Editors is what editors on devices use. Without it, no device can open a project in one.
	Editors editor.Host
	// Files reads the files of projects, and the folders of this computer.
	Files files.Reader
	// Addrs returns the addresses of this computer. A connection from one of them is refused, and without
	// this, all are.
	Addrs func() ([]netip.Addr, error)
	// Port is the one that is open here, or 0 if devices are not told.
	Port int
	// Sharing lets in members of organizations. It can be nil.
	Sharing *Sharing
}

type Server struct {
	cfg      Config
	drafts   *drafts
	comments *commentKeeper
	screens  *screens // nil if there is no Config.Screen
	digs     []dig    // see mayDig

	mu      sync.Mutex
	conns   []*conn
	waiting []net.Conn // see wait
	guests  []*guestConn
	// guestsWaiting is apart, so that guests cannot push out a computer of the owner.
	guestsWaiting []net.Conn
	// relayWaiting is for what comes through a relay. A computer of the owner can be among them.
	relayWaiting []net.Conn
	// asking are the devices that wait for the owner, and the others are when a member has asked or was refused, see approve.go.
	asking                     []*asking
	guestsAsked, guestsRefused map[access.Guest]time.Time
	enrolment                  *enrolment
	closed                     bool
	// ports has the connection for ports of each device, and budgets how often it may do what is logged.
	ports   map[string]*conn
	budgets map[string]budget
	// turnedOff has the ports that the user of this computer has turned off, see TurnOffPort.
	turnedOff map[turnedOff]bool
	// editorsStopped has the devices whose editors the user of this computer has stopped, see StopEditors.
	editorsStopped map[string]bool
	// files has what the reading of files takes, for each device, see files.go.
	files map[string]*deviceFiles
	// revoked is closed, and replaced, when agents may lose access.
	revoked chan struct{}
	// window and typist are about the user of this computer for others, see presence.go.
	window Window
	typist typist
	// follows has whose view someone follows, by the ID they have in api.Someone, see presence.go.
	follows map[string]following
	// sight limits which projects a device learns about others in. It is nil until there are guests.
	sight func(device, project string) bool

	// agents keeps what agents may use the same while something is done for one of them.
	agents sync.RWMutex
	// starting keeps two agents from opening the last session at the same time.
	starting sync.Mutex

	// work counts the connections in conns until remove has returned, and what they still do. Only add
	// starts from zero, and not anymore once closed is set.
	work sync.WaitGroup
}

func New(cfg Config) *Server {
	if cfg.OnChange == nil {
		cfg.OnChange = func() {}
	}
	if cfg.OnPresence == nil {
		cfg.OnPresence = func() {}
	}
	if cfg.OnControl == nil {
		cfg.OnControl = func() {}
	}
	var s *Server
	if cfg.drafts == nil {
		cfg.drafts = newDrafts(cfg.Manager, func(e access.Event) { s.log(e) }, nil)
	}
	if cfg.OnComments == nil {
		cfg.OnComments = func() {}
	}
	if cfg.comments == nil {
		cfg.comments = newComments(cfg.Manager, comments.Open(nil), func(e access.Event) { cfg.Access.Log.Add(e) })
	}
	s = &Server{cfg: cfg, drafts: cfg.drafts, comments: cfg.comments, revoked: make(chan struct{}), ports: map[string]*conn{}, budgets: map[string]budget{}, turnedOff: map[turnedOff]bool{}, editorsStopped: map[string]bool{}, files: map[string]*deviceFiles{}, follows: map[string]following{}, guestsAsked: map[access.Guest]time.Time{}, guestsRefused: map[access.Guest]time.Time{}}
	s.screens = newScreens(s, cfg.Screen)
	return s
}

// Serve accepts connections until the listener is closed. The listener has asked Admit about their addresses.
func (s *Server) Serve(l net.Listener) error {
	for {
		raw, err := l.Accept()
		if err != nil {
			return err
		}
		s.wait(raw)
		go s.handle(raw)
	}
}

// wait counts a connection that has not proven anything yet. Anyone in the network can open many of them, so the
// oldest one goes when there are too many: a computer that belongs here needs only a moment.
func (s *Server) wait(raw net.Conn) { s.waitIn(&s.waiting, raw) }

func (s *Server) waitIn(list *[]net.Conn, raw net.Conn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		go raw.Close()
	}
	if len(*list) >= maxWaiting {
		go (*list)[0].Close()
		*list = slices.Delete(*list, 0, 1)
	}
	*list = append(*list, raw)
}

func (s *Server) waited(raw net.Conn) { s.waitedIn(&s.waiting, raw) }

func (s *Server) waitedIn(list *[]net.Conn, raw net.Conn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	*list = slices.DeleteFunc(*list, func(o net.Conn) bool { return o == raw })
}

func (s *Server) handle(raw net.Conn) {
	defer raw.Close()
	defer s.waited(raw)
	_ = raw.SetDeadline(time.Now().Add(startTimeout))
	from := remoteAddress(raw)

	// Any device may start a connection, because otherwise it could not ask for approval. Until then
	// it can do nothing else: every request is checked.
	tls, err := wire.Server(context.Background(), raw, s.cfg.Access.Key(), func(ed25519.PublicKey) error { return nil })
	if err == nil {
		s.serve(raw, tls, from, nil, false)
	}
}

// serve goes on with a connection that has proven a key, until it ends. relay and dug are the ones of conn.
func (s *Server) serve(raw net.Conn, tls *wire.Conn, from string, relay *guests.Place, dug bool) {
	hello := api.Hello(s.cfg.App)
	hello.Features = append(hello.Features, api.FeatureNearby)
	if relay != nil && !dug && s.ownMayDig(*relay) {
		hello.Features = append(hello.Features, api.FeatureDirect)
	}
	if s.screens != nil {
		hello.Features = append(hello.Features, api.FeatureScreen, api.FeatureScreenClipboard)
	}
	if s.cfg.Editors != nil {
		hello.Features = append(hello.Features, api.FeatureEditors)
	}
	_, client, err := wire.Welcome(tls, hello)
	if err != nil {
		var version *wire.VersionError
		if errors.As(err, &version) {
			s.cfg.Access.Log.Add(access.Event{Event: "connect", Result: "refused: version " + access.CleanName(version.Theirs.App),
				DeviceID: access.DeviceID(tls.Peer), Address: from})
		}
		return
	}
	_ = raw.SetDeadline(time.Time{})
	s.waited(raw)

	c := newConn(s, raw, tls, from)
	c.relay, c.dug = relay, dug
	c.portsOnly = slices.Contains(client.Features, api.FeaturePortsOnly)
	c.screenOnly = !c.portsOnly && slices.Contains(client.Features, api.FeatureScreenOnly)
	c.clipKnown = c.screenOnly && slices.Contains(client.Features, api.FeatureScreenClipboard)
	c.editorOnly = !c.portsOnly && !c.screenOnly && slices.Contains(client.Features, api.FeatureEditorOnly)
	special := c.portsOnly || c.screenOnly || c.editorOnly
	c.presenceKnown = !special && slices.Contains(client.Features, api.FeaturePresence)
	c.followKnown = c.presenceKnown && slices.Contains(client.Features, api.FeatureFollow)
	c.controlKnown = !special && slices.Contains(client.Features, api.FeatureControl)
	if !s.add(c) {
		return
	}
	defer s.remove(c)
	if relay != nil {
		s.checkOwn() // it can have been turned off before this one was in the list
	}
	c.run()
}

// remoteAddress is what the log and the window show about where a connection comes from.
func remoteAddress(raw net.Conn) string {
	a, err := netip.ParseAddrPort(raw.RemoteAddr().String())
	if err != nil {
		return ""
	}
	return a.Addr().Unmap().String()
}

// Admit decides whether a connection between two addresses may start. An agent on this computer can connect to it
// too, so its own addresses are refused.
func (s *Server) Admit(from, to netip.Addr) error {
	err := access.CheckAddrs(from.String(), to.String(), s.cfg.Addrs)
	if err != nil {
		s.cfg.Access.Log.Add(access.Event{Event: "connect", Result: "refused: " + err.Error(), Address: from.String()})
	}
	return err
}

func (s *Server) add(c *conn) bool {
	_, approved := s.cfg.Access.Device(c.device)
	s.mu.Lock()
	strangers := 0
	for _, o := range s.conns {
		if _, ok := s.cfg.Access.Device(o.device); !ok {
			strangers++
		}
	}
	if s.closed || !approved && strangers >= maxStrangers || approved && len(s.conns)-strangers >= maxConns {
		s.mu.Unlock()
		return false
	}
	s.conns = append(s.conns, c)
	s.work.Add(1)
	s.mu.Unlock()
	if approved {
		s.cfg.Access.Log.Add(c.event("connect", c.okResult()))
	} else {
		time.AfterFunc(strangerTimeout, func() {
			if _, ok := s.cfg.Access.Device(c.device); !ok && !s.enrolling(c) {
				c.close()
			}
		})
	}
	s.cfg.OnChange()
	s.presenceChanged()
	return true
}

func (s *Server) remove(c *conn) {
	defer s.work.Done()
	s.mu.Lock()
	s.conns = slices.DeleteFunc(s.conns, func(o *conn) bool { return o == c })
	if s.ports[c.device] == c {
		delete(s.ports, c.device)
	}
	s.dropFileRestsLocked(c)
	if s.follows[c.device].conn == c {
		delete(s.follows, c.device)
	}
	s.mu.Unlock()
	s.drafts.drop(c.drafts)
	// Nothing of this connection runs anymore that could take control again.
	s.cfg.Manager.Disconnected(c.link)
	if _, ok := s.cfg.Access.Device(c.device); ok {
		s.cfg.Access.Log.Add(c.event("disconnect", c.okResult()))
	}
	s.cfg.OnChange()
	s.presenceChanged()
}

// drop closes connections right away, without waiting for what is still being sent.
func (s *Server) drop(match func(*conn) bool) {
	s.mu.Lock()
	list := slices.Clone(s.conns)
	s.mu.Unlock()
	for _, c := range list {
		if match(c) {
			c.close()
		}
	}
}

// Changed tells the devices about new projects or terminals.
func (s *Server) Changed() {
	s.drafts.changed()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.conns {
		c.markChanged()
		wake(c.people) // a project or terminal that someone is at may be gone
	}
	for _, g := range s.guests {
		wake(g.recheck) // not here: the manager waits for this function
	}
}

// Remove takes all rights from a device and ends its connections.
func (s *Server) Remove(id string) error {
	d, ok := s.cfg.Access.Device(id)
	if !ok {
		return nil
	}
	before := s.cfg.Access.Devices()
	if err := s.revoke(func() error { return s.cfg.Access.Remove(id) }); err != nil {
		return err
	}
	s.dropRemoved(before)
	s.cfg.Access.Log.Add(access.Event{Event: "remove-device", Result: "ok", Person: string(d.Role), Device: d.Name, DeviceID: d.ID})
	s.cfg.OnChange()
	return nil
}

// dropRemoved disconnects the devices that are not in the list anymore.
func (s *Server) dropRemoved(before []access.Device) {
	gone := map[string]bool{}
	for _, d := range before {
		if _, ok := s.cfg.Access.Device(d.ID); !ok {
			gone[d.ID] = true
		}
	}
	if len(gone) > 0 {
		s.drop(func(c *conn) bool { return gone[c.device] })
	}
}

// ReplaceKey gives this computer another key. All devices have to be approved again.
func (s *Server) ReplaceKey() error {
	err := s.revoke(s.cfg.Access.ReplaceKey)
	// Even if there is no new key, the devices may have been removed.
	s.drop(func(*conn) bool { return true })
	if err != nil {
		return err
	}
	s.cfg.Access.Log.Add(access.Event{Event: "replace-key", Result: "ok"})
	s.cfg.OnChange()
	return nil
}

// Close ends all connections and accepts no new ones. The caller closes the listener. When it returns,
// the connections have written the last of the log, unless one was stuck for closeTimeout.
func (s *Server) Close() {
	s.mu.Lock()
	s.closed = true
	for _, raw := range slices.Concat(s.waiting, s.guestsWaiting, s.relayWaiting) {
		go raw.Close()
	}
	for _, a := range s.asking {
		a.answer <- errGuestTime
	}
	s.asking = nil
	s.mu.Unlock()
	s.CloseEnrolment()
	s.screens.close()
	s.drop(func(*conn) bool { return true })
	for _, g := range s.allGuests() {
		g.end()
	}
	// Nothing can be asked again: the connections have ended, and agentMay checks that with this lock.
	s.agents.Lock()
	s.cfg.Manager.Withdraw(func(session.Info) bool { return true })
	s.agents.Unlock()
	done := make(chan struct{})
	go func() { s.work.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(closeTimeout):
		log.Print("a remote connection is still busy after it was closed")
	}
}

// Connection is a device that is connected now.
type Connection struct {
	DeviceID string    `json:"deviceId"`
	Address  string    `json:"address"`
	Since    time.Time `json:"since"`
	// Relayed means that it came over the internet, and Direct that the relay does not carry it anymore.
	Relayed bool `json:"relayed"`
	Direct  bool `json:"direct"`
}

// State is what the app window shows.
type State struct {
	// Connections does not have the connections for ports or the screen of a device that is connected
	// already.
	Connections []Connection `json:"connections"`
	// Guests are members of organizations.
	Guests []GuestConnection `json:"guests"`
	// Requests are members who wait until the owner lets them in.
	Requests []GuestRequest `json:"requests"`
	// Ports are the ports of this computer that are on, see TurnOffPort.
	Ports []ActivePort `json:"ports"`
	// Editors are the ones on devices that have a project of this computer open, see StopEditors.
	Editors []ActiveEditor `json:"editors"`
	// Screen is what is shared of the screen now, or nil.
	Screen *ScreenSharing `json:"screen"`
	// Enrolment is set while the owner is adding a device.
	Enrolment *Enrolment `json:"enrolment"`
}

func (s *Server) State() State {
	s.mu.Lock()
	out := State{Connections: []Connection{}, Guests: []GuestConnection{}, Requests: []GuestRequest{}, Ports: []ActivePort{}, Editors: []ActiveEditor{}, Enrolment: s.enrolment.state()}
	// Not under s.mu, because asking a connection about its ports takes its lock.
	conns := slices.Clone(s.conns)
	s.mu.Unlock()
	for _, g := range s.allGuests() {
		if !g.isReplaced() && !g.screenOnly {
			out.Guests = append(out.Guests, g.state())
		}
	}
	out.Requests = s.requests()
	out.Screen = s.screens.sharing()
	conns = slices.DeleteFunc(conns, func(c *conn) bool {
		_, ok := s.cfg.Access.Device(c.device)
		return !ok
	})
	special := map[*conn]bool{}
	connected := map[string]bool{} // devices with a connection for something else
	for _, c := range conns {
		if special[c] = c.screenOnly || c.editorOnly || c.forPorts(); !special[c] {
			connected[c.device] = true
		}
		out.Ports = c.appendPorts(out.Ports)
		if e, on := c.activeEditor(); on {
			out.Editors = append(out.Editors, e)
		}
	}
	for _, c := range conns {
		if special[c] {
			if connected[c.device] {
				continue
			}
			connected[c.device] = true
		}
		out.Connections = append(out.Connections, Connection{DeviceID: c.device, Address: c.address, Since: c.since, Relayed: c.relay != nil, Direct: c.dug})
	}
	out.Ports = sortPorts(out.Ports)
	sortEditors(out.Editors)
	return out
}

// marshal encodes a value of this package, which cannot fail.
func marshal(v any) json.RawMessage {
	body, err := json.Marshal(v)
	if err != nil {
		log.Panic(err)
	}
	return body
}
