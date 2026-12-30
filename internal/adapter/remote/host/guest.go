package host

import (
	"bytes"
	"cmp"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/wire"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/session"
	"foxterm/internal/usecase/guests"
	"foxterm/internal/usecase/sessions"
	"foxterm/protocol/cert"
	"foxterm/protocol/proof"
)

// Members of organizations have a connection of their own kind, with operations of its own. It has nothing of conn, whose
// operations are for the owner: something that is added there does not reach a guest.
//
// A guest learns only about the projects that are shared with them, also not that something has happened in another one.

const (
	maxGuests       = 32
	maxGuestsOf     = 8 // of one member
	maxGuestWatches = 32
	// refusedTimeout is how long a guest who is refused has to read why.
	refusedTimeout = 2 * time.Second
)

// guestEvery is how often a guest is checked who is let in only until some time. What is sent is checked every time.
var guestEvery = 10 * time.Second

// Sharing is what the gate for guests needs. Without it, there is no gate.
type Sharing struct {
	Store *guests.Store
	// Cert returns the key and the certificate of this computer as a host in an organization.
	Cert func(org string) (ed25519.PrivateKey, []byte, error)
	// OnMeet is called when a device of a guest connects for the first time.
	OnMeet func(GuestConnection)
	// OnAsk is called when a member asks to be approved.
	OnAsk func(GuestRequest)
	// Hole opens a port for one connection from the addresses of a guest over the internet. It returns the ones of this
	// computer, and accept waits for the connection. It is nil if connections always stay on the relay.
	// It is also for the other computers of the owner.
	Hole func(ctx context.Context, p guests.Place, from []string) (mine []string, accept func(context.Context) (net.Conn, error), err error)
	// OnOwn is called when a computer of the owner has got into the list of devices by itself, see ownjoin.go.
	OnOwn func(access.Device)
	// OnScreen is called when a guest starts to watch the screen.
	OnScreen func(GuestConnection)
	// NoScreens reports whether the relay of an organization does not carry screens. It can be nil.
	NoScreens func(guests.Place) bool
	// OnEvent is told what guests do, for the log of their organization. It can be nil, and must not block.
	OnEvent func(access.Event)
}

// log writes an event, and passes it on if it is about a guest.
func (s *Server) log(e access.Event) {
	s.cfg.Access.Log.Add(e)
	if e.Guest != nil && s.cfg.Sharing != nil && s.cfg.Sharing.OnEvent != nil {
		e.Time = time.Now()
		s.cfg.Sharing.OnEvent(e)
	}
}

// GuestConnection is a guest who is connected now.
type GuestConnection struct {
	access.Guest
	// Groups are the IDs of the groups that the guest is in.
	Groups []string `json:"groups"`
	Name   string   `json:"name"`
	// Device is the thumbprint of the key of their computer.
	Device string `json:"device"`
	// Computer is what they call it.
	Computer string    `json:"computer"`
	Address  string    `json:"address"`
	Since    time.Time `json:"since"`
	// Terminals are the ones that they watch, also if they hide where they are.
	Terminals []string `json:"terminals"`
	// Relayed means that they came over the internet, and Code is then the same on their screen. Address is empty, unless
	// they are also Direct: then the relay does not carry what they do.
	Relayed bool   `json:"relayed"`
	Direct  bool   `json:"direct"`
	Code    string `json:"code"`
}

// relayed is the address in the log of whoever came over the internet. Only the relay knows the real one.
const relayed = "relay"

