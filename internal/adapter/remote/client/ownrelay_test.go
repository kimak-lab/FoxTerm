package client

import (
	"context"
	"crypto/ed25519"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"foxterm/internal/adapter/remote/wire"
	"foxterm/internal/domain/access"
	"foxterm/internal/infra/screen/screentest"
	"foxterm/internal/usecase/guests"
)

// away returns the client of a computer of the owner that only reaches the other one through the relay of the team.
func (g *team) away(key ed25519.PrivateKey, others ...OrgHost) *Client {
	g.t.Helper()
	internet := &Internet{
		Hosts:  func() []OrgHost { return append(others, g.desktop()) },
		Open:   func(ctx context.Context, h OrgHost) (net.Conn, error) { return g.open.cfg.OpenRelay(ctx, h) },
		Hole:   g.open.cfg.Hole,
		Direct: func(guests.Place) bool { return true },
	}
	c := Start(Config{Host: Host{ID: "h1", Name: "Desktop", Address: "desktop", Key: g.access.Key().Public().(ed25519.PublicKey)}, Key: key, App: "client",
		Open: func(context.Context, string) (net.Conn, error) { return nil, ErrNoAnswer }, OnChange: func() {}, own: &ownWay{internet: internet}})
	g.t.Cleanup(c.Close)
	return c
}

func (g *team) laptop() ed25519.PrivateKey {
	key := newKey(g.t)
	must(g.access.Add(key.Public().(ed25519.PublicKey), "Laptop"))
	return key
}

func TestOwnComputerOverTheInternet(t *testing.T) {
	system, _ := withScreen(t, true)
	g, relay, _ := withHoles(t)
	key := g.laptop()
	must(0, g.there.SetOwn(acme, false))
	c := g.away(key)
	time.Sleep(300 * time.Millisecond)
	if c.State().Status == Online {
		t.Fatal("it is off, but the computer gets in")
	}
	if err := g.there.SetOwn(acme, true); err != nil {
		t.Fatal(err)
	}
	c.Retry()
	eventually(t, "online without the relay", func() bool {
		s := c.State()
		if s.Status == Online && !s.Direct { // a busy computer can need longer than directTime, and then it stays on the relay
			t.Log("it is still on the relay, so it tries again")
			own := c.cfg.own
			own.mu.Lock()
			own.noDirect = time.Time{}
			own.mu.Unlock()
			relay.end()
		}
		return s.Status == Online && s.Relayed && s.Direct
	})
	eventually(t, "the host knows only this connection", func() bool {
		list := g.server.State().Connections
		return len(list) == 1 && list[0].Relayed && list[0].Direct
	})
	must(c.CreateProject("work", t.TempDir()))
	// The relay is not needed anymore, and its server does not decide about what does not go through it.
	relay.end()
	p := showScreen(t, c, false)
	eventually(t, "the screen", p.is(ScreenOn))
	if system.Last().Send(screentest.Test(10, true)); c.State().Status != Online {
		t.Error("it depends on the relay")
	}

	if err := g.there.SetOwn(acme, false); err != nil {
		t.Fatal(err)
	}
	eventually(t, "it is off", func() bool { return len(g.server.State().Connections) == 0 && system.Active() == 0 })
}

// A computer that is not in the list cannot get in with only its key, or ask for it. The relay cannot send another computer either.
func TestOnlyApprovedOwnComputers(t *testing.T) {
	g, _ := overInternet(t)
	if err := g.there.SetOwn(acme, true); err != nil {
		t.Fatal(err)
	}
	stranger := g.away(newKey(t))
	time.Sleep(500 * time.Millisecond)
	if err := g.server.OpenEnrolment(); err != nil { // it could ask for a code only in the same network
		t.Fatal(err)
	}
	stranger.Retry()
	time.Sleep(500 * time.Millisecond)
	if e := g.server.State().Enrolment; e == nil || e.Request != nil {
		t.Errorf("%+v", e)
	}
	g.server.CloseEnrolment()
	if s := stranger.State(); s.Status == Online || len(g.server.State().Connections) != 0 || g.server.State().Enrolment != nil {
		t.Errorf("%+v", s)
	}
	key := g.laptop()
	raw := must(g.open.cfg.OpenRelay(t.Context(), g.desktop()))
	other := newKey(t).Public().(ed25519.PublicKey)
	if _, err := wire.Client(t.Context(), raw, key, wire.Pin(other)); err == nil {
		t.Error("another computer passes for the right one")
	}
	c := g.away(key)
	eventually(t, "online", isOnline(c))
	if err := g.access.Remove(access.DeviceID(key.Public().(ed25519.PublicKey))); err != nil {
		t.Fatal(err)
	}
	eventually(t, "it is removed", func() bool { return len(g.server.State().Connections) == 0 })
}

// Which of the user's computers is the right one only shows once it answers, and is remembered.
func TestFindsTheRightOwnComputer(t *testing.T) {
	g, relay := overInternet(t)
	if err := g.there.SetOwn(acme, true); err != nil {
		t.Fatal(err)
	}
	var wrong atomic.Int32
	open := g.open.cfg.OpenRelay
	g.open.cfg.OpenRelay = func(ctx context.Context, h OrgHost) (net.Conn, error) {
		if h.Device == "another" {
			wrong.Add(1)
			return nil, ErrNoAnswer
		}
		return open(ctx, h)
	}
	c := g.away(g.laptop(), OrgHost{Account: "near", Org: "acme", Device: "another"})
	eventually(t, "online", isOnline(c))
	before := wrong.Load()
	relay.end()
	eventually(t, "it notices", func() bool { return c.State().Status != Online })
	eventually(t, "online again", isOnline(c))
	if before != 1 || wrong.Load() != 1 {
		t.Error(before, wrong.Load())
	}
}

// Computers that a server only claims to know do not keep this one from the address in the same network for long.
func TestServerCannotDelayOwnComputers(t *testing.T) {
	w := &ownWay{internet: &Internet{Open: func(ctx context.Context, _ OrgHost) (net.Conn, error) { <-ctx.Done(); return nil, ctx.Err() }}}
	start := time.Now()
	if r := w.byRelay(t.Context(), Config{Key: newKey(t)}, make([]OrgHost, maxOwnTried)); r.err == nil || time.Since(start) > ownTimeAll+time.Second {
		t.Error(r.err, time.Since(start))
	}
}
