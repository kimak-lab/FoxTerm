package client

import (
	"context"
	"net"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/host"
	"foxterm/internal/domain/access"
	shared "foxterm/internal/domain/screen"
	"foxterm/internal/infra/screen/screentest"
	"foxterm/internal/usecase/guests"
)

// withScreen has the next team share a screen. told gets the guests that the owner is told about.
func withScreen(t *testing.T, refused bool) (system *screentest.System, told chan host.GuestConnection) {
	system, told = screentest.New(), make(chan host.GuestConnection, 9)
	screens, noScreens, onScreen = system, func(guests.Place) bool { return refused }, func(g host.GuestConnection) { told <- g }
	t.Cleanup(func() { screens, noScreens, onScreen = nil, nil, nil })
	return system, told
}

func (g *team) giveScreen(control bool, left time.Duration) {
	g.t.Helper()
	typed := ""
	if control {
		typed = "budi"
	}
	err := g.there.GiveScreen(access.ScreenGrant{Guest: access.Guest{Account: "far", Org: "acme", Member: "budi"}, Name: "Budi", Control: control, Expires: time.Now().Add(left)}, typed)
	if err != nil {
		g.t.Fatal(err)
	}
}

func (g *team) mayWatch() bool { s := g.state(); return s.Status == Online && s.Screen.Watch }

func (g *team) window() *page {
	g.t.Helper()
	c, err := g.open.Screen(g.state().ID)
	if err != nil {
		g.t.Fatal(err)
	}
	return showScreen(g.t, c, false)
}

func (g *team) logged(event string) (n int) {
	for _, e := range must(g.access.Log.Recent(1000)) {
		if e.Event == event {
			n++
		}
	}
	return n
}

// Somebody with only a grant for the screen sees it over the internet, and nothing else, until the owner takes it back.
func TestScreenOfSomebodyElse(t *testing.T) {
	system, told := withScreen(t, false)
	g, _, _ := withHoles(t)
	g.project("secret")
	g.giveScreen(true, time.Hour)
	g.connect()
	r := g.request()
	if !r.Screen || !r.Control || r.Full {
		t.Errorf("%+v", r)
	}
	if err := g.server.ApproveGuest(r.ID); err != nil {
		t.Fatal(err)
	}
	g.open.SameCode(g.state().ID, r.Code)
	eventually(t, "the offer", g.mayWatch)
	if s := g.state(); len(s.Projects) != 0 || !s.Screen.Control {
		t.Errorf("%+v", s)
	}
	p := g.window()
	eventually(t, "the screen", p.is(ScreenOn))
	system.Last().Send(screentest.Test(100_000, true))
	eventually(t, "a picture", func() bool { return p.count() == 1 })
	if s := p.state().Screen; !s.CanControl || s.Clipboard != "" || len(s.Viewers) != 1 || !s.Viewers[0].You {
		t.Errorf("%+v", s)
	}
	if n := system.Awake(); n != 0 {
		t.Error("a guest keeps the computer from locking itself")
	}
	if w := g.server.State().Screen; w == nil || len(w.Viewers) != 1 || w.Viewers[0].Name != "Budi" || !w.Viewers[0].Guest {
		t.Errorf("%+v", w)
	}
	if c := <-told; !strings.HasPrefix(c.Name, "Budi") {
		t.Errorf("%+v", c)
	}
	if n := len(g.server.State().Guests); n != 1 {
		t.Error(n, "guests, but the one for the screen is not another one")
	}
	p.send(`{"type":"input","inputs":[{"kind":"key","key":"KeyA","down":true}]}`) // without having taken control

	start := time.Now()
	if err := g.there.TakeScreen(func(access.ScreenGrant) bool { return true }); err != nil {
		t.Fatal(err)
	}
	eventually(t, "nothing is captured", func() bool { return system.Active() == 0 })
	if d := time.Since(start); d > time.Second {
		t.Error("after", d)
	}
	eventually(t, "the window knows", func() bool { return p.state().Status != ScreenOn })
	eventually(t, "it is not offered", func() bool { return !g.state().Screen.Watch })
	if _, err := g.open.Screen(g.state().ID); err == nil {
		t.Error("the window opens again")
	}
	if got := system.Last().Inputs(); slices.ContainsFunc(got, func(s string) bool { return s != "release" }) {
		t.Errorf("it has typed: %q", got)
	}
	if g.logged("screen-watch") != 1 {
		t.Error("not in the log")
	}
}