type guestConn struct {
	pipe
	server  *Server
	guest   access.Guest // never changes, unlike the rest of visitor
	id      string       // for the others, see api.Someone
	address string
	relayed bool // it came over the internet, see approve.go
	// screenOnly is what the guest has said in the hello. Such a connection is for the screen, and any other one is not.
	screenOnly   bool
	screenWindow wire.Window // it belongs to screens.mu
	from         *guestConn  // the connection through the relay that this one has replaced, or nil, see direct.go
	digging      digging
	computer     string
	name         string // the one that the owner has seen, also once nothing is shared anymore
	since        time.Time
	link         string // tells this connection apart for control of the terminals, see session.Seat
	quiet        quiet
	typist       typist
	drafts       *draftReader
	controls     chan struct{} // what the guest is told about control may have changed
	changed      chan struct{} // the list of projects may have changed
	people       chan struct{} // the same for the list of people
	recheck      chan struct{} // see check
	running      chan struct{} // see later

	sentProjects []byte          // the last one, only for sendProjects
	offered      api.ScreenOffer // the same
	// The last ones, only for the goroutine that writes.
	sentPeople, sentControls []byte

	mu         sync.Mutex
	visitor    guests.Visitor
	watches    map[uint32]*guestWatch
	subscribed bool
	asked      bool // for the list of people
	queued     bool // it waits to be written
	// The same for control and for the drafts.
	controlled, draftsQueued bool
	place                    api.PresenceArgs
	refused                  map[api.Code]bool // what is in the log already
}

type guestWatch struct {
	terminal, project, path string
	viewer                  *sessions.Viewer
}

// ServeGuests is Serve for the connections of guests.
func (s *Server) ServeGuests(l net.Listener) error {
	for {
		raw, err := l.Accept()
		if err != nil {
			return err
		}
		s.waitIn(&s.guestsWaiting, raw)
		go s.handleGuest(context.Background(), raw, false, nil)
	}
}

func (s *Server) handleGuest(ctx context.Context, raw net.Conn, fromRelay bool, from *guestConn) {
	defer raw.Close()
	defer s.waitedIn(&s.guestsWaiting, raw)
	if s.cfg.Sharing == nil {
		return
	}
	_ = raw.SetDeadline(time.Now().Add(startTimeout))
	var k known
	if tls, err := wire.GuestServer(ctx, raw, s.certs(&k)); err == nil {
		s.serveGuest(ctx, raw, tls, k, fromRelay, from)
	}
}

// known is who the certificate of a guest belongs to. With why, the organization has signed it, but they cannot come in.
type known struct {
	visitor guests.Visitor
	why     error
}

func (s *Server) certs(k *known) wire.HostCert {
	return func(org string) (ed25519.PrivateKey, []byte, wire.CheckCert, error) {
		key, der, err := s.cfg.Sharing.Cert(org)
		return key, der, func(shown []*x509.Certificate) error {
			k.visitor, k.why = s.cfg.Sharing.Store.Identify(org, shown, cert.Client)
			if errors.Is(k.why, cert.ErrClock) || errors.Is(k.why, guests.ErrRemoved) || errors.Is(k.why, guests.ErrSuspended) {
				return nil // the organization has signed it, so they are told why below
			}
			return k.why
		}, err
	}
}

