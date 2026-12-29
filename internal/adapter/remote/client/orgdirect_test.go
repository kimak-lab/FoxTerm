package client

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/h3"
	"foxterm/internal/adapter/remote/host"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/session"
	"foxterm/internal/usecase/guests"
	"foxterm/protocol/cert"
)

func onLoopback(texts []string) (out []netip.AddrPort) {
	for _, s := range texts {
		out = append(out, netip.MustParseAddrPort(s))
	}
	return out
}

// withHoles is overInternet, with a way around the relay. dug counts the ports of the host.
func withHoles(t *testing.T) (g *team, relay *between, dug *int) {
	dug = new(int)
	dig := func() (*h3.Hole, []string, error) {
		h, err := h3.NewHole()
		if err != nil {
			return nil, nil, err
		}
		t.Cleanup(h.Close)
		return h, []string{"127.0.0.1:" + strconv.Itoa(h.Port())}, nil
	}
	hole = func(ctx context.Context, p guests.Place, from []string) ([]string, func(context.Context) (net.Conn, error), error) {
		if p.Org != "acme" || len(from) != 1 {
			return nil, nil, errors.New("not for this one")
		}
		h, mine, err := dig()
		g.mu.Lock()
		*dug++
		g.mu.Unlock()
		return mine, func(ctx context.Context) (net.Conn, error) { return h.Accept(ctx, onLoopback(from)) }, err
	}
	t.Cleanup(func() { hole = nil })
	g, relay = overInternet(t)
	g.open.cfg.Hole = func(context.Context, OrgHost) ([]string, func(context.Context, []string) (net.Conn, error), func(), error) {
		h, mine, err := dig()
		return mine, func(ctx context.Context, to []string) (net.Conn, error) { return h.Dial(ctx, onLoopback(to)) }, h.Close, err
	}
	return g, relay, dug
}

// letIn has the owner and the user compare the code, and returns it.
func (g *team) letIn() string {
	g.t.Helper()
	r := g.request()
	if err := g.server.ApproveGuest(r.ID); err != nil {
		g.t.Fatal(err)
	}
	g.open.SameCode(g.state().ID, r.Code)
	eventually(g.t, "the project", func() bool { s := g.state(); return s.Status == Online && len(s.Projects) == 1 })
	return r.Code
}

func (g *team) guest() host.GuestConnection {
	if list := g.server.State().Guests; len(list) == 1 {
		return list[0]
	}
	return host.GuestConnection{}
}

func TestWithoutTheRelay(t *testing.T) {
	g, relay, dug := withHoles(t)
	p := g.project("shop")
	g.giveAs(p, access.Full)
	g.connect()
	g.letIn()
	if s := g.state(); !s.Relayed || s.Direct { // the code was for that connection
		t.Errorf("%+v", s)
	}

	direct := func() bool { return g.state().Direct && g.guest().Direct && len(g.state().Projects) == 1 }
	relay.end()
	eventually(t, "it goes directly", direct)
	if c := g.guest(); !c.Relayed || !strings.HasPrefix(c.Address, "127.0.0.1") {
		t.Errorf("%+v", c)
	}
	// What the terminals show does not go through the relay.
	size := func() int { relay.mu.Lock(); defer relay.mu.Unlock(); return relay.seen.Len() }
	before := size()
	id := g.state().ID
	b, err := g.open.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	g.useFakeShell()
	for i := range 10 {
		if _, err := b.Start(session.StartOptions{ProjectID: g.state().Projects[0].ID, Kind: session.Shell, Name: "a-long-name-for-a-terminal-" + strconv.Itoa(i)}); err != nil {
			t.Fatal(err)
		}
	}
	eventually(t, "the terminals", func() bool { return len(g.state().Projects[0].Terminals) == 10 })
	if n := size() - before; n > 5000 {
		t.Error("the relay had", n)
	}

	// The relay is still the one that ends it: it hears first that somebody was removed.
	start := time.Now()
	relay.end()
	eventually(t, "it ends", func() bool { return !direct() })
	if d := time.Since(start); d > 2*time.Second {
		t.Error(d)
	}
	eventually(t, "it is back", direct)

	// Each side can turn it off.
	places := map[*guests.Store]guests.Place{g.there: acme, g.here: g.desktop().place()} // each has its own accounts
	for name, store := range map[string]*guests.Store{"host": g.there, "client": g.here} {
		if err := store.SetDirect(places[store], false); err != nil {
			t.Fatal(err)
		}
		eventually(t, name+" is on the relay", func() bool {
			s, c := g.state(), g.guest()
			return s.Status == Online && s.Relayed && !s.Direct && c.Relayed && !c.Direct
		})
		if err := store.SetDirect(places[store], true); err != nil {
			t.Fatal(err)
		}
		for _, o := range g.open.all() {
			o.client.set(func() { o.client.noDirect = time.Time{} })
		}
		relay.end()
		eventually(t, name+" has it again", direct)
	}
	if g.mu.Lock(); *dug < 4 {
		t.Error(*dug)
	}
	g.mu.Unlock()

	// Both end if the owner takes it back.
	if err := g.there.SetInternet(acme, false); err != nil {
		t.Fatal(err)
	}
	eventually(t, "nobody is there", func() bool { return len(g.server.State().Guests) == 0 })
}