// The owner can always take control back, and a guest never from somebody else, nor on a locked screen.
func TestScreenControlOfGuest(t *testing.T) {
	system, _ := withScreen(t, false)
	g := newTeam(t)
	g.giveScreen(true, time.Hour)
	g.open.Set([]OrgHost{g.desktop()})
	// Also in the same network, the owner compares the code first.
	r := g.request()
	if !r.Control || !r.Screen {
		t.Errorf("%+v", r)
	}
	if err := g.server.ApproveGuest(r.ID); err != nil {
		t.Fatal(err)
	}
	g.open.SameCode(g.state().ID, r.Code)
	eventually(t, "the offer", func() bool { return g.mayWatch() && g.state().Screen.Control })
	budi := g.window()
	eventually(t, "the screen", budi.is(ScreenOn))
	at := filepath.Join(filepath.Dir(g.socket), "o")
	l := must(listenAt(at))
	t.Cleanup(func() { l.Close() })
	go g.server.Serve(l)
	own, _ := g.client(func(context.Context, string) (net.Conn, error) { return dialAt(at) })
	laptop := showScreen(t, own, false)
	eventually(t, "both watch", func() bool { s := budi.state().Screen; return laptop.is(ScreenOn)() && s != nil && len(s.Viewers) == 2 })
	for _, v := range budi.state().Screen.Viewers {
		if !v.You && (v.Device != "" || !strings.HasPrefix(v.ID, "owner-") || v.Person.Name != "Rani") {
			t.Errorf("a guest learns about the devices of the owner: %+v", v)
		}
	}
	holds := func(p *page) bool {
		s := p.state().Screen
		for _, v := range s.Viewers {
			if v.You {
				return s.Holder == v.ID
			}
		}
		return false
	}
	budi.send(`{"type":"control","take":true}`)
	eventually(t, "budi has control", func() bool { return holds(budi) })
	budi.send(`{"type":"input","inputs":[{"kind":"key","key":"KeyA","down":true}]}`)
	eventually(t, "the key", func() bool { return system.Last().Down() == 1 })
	laptop.send(`{"type":"control","take":true}`)
	eventually(t, "the owner has control", func() bool { return holds(laptop) && system.Last().Down() == 0 })
	budi.send(`{"type":"control","take":true}`)
	eventually(t, "the reason", func() bool { budi.mu.Lock(); defer budi.mu.Unlock(); return len(budi.notices) == 1 })
	if !holds(laptop) {
		t.Error("a guest has taken control from the owner")
	}
	laptop.send(`{"type":"control"}`)
	eventually(t, "nobody has control", func() bool { return budi.state().Screen.Holder == "" })

	budi.send(`{"type":"control","take":true}`)
	eventually(t, "budi has control again", func() bool { return holds(budi) })
	system.Set(func(s *shared.Status) { s.Extension = shared.ExtensionOn })
	system.SetLocked(true)
	eventually(t, "not on a locked screen", func() bool { return budi.state().Screen.Holder == "" })
	budi.send(`{"type":"control","take":true}`)
	eventually(t, "the reason", func() bool { budi.mu.Lock(); defer budi.mu.Unlock(); return len(budi.notices) == 2 })
	budi.Close()
	<-budi.served
	again := g.window()
	eventually(t, "it does not open", func() bool { return again.state().Code == api.ScreenLocked })
}

// A grant ends by itself, also while somebody watches.
func TestScreenGrantEnds(t *testing.T) {
	system, _ := withScreen(t, false)
	g := newTeam(t)
	g.approveBudi()
	g.giveScreen(true, 3*time.Second)
	g.open.Set([]OrgHost{g.desktop()})
	eventually(t, "the offer", g.mayWatch)
	p := g.window()
	eventually(t, "the screen", p.is(ScreenOn))
	eventually(t, "the end", func() bool { system.Last().Send(screentest.Test(10, true)); return system.Active() == 0 })
}

// The server can say that its relay does not carry screens.
func TestScreenNotOverRelay(t *testing.T) {
	withScreen(t, true)
	g, _ := overInternet(t)
	g.giveScreen(true, time.Hour)
	g.approveBudi()
	h := g.desktop()
	h.Relay = true
	if err := g.open.keepPin(compared(h.pin())); err != nil {
		t.Fatal(err)
	}
	g.connect()
	eventually(t, "the offer", g.mayWatch)
	p := g.window()
	eventually(t, "the reason", func() bool { return p.state().Code == api.ScreenNoRelay })
}