func (s *Server) serveGuest(ctx context.Context, raw net.Conn, tls *wire.Conn, k known, fromRelay bool, from *guestConn) {
	visitor, why := k.visitor, k.why
	hello := wire.Hello{Protocol: api.Protocol, App: s.cfg.App, OS: api.Hello("").OS, Features: []string{api.FeaturePresence, api.FeatureControl, api.FeatureDrafts, api.FeatureDraftSend}}
	if fromRelay && from == nil && why == nil && s.cfg.Sharing.Hole != nil && s.cfg.Sharing.Store.Direct(place(visitor.Guest)) {
		hello.Features = append(hello.Features, api.FeatureDirect)
	}
	if fromRelay && from == nil {
		hello.Features = append(hello.Features, api.FeatureOwnJoin)
	}
	_, theirs, err := wire.Welcome(tls, hello)
	if err != nil {
		return
	}
	if slices.Contains(theirs.Features, api.FeatureOwnJoin) {
		if fromRelay && from == nil {
			s.joinOwn(tls, k)
		}
		return
	}
	if why == nil {
		why = s.cfg.Sharing.Store.Can(visitor, "projects")
	}
	g := newGuest(s, raw, tls, visitor)
	g.computer = access.CleanName(theirs.Name)
	g.screenOnly = slices.Contains(theirs.Features, api.FeatureScreenOnly)
	if g.relayed, g.from = fromRelay, from; fromRelay && from == nil {
		g.address = relayed
	}
	if from != nil && (visitor.Guest != from.guest || visitor.Device != from.who().Device || g.screenOnly != from.screenOnly) {
		return // somebody else has found the port
	}
	if why == nil {
		s.waitedIn(&s.guestsWaiting, raw)
		s.waitedIn(&s.relayWaiting, raw) // there are fewer of them, see approve, and they wait longer
		why = s.approve(ctx, g)
	}
	if why == nil {
		why = s.addGuest(g)
	}
	if why != nil {
		if s.spendBudget("guest-refused", access.DeviceID(tls.Peer)) {
			s.log(g.event("guest-connect", "refused: "+string(guestError(why).Code)))
		}
		g.turnAway(why)
		return
	}
	defer s.removeGuest(g)
	_ = raw.SetDeadline(time.Time{})
	g.check() // something can have changed before GuestsChanged knew of this one
	g.run()
}

func newGuest(s *Server, raw net.Conn, tls *wire.Conn, v guests.Visitor) *guestConn {
	g := &guestConn{
		server: s, guest: v.Guest, id: guestID(v.Guest, v.Device), address: remoteAddress(raw), since: time.Now(), visitor: v, link: rand.Text(), controls: make(chan struct{}, 1), running: make(chan struct{}, maxRunning),
		changed: make(chan struct{}, 1), people: make(chan struct{}, 1), recheck: make(chan struct{}, 1), watches: map[uint32]*guestWatch{}, refused: map[api.Code]bool{}, screenWindow: wire.NewWindow(),
	}
	g.name = s.cfg.Sharing.Store.Name(v.Guest)
	g.open(raw, tls)
	g.quiet = quiet{r: tls, changed: func() {
		s.presenceChanged()
		s.screens.silent(guestScreen{g})
	}}
	g.drafts = newDraftReader(g.id)
	g.drafts.mask, g.drafts.may = g.mask, g.may(api.DraftOpen)
	return g
}

// guestID is how the others know a device or a member. It starts the same for all of one organization, see sameOrg.
func guestID(g access.Guest, what string) string {
	return "guest-" + proof.Hash(g.Account + "\x00" + g.Org)[:orgTag] + "-" + proof.Hash(g.Account+"\x00"+g.Org+"\x00"+what)
}

const orgTag = 12

func sameOrg(a, b string) bool {
	const n = len("guest-") + orgTag
	return len(a) > n && len(b) > n && a[:n] == b[:n]
}

// person is who the guest is for control of the terminals and in the shared drafts, with every device of theirs. The name is
// the one that the owner has seen, not one that the guest gives.
func (g *guestConn) person() session.Person {
	name, _, _ := strings.Cut(g.name, " <")
	v := g.who()
	return session.Person{ID: guestID(v.Guest, "member "+v.Member), Name: cmp.Or(name, "A member")}
}

func (g *guestConn) seat() session.Seat {
	return session.Seat{Person: g.person(), Device: g.id, Connection: g.link}
}

// mask hides who a guest of another organization is.
func (g *guestConn) mask(who string, p api.Person) (string, api.Person) {
	if !strings.HasPrefix(p.ID, "guest-") || sameOrg(p.ID, g.id) {
		return who, p
	}
	return "other", api.Person{ID: "other", Name: "Somebody else"}
}