func TestNoWayAroundTheRelay(t *testing.T) {
	g, relay, dug := withHoles(t)
	tries := 0
	g.open.cfg.Hole = func(context.Context, OrgHost) ([]string, func(context.Context, []string) (net.Conn, error), func(), error) {
		tries++
		return []string{"127.0.0.1:4000"}, func(context.Context, []string) (net.Conn, error) { return nil, errors.New("a router is in the way") }, func() {}, nil
	}
	g.give(g.project("shop"))
	g.connect()
	g.letIn()
	for range 2 {
		before := g.guest().Since
		relay.end()
		eventually(t, "it is back", func() bool {
			s, c := g.state(), g.guest()
			return s.Status == Online && s.Relayed && !s.Direct && len(s.Projects) == 1 && c.Relayed && !c.Direct && c.Since.After(before)
		})
	}
	if g.mu.Lock(); tries != 1 || *dug != 1 { // and not again and again
		t.Error(tries, *dug)
	}
	g.mu.Unlock()
}

// byHand connects through the relay like a client that does not follow the rules.
func (g *team) byHand(output func(uint32, []byte)) (*Client, Config, *link) {
	g.t.Helper()
	h := g.desktop()
	h.Relay, h.Port = true, 0
	cfg := Config{App: "x", guest: &asGuest{g.open, h}}
	o := must(cfg.guest.connect(g.t.Context()))
	hello := must(greet(g.t.Context(), o.conn, "x"))
	if _, err := cfg.guest.approval(g.t.Context(), o.conn, true, func(*Checking) { g.t.Error("waits") }); err != nil {
		g.t.Fatal(err)
	}
	l := newLink(o.conn, func(string, []byte) {}, output)
	l.features = hello.Features
	go l.run()
	g.t.Cleanup(func() { l.close(errLost) })
	return &Client{cfg: cfg, said: make(chan struct{})}, cfg, l
}

func (g *team) approveBudi() {
	g.t.Helper()
	if err := g.there.Approve(must(g.there.Identify("acme", certs(g), cert.Client)), "Budi", "laptop"); err != nil {
		g.t.Fatal(err)
	}
}