func guestError(err error) *api.Error {
	if e, ok := errors.AsType[*api.Error](err); ok {
		return e
	}
	if e := approvalError(err); e != nil {
		return e
	}
	code := api.NoRight
	switch {
	case errors.Is(err, cert.ErrClock):
		return &api.Error{Code: api.ClockWrong, Message: "The certificate of your computer is not valid at this time. Check the clock of both computers."}
	case errors.Is(err, guests.ErrRemoved):
		code = api.Removed
	case errors.Is(err, access.ErrNotShared):
		code = api.NotShared
	}
	return &api.Error{Code: code, Message: err.Error()}
}

// turnAway tells a guest why they are refused. Nothing else runs on the connection yet.
func (g *guestConn) turnAway(why error) {
	_ = g.raw.SetDeadline(time.Now().Add(refusedTimeout))
	if wire.NewWriter(g.tls, wire.MaxToClient).JSON(api.Message{Event: api.Refused, Data: marshal(guestError(why))}) == nil && g.tls.CloseWrite() == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(g.tls, wire.MaxToHost)) // otherwise the end could overtake the answer
	}
	g.end()
}

func (s *Server) addGuest(g *guestConn) error {
	s.mu.Lock()
	of := 0
	for _, o := range s.guests {
		if o.guest == g.guest && o != g.from {
			of++
		}
	}
	if s.closed || len(s.guests) >= maxGuests || of >= maxGuestsOf {
		s.mu.Unlock()
		return &api.Error{Code: api.Busy, Message: "Too many are connected to the other computer."}
	}
	if g.from != nil && !g.from.replace() {
		s.mu.Unlock()
		return errGuestTime // it has gone on without this one
	}
	s.guests = append(s.guests, g)
	s.work.Add(1)
	s.mu.Unlock()
	first := s.cfg.Sharing.Store.Meet(g.visitor) // not before, or the owner would never hear of one that was refused above
	if s.spendBudget("guest-connect", g.id) {
		if e := g.event("guest-connect", g.okResult()); g.from == nil && !g.screenOnly {
			s.log(e)
		} else {
			s.cfg.Access.Log.Add(e) // the organization knows of it from the other one
		}
	}
	if first && s.cfg.Sharing.OnMeet != nil {
		s.cfg.Sharing.OnMeet(g.state())
	}
	s.cfg.OnChange()
	s.presenceChanged()
	return nil
}

func (s *Server) removeGuest(g *guestConn) {
	defer s.work.Done()
	s.mu.Lock()
	s.guests = slices.DeleteFunc(s.guests, func(o *guestConn) bool { return o == g })
	s.mu.Unlock()
	s.drafts.drop(g.drafts)
	s.cfg.Manager.Disconnected(g.link) // nothing of this connection runs anymore that could take control again
	if g.from != nil {
		g.from.end()
	} else if s.spendBudget("guest-disconnect", g.id) {
		if g.screenOnly {
			s.cfg.Access.Log.Add(g.event("guest-disconnect", g.okResult()))
		} else {
			s.log(g.event("guest-disconnect", "ok"))
		}
	}
	s.cfg.OnChange()
	s.presenceChanged()
}

func (s *Server) allGuests() []*guestConn {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.guests)
}

// GuestsChanged ends what guests may not see anymore. Call it after every change of Sharing.Store.
func (s *Server) GuestsChanged() {
	s.recheckAsking()
	s.expel()
	s.checkOwn()
	s.drafts.check("") // also of guests who have left
	for _, g := range s.allGuests() {
		g.check()
	}
	s.presenceChanged()
	s.cfg.OnChange()
}

func (g *guestConn) who() guests.Visitor {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.visitor
}

func (g *guestConn) event(name, result string) access.Event {
	v := g.who()
	return access.Event{Event: name, Result: result, Person: g.name, DeviceID: v.Device, Address: g.address, Guest: &v.Guest, GuestDevice: v.Device}
}

func (g *guestConn) okResult() string {
	if g.screenOnly {
		return "ok: for the screen"
	}
	return "ok"
}

func (g *guestConn) state() GuestConnection {
	v := g.who()
	out := GuestConnection{Guest: v.Guest, Groups: append([]string{}, v.Groups...), Name: g.name, Device: v.Device, Computer: g.computer, Address: g.address, Since: g.since, Terminals: []string{}}
	if g.relayed {
		out.Relayed, out.Address, out.Code = true, "", g.tls.Code
	}
	if g.from != nil {
		out.Direct, out.Address = true, g.address
		out.Code = g.from.tls.Code // the one that they have compared
	}
	g.mu.Lock()
	for _, w := range g.watches {
		out.Terminals = append(out.Terminals, w.terminal)
	}
	g.mu.Unlock()
	slices.Sort(out.Terminals)
	out.Terminals = slices.Compact(out.Terminals)
	return out
}

// allows is asked about every project, for everything that a guest gets.
func (g *guestConn) allows(op string, p session.Project) bool {
	return g.server.cfg.Sharing.Store.Allows(g.who(), op, p.ID, p.Path)
}

// may is allows for a project of which only the ID is known.
func (g *guestConn) may(op string) func(project string) bool {
	return func(id string) bool {
		projects := g.server.cfg.Manager.Projects()
		i := slices.IndexFunc(projects, func(p session.Project) bool { return p.ID == id })
		return i >= 0 && g.allows(op, projects[i])
	}
}

// check ends the connection, or what it watches, if it is not allowed anymore.
func (g *guestConn) check() {
	g.server.drafts.check(g.id) // also if the connection ends: nobody waits for them anymore
	if err := g.server.cfg.Sharing.Store.Can(g.who(), "projects"); err != nil {
		g.end()
		return
	}
	if g.relayed {
		ok, err := g.server.cfg.Sharing.Store.MayRelay(g.who())
		if !ok || err != nil || g.from != nil && !g.server.cfg.Sharing.Store.Direct(place(g.guest)) {
			g.end()
			return
		}
	} else if g.server.cfg.Sharing.Store.NeedsApproval(g.who()) {
		g.end() // they have got full access or the screen, and wait for the owner once they connect again
		return
	}
	if g.screenOnly {
		if !g.checkScreen() {
			g.end()
		}
		return
	}
	projects := g.server.cfg.Manager.Projects()
	g.mu.Lock()
	watches := make([]*guestWatch, 0, len(g.watches))
	for _, w := range g.watches {
		watches = append(watches, w)
	}
	g.mu.Unlock()
	for _, w := range watches {
		p, ok := projectOf(projects, w.terminal)
		if !ok || p.ID != w.project || p.Path != w.path || !g.allows("watch", p) {
			w.viewer.Close()
		}
	}
	// Whoever may not type anymore keeps nobody else from it.
	types := map[string]bool{}
	for _, p := range projects {
		types[p.ID] = g.allows("input", p)
	}
	g.server.cfg.Manager.Limit(g.link, types)
	wake(g.changed)
	wake(g.people)
	wake(g.controls)
}

func projectOf(projects []session.Project, terminal string) (session.Project, bool) {
	for _, p := range projects {
		if slices.ContainsFunc(p.Terminals, func(t session.Info) bool { return t.ID == terminal }) {
			return p, true
		}
	}
	return session.Project{}, false
}

func (g *guestConn) run() {
	defer func() {
		g.end()
		g.server.screens.leave(guestScreen{g})
	}()
	go func() { defer g.end(); g.writeAll() }()
	if !g.screenOnly {
		go g.sendProjects()
		go g.sendPeople()
		go g.sendControls()
		go g.sendDrafts()
	}
	t := time.NewTicker(guestEvery)
	go func() {
		defer t.Stop()
		for {
			select {
			case <-t.C:
				g.check()
			case <-g.recheck:
				g.check()
			case <-g.done:
				return
			}
		}
	}()
	r := wire.NewReader(&g.quiet, wire.MaxToHost)
	for {
		_ = g.raw.SetReadDeadline(time.Now().Add(idleTimeout))
		kind, body, err := r.Next()
		if err != nil {
			return
		}
		var req api.Request
		if kind != wire.JSON || wire.Decode(body, &req) != nil {
			return
		}
		g.handle(req)
	}
}