// The window of the owner shows one connection, so a guest must not be able to use two.
func TestOnlyOneWay(t *testing.T) {
	g, _, dug := withHoles(t)
	p := g.project("shop")
	g.giveAs(p, access.Full)
	g.useFakeShell()
	terminal := must(g.manager.Start(session.StartOptions{ProjectID: p.ID, Kind: session.Shell, Name: "a"}))
	g.approveBudi()
	watch := func(l *link) error {
		var w api.WatchResult
		return l.call(t.Context(), "watch", api.WatchArgs{Watch: 1, Terminal: terminal.ID}, &w)
	}

	c, cfg, relay := g.byHand(func(uint32, []byte) { t.Error("output that the owner does not know of") })
	d, err := c.withoutRelay(t.Context(), cfg, relay, api.Hello(cfg.App))
	if err != nil {
		t.Fatal(err)
	}
	direct := newLink(d.conn, func(string, []byte) {}, func(uint32, []byte) {})
	go direct.run()
	if err := watch(direct); err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"projects", "watch", "input", "take-control", api.Presence, api.DraftOpen, "start"} {
		if relay.call(t.Context(), op, struct{}{}, nil) == nil {
			t.Error(op, "on the other connection")
		}
	}
	if err := watch(relay); err == nil {
		t.Error("watches on the other connection")
	}
	if s := g.guest(); !s.Direct || len(s.Terminals) != 1 {
		t.Errorf("%+v", s)
	}
	direct.close(errLost)
	eventually(t, "both have ended", func() bool { return len(g.server.State().Guests) == 0 && !relay.running() })

	// One that is used already cannot get another one, and one that is used meanwhile does not get it either.
	_, _, l := g.byHand(func(uint32, []byte) {})
	if err := watch(l); err != nil {
		t.Fatal(err)
	}
	if l.call(t.Context(), api.Direct, api.Places{Addresses: []string{"127.0.0.1:4000"}}, nil) == nil {
		t.Error("a second way for one that is used")
	}
	l.close(errLost)
	c, cfg, relay = g.byHand(func(uint32, []byte) {})
	real := g.open.cfg.Hole
	g.open.cfg.Hole = func(ctx context.Context, h OrgHost) ([]string, func(context.Context, []string) (net.Conn, error), func(), error) {
		mine, dial, end, err := real(ctx, h)
		return mine, func(ctx context.Context, to []string) (net.Conn, error) {
			if err := watch(relay); err != nil {
				t.Error(err)
			}
			return dial(ctx, to)
		}, end, err
	}
	if d, err := c.withoutRelay(t.Context(), cfg, relay, api.Hello(cfg.App)); err == nil {
		d.conn.NetConn().Close()
		t.Error("both are used")
	}

	// Somebody who comes back again and again stays on the relay.
	for range 10 {
		_, _, l := g.byHand(func(uint32, []byte) {})
		_ = l.call(t.Context(), api.Direct, api.Places{Addresses: []string{"127.0.0.1:4000"}}, nil)
		l.close(errLost)
	}
	if g.mu.Lock(); *dug > 5 {
		t.Error(*dug, "ports")
	}
	g.mu.Unlock()

	if err := g.there.SetDirect(acme, false); err != nil {
		t.Fatal(err)
	}
	if _, _, l := g.byHand(func(uint32, []byte) {}); slices.Contains(l.features, api.FeatureDirect) {
		t.Error("the guest would tell their address for nothing")
	}
}

func TestDirectOutlivesItsCertificate(t *testing.T) {
	g, _, _ := withHoles(t)
	g.mu.Lock()
	// More than trustEvery, when the next one comes, and less than this test watches. Certificates only know whole seconds, so
	// with 6 there was sometimes no time left on a busy computer.
	g.life = -cert.Tolerance + 7500*time.Millisecond
	g.mu.Unlock()
	g.give(g.project("shop"))
	g.approveBudi()
	h := g.desktop().pin()
	h.Compared = true
	if err := g.open.keepPin(h); err != nil {
		t.Fatal(err)
	}
	g.connect()
	eventually(t, "it goes directly", func() bool { return g.state().Direct && g.guest().Direct })
	since := g.guest().Since
	for range 9 {
		time.Sleep(time.Second)
		g.server.GuestsChanged()
	}
	if !g.guest().Since.Equal(since) {
		t.Error("another connection")
	}
}