// guestOps are all operations of guests, in the order in which they arrive. Package access decides who may ask for one, and
// each checks the project itself.
var guestOps = map[string]func(*guestConn, api.Request) (any, error){
	"projects": withGuest(func(g *guestConn, _ struct{}) (any, error) {
		g.mu.Lock()
		g.subscribed = true
		g.mu.Unlock()
		wake(g.changed)
		return struct{}{}, nil
	}),
	"watch": withGuest((*guestConn).watch),
	"unwatch": withGuest(func(g *guestConn, a api.OfWatch) (any, error) {
		g.mu.Lock()
		w := g.watches[a.Watch]
		g.mu.Unlock()
		if w != nil {
			w.viewer.Close()
		}
		return struct{}{}, nil
	}),
	api.Presence: withGuest((*guestConn).presence),
	// The others are in guestwork.go.
	api.DraftOpen: func(g *guestConn, req api.Request) (any, error) { return g.server.draftOpen(g.drafter(req.Op), req) },
	api.DraftPush: func(g *guestConn, req api.Request) (any, error) { return g.server.draftPush(g.drafter(req.Op), req) },
	api.DraftSend: func(g *guestConn, req api.Request) (any, error) { return g.server.draftSend(g.drafter(req.Op), req) },
	api.DraftAsk:  func(g *guestConn, req api.Request) (any, error) { return g.server.draftAsk(g.drafter(req.Op), req) },
	api.DraftClose: withGuest(func(g *guestConn, a api.OfTerminal) (any, error) {
		g.server.drafts.leave(g.drafts, a.Terminal)
		return struct{}{}, nil
	}),
	"input":           withGuest((*guestConn).input),
	"resize":          withGuest((*guestConn).resize),
	"take-control":    withGuest((*guestConn).takeControl),
	api.ControlAsk:    withGuest((*guestConn).askControl),
	api.ControlAnswer: withGuest((*guestConn).answerControl),
	"confirm":         withGuest((*guestConn).confirm),
	"start":           later(withGuest((*guestConn).start)),
	"open":            later(withGuest((*guestConn).reopen)),
	"remove":          later(withGuest((*guestConn).remove)),
}

func withGuest[A any](fn func(*guestConn, A) (any, error)) func(*guestConn, api.Request) (any, error) {
	return func(g *guestConn, req api.Request) (any, error) {
		var args A
		if len(req.Args) > 0 {
			if err := wire.Decode(req.Args, &args); err != nil {
				return nil, err
			}
		}
		return fn(g, args)
	}
}

func (g *guestConn) handle(req api.Request) {
	switch req.Op {
	case api.Ping:
		g.answer(req.ID, api.Pong{Now: time.Now().UnixMilli()}, nil)
		return
	case api.Ack:
		var args api.AckArgs
		if wire.Decode(req.Args, &args) == nil {
			g.ack(args.Bytes)
		}
		return
	case api.Renew:
		result, err := withGuest((*guestConn).renew)(g, req)
		g.answer(req.ID, result, err)
		return
	}
	err := g.server.cfg.Sharing.Store.Can(g.who(), req.Op)
	run := guestOps[req.Op]
	if g.screenOnly {
		run = guestScreenOps[req.Op]
	}
	if req.Op == api.Direct {
		run = (*guestConn).startDirect // Go does not take it above, because it leads back to here
	} else if err == nil && !g.use() {
		err = errReplaced
	}
	if err == nil && run == nil {
		err = access.ErrNoRight
	}
	if err != nil {
		e := guestError(err)
		g.mu.Lock()
		logged := g.refused[e.Code]
		g.refused[e.Code] = true
		g.mu.Unlock()
		if !logged && g.server.spendBudget("guest-request", g.id) {
			g.server.log(g.event("request "+access.CleanName(req.Op), "refused: "+string(e.Code)))
		}
		g.answer(req.ID, nil, e)
		return
	}
	result, err := run(g, req)
	if errors.Is(err, errAnswerLater) {
		return
	}
	g.answer(req.ID, result, err)
}

// renew takes the next certificate of the same member and key, so that the connection can stay.
func (g *guestConn) renew(a api.CertArgs) (any, error) {
	x, err := x509.ParseCertificate(a.Cert)
	if err != nil {
		return nil, cert.ErrInvalid
	}
	before := g.who()
	next, err := g.server.cfg.Sharing.Store.Identify(before.Org, []*x509.Certificate{x}, cert.Client)
	if err != nil {
		return nil, guestError(err)
	}
	if next.Guest != before.Guest || next.Device != before.Device {
		return nil, cert.ErrInvalid
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if next.Until.After(g.visitor.Until) || next.Generation > g.visitor.Generation {
		g.visitor = next
		if g.from != nil { // or it would end with its old certificate, and this one with it
			g.from.mu.Lock()
			g.from.visitor = next
			g.from.mu.Unlock()
		}
	}
	// The other way around, the guest needs the next one of this computer.
	_, der, err := g.server.cfg.Sharing.Cert(before.Org)
	return api.CertArgs{Cert: der}, err
}

// errNotHere is the same for a terminal that does not exist and for one that is not shared.
var errNotHere = &api.Error{Code: api.NotFound, Message: "This terminal does not exist, or it is not shared with you."}

func (g *guestConn) watch(a api.WatchArgs) (any, error) {
	p, ok := projectOf(g.server.cfg.Manager.Projects(), a.Terminal)
	if !ok || !g.allows("watch", p) {
		return nil, errNotHere
	}
	seat := g.seat() // it takes the lock
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.watches[a.Watch] != nil {
		return nil, errors.New("This number is in use.")
	}
	if len(g.watches) >= maxGuestWatches {
		return nil, errors.New("Too many terminals are shown at the same time.")
	}
	// Without a history: what is above the screen was there before anything was shared.
	viewer, err := g.server.cfg.Manager.Watch(a.Terminal, sessions.WatchOptions{Seat: seat})
	if err != nil {
		return nil, errNotHere // the text could say more
	}
	w := &guestWatch{terminal: a.Terminal, project: p.ID, path: p.Path, viewer: viewer}
	g.watches[a.Watch] = w
	g.server.work.Go(func() { g.follow(a.Watch, w, p) })
	return api.WatchResult{Viewer: viewer.ID()}, nil
}

func (g *guestConn) follow(number uint32, w *guestWatch, p session.Project) {
	log := func(name string) {
		if g.server.spendBudget(name, g.id) {
			e := g.eventIn(name, p)
			if i := slices.IndexFunc(p.Terminals, func(t session.Info) bool { return t.ID == w.terminal }); i >= 0 {
				e.Terminal = p.Terminals[i].Name
			}
			g.server.log(e)
		}
		g.server.cfg.OnChange()
	}
	log("guest-watch")
	g.show(number, w.viewer, func() bool { return g.allows("watch", p) })
	w.viewer.Close()
	g.mu.Lock()
	delete(g.watches, number)
	g.mu.Unlock()
	log("guest-unwatch")
	g.watchEvent(api.End, api.OfWatch{Watch: number})
}

func (g *guestConn) role(p session.Project) access.Role {
	return g.server.cfg.Sharing.Store.RoleIn(g.who(), p.ID, p.Path)
}

// eventIn is event for something in a project.
func (g *guestConn) eventIn(name string, p session.Project) access.Event {
	e := g.event(name, "ok")
	e.Project, e.ProjectID, e.Role = p.Name, p.ID, g.role(p)
	return e
}

func sharedTerminal(p session.Project, t session.Info, role access.Role) api.SharedTerminal {
	out := api.SharedTerminal{ID: t.ID, ProjectID: p.ID, Project: p.Name, Kind: t.Kind, Name: t.Name, Status: t.Status}
	if role == access.Full {
		out.Resumable, out.Controller, out.ConfirmID, out.Question = t.Resumable, t.Controller, t.ConfirmID, t.Question
	}
	return out
}

// projects has only the fields of api.SharedProject. There is no path, no conversation, and no message among them.
func (g *guestConn) projects() []api.SharedProject {
	out := []api.SharedProject{}
	for _, p := range g.server.cfg.Manager.Projects() {
		if !g.allows("projects", p) {
			continue
		}
		one := api.SharedProject{ID: p.ID, Name: p.Name, Terminals: []api.SharedTerminal{}, Role: g.role(p)}
		for _, t := range p.Terminals {
			one.Terminals = append(one.Terminals, sharedTerminal(p, t, one.Role))
		}
		out = append(out, one)
	}
	return out
}

// sendProjects sends the list only if it is another one: the others would tell that something has happened elsewhere.
func (g *guestConn) sendProjects() {
	for {
		select {
		case <-g.changed:
		case <-g.done:
			return
		}
		g.mu.Lock()
		subscribed := g.subscribed
		g.mu.Unlock()
		if !subscribed {
			continue
		}
		if o := g.offer(); o != g.offered {
			g.offered = o
			if !g.send(g.first, func(w *wire.Writer) error {
				return w.JSON(api.Message{Event: api.ScreenOffered, Data: marshal(o)})
			}) {
				return
			}
		}
		data := marshal(g.projects())
		if bytes.Equal(data, g.sentProjects) || len(data) > wire.MaxToClient/2 {
			continue
		}
		g.sentProjects = data
		if !g.send(g.first, func(w *wire.Writer) error { return w.JSON(api.Message{Event: api.Projects, Data: data}) }) {
			return
		}
		select {
		case <-time.After(projectsEvery):
		case <-g.done:
			return
		}
	}
}

// presence takes where the guest is. Guests do not follow the view of others.
func (g *guestConn) presence(a api.PresenceArgs) (any, error) {
	if a.Hide {
		a.Project, a.Terminal = "", ""
	}
	a.Follow, a.Scroll = "", 0
	g.mu.Lock()
	changed := !g.asked || g.place != a
	g.asked, g.place = true, a
	g.mu.Unlock()
	if changed {
		g.server.presenceChanged()
	}
	return struct{}{}, nil
}

func (g *guestConn) sendPeople() {
	for {
		select {
		case <-g.people:
		case <-g.done:
			return
		}
		g.mu.Lock()
		send := g.asked && !g.queued
		g.queued = g.queued || send
		g.mu.Unlock()
		if !send {
			continue
		}
		if !g.send(g.first, g.writePeople) {
			return
		}
		select {
		case <-time.After(presenceEvery):
		case <-g.done:
			return
		}
	}
}

// writePeople is only called by the goroutine that writes.
func (g *guestConn) writePeople(w *wire.Writer) error {
	g.mu.Lock()
	g.queued = false
	g.mu.Unlock()
	data := marshal(api.People{People: g.server.peopleOf(g.id, g)})
	if bytes.Equal(data, g.sentPeople) || len(data) > wire.MaxToClient/2 {
		return nil
	}
	g.sentPeople = data
	return w.JSON(api.Message{Event: api.PeopleChanged, Data: data})
}

// someone is the entry of a guest in the list of people. The name is the one that the owner has seen, not one that the
// guest gives.
func (g *guestConn) someone() someone {
	person := apiPerson(g.person())
	typing := g.typist.now()
	g.mu.Lock()
	defer g.mu.Unlock()
	return someone{Someone: api.Someone{ID: g.id, Person: person, Project: g.place.Project, Terminal: g.place.Terminal, Typing: typing},
		hidden: g.place.Hide, said: g.asked, guest: g}
}

func (g *guestConn) sameOrg(o *guestConn) bool { return sameOrg(g.id, o.id) }
