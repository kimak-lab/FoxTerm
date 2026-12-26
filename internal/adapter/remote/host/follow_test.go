package host

import (
	"crypto/ed25519"
	"strings"
	"testing"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/session"
)

// Who is followed is told who follows, only who follows is told how far the terminal is scrolled up, and
// following changes nothing about the terminal.
func TestFollow(t *testing.T) {
	a := newApp(t)
	a.useFakeShell()
	p := a.project()
	shell := a.terminal(p, session.Shell)
	one, rani := a.approved("Rani")
	two, me := a.approved("Me")
	three, _ := a.approved("Third")
	for _, d := range []*device{one, two, three} {
		d.at(api.PresenceArgs{Project: p.ID, Terminal: shell.ID})
	}
	within(t, time.Second, "all", func() bool { return len(two.people()) == 3 && len(three.people()) == 3 })
	if got := two.people()["Rani"]; !got.CanFollow || got.Follows {
		t.Fatalf("%+v", got)
	}
	if got := two.people()["Me"]; got.CanFollow || got.Follows {
		t.Fatalf("the receiver itself: %+v", got)
	}

	two.at(api.PresenceArgs{Project: p.ID, Terminal: shell.ID, Follow: rani.ID})
	within(t, time.Second, "Rani is told", func() bool { return one.people()["Me"].Follows })
	if one.people()["Third"].Follows || one.people()["Me"].CanFollow {
		t.Errorf("%+v", one.people())
	}

	others := len(three.lists())
	one.at(api.PresenceArgs{Project: p.ID, Terminal: shell.ID, Scroll: 42})
	within(t, time.Second, "the position", func() bool { return two.people()["Rani"].Scroll == 42 })
	time.Sleep(3 * presenceEvery)
	if got := three.lists(); len(got) != others {
		t.Error("someone who does not follow was told:", got[others:])
	}
	for _, d := range []*device{one, three} {
		if all := strings.Join(d.lists(), "\n"); strings.Contains(all, `"scroll"`) {
			t.Error("a position for someone who does not follow:", all)
		}
	}
	// No terminal, no position, and nothing while the followed one hides.
	one.at(api.PresenceArgs{Project: p.ID, Scroll: 42})
	within(t, time.Second, "no terminal", func() bool { return two.people()["Rani"].Scroll == 0 })
	one.at(api.PresenceArgs{Project: p.ID, Terminal: shell.ID, Scroll: 42, Hide: true})
	within(t, time.Second, "hidden", func() bool { return two.people()["Rani"].Project == "" })
	if got := two.people()["Rani"]; got.Scroll != 0 || got.Terminal != "" || !got.CanFollow {
		t.Errorf("%+v", got)
	}
	// A position that cannot be is not passed on.
	one.at(api.PresenceArgs{Project: p.ID, Terminal: shell.ID, Scroll: -5})
	within(t, time.Second, "back", func() bool { return two.people()["Rani"].Terminal == shell.ID })
	if got := two.people()["Rani"].Scroll; got != 0 {
		t.Error(got)
	}

	// Following typed nothing and took nothing.
	if got := a.server.Controls(); len(got) != 0 {
		t.Errorf("%+v", got)
	}
	for _, info := range a.manager.List() {
		if info.Controller != "" {
			t.Errorf("%+v", info)
		}
	}

	two.at(api.PresenceArgs{Project: p.ID, Terminal: shell.ID})
	within(t, time.Second, "stopped", func() bool { return !one.people()["Me"].Follows })
	if !one.people()["Me"].CanFollow {
		t.Error("cannot follow back after it ended")
	}

	// A device that is gone does not follow anymore.
	two.at(api.PresenceArgs{Follow: rani.ID})
	within(t, time.Second, "again", func() bool { return one.people()["Me"].Follows })
	if err := a.server.Remove(me.ID); err != nil {
		t.Fatal(err)
	}
	within(t, time.Second, "gone", func() bool { return len(one.people()) == 2 })
	within(t, time.Second, "forgotten", func() bool {
		a.server.mu.Lock()
		defer a.server.mu.Unlock()
		return len(a.server.follows) == 0
	})
}

// Whoever follows cannot be followed back, also through others: the first one goes on.
func TestFollowInCircles(t *testing.T) {
	a := newApp(t)
	p := a.project()
	one, first := a.approved("One")
	two, second := a.approved("Two")
	three, third := a.approved("Three")
	one.at(api.PresenceArgs{Project: p.ID})
	two.at(api.PresenceArgs{Project: p.ID})
	three.at(api.PresenceArgs{Project: p.ID})
	a.server.SetWindow(Window{Project: p.ID, Open: true})
	within(t, time.Second, "all", func() bool { return len(one.people()) == 4 })

	one.at(api.PresenceArgs{Follow: second.ID})
	within(t, time.Second, "one follows two", func() bool { return two.people()["One"].Follows })
	two.at(api.PresenceArgs{Follow: first.ID})
	within(t, time.Second, "two cannot", func() bool { return !two.people()["One"].CanFollow })
	time.Sleep(3 * presenceEvery)
	if one.people()["Two"].Follows || !one.people()["Two"].CanFollow {
		t.Errorf("two follows one back: %+v", one.people()["Two"])
	}

	// Three in a circle: two follows three, so three cannot follow one, who follows two.
	two.at(api.PresenceArgs{Follow: third.ID})
	within(t, time.Second, "two follows three", func() bool { return three.people()["Two"].Follows })
	within(t, time.Second, "three cannot follow them", func() bool {
		return !three.people()["One"].CanFollow && !three.people()["Two"].CanFollow
	})
	three.at(api.PresenceArgs{Follow: first.ID})
	time.Sleep(3 * presenceEvery)
	if one.people()["Three"].Follows {
		t.Error("the circle was closed")
	}
	// Nobody follows themselves.
	three.at(api.PresenceArgs{Follow: third.ID})
	// The app window here takes part in the same way.
	a.server.SetWindow(Window{Project: p.ID, Open: true, Follow: first.ID, Scroll: 7})
	within(t, time.Second, "the window follows one", func() bool { return one.people()["This computer"].Follows })
	if one.people()["This computer"].CanFollow {
		t.Error("the window can be followed back")
	}
	three.at(api.PresenceArgs{Follow: api.HostWindow})
	time.Sleep(3 * presenceEvery)
	// Three cannot: two follows three, one follows two, and the window follows one.
	for _, someone := range a.server.People() {
		if someone.ID == third.ID && someone.Follows {
			t.Error("the circle was closed over the window")
		}
	}
	a.server.SetWindow(Window{Project: p.ID, Open: true, Scroll: 7})
	three.at(api.PresenceArgs{})
	three.at(api.PresenceArgs{Follow: api.HostWindow})
	within(t, time.Second, "the window is followed", func() bool {
		for _, someone := range a.server.People() {
			if someone.ID == third.ID {
				return someone.Follows
			}
		}
		return false
	})
	a.server.SetWindow(Window{Project: p.ID, Open: true, Scroll: 9})
	within(t, time.Second, "no terminal", func() bool { return three.people()["This computer"].Scroll == 0 })
}

// A device with a version without following is listed, but cannot be followed: it could not tell its user.
func TestFollowOldClient(t *testing.T) {
	a := newApp(t)
	p := a.project()
	key := newKey(t)
	d, err := a.access.Add(key.Public().(ed25519.PublicKey), "Old")
	if err != nil {
		t.Fatal(err)
	}
	hello := api.Hello("client-0")
	hello.Features = []string{api.FeaturePresence}
	old := a.connectAs(key, hello)
	one, me := a.approved("Laptop")
	old.at(api.PresenceArgs{Project: p.ID, Follow: me.ID})
	one.at(api.PresenceArgs{Project: p.ID})
	within(t, time.Second, "both", func() bool { return len(one.people()) == 2 })
	if got := one.people()["Old"]; got.CanFollow || got.Follows {
		t.Errorf("%+v %s", got, d.ID)
	}
}

// Following shows nothing that the follower may not see: where the followed one is in a project that is not
// shared with them looks the same as being nowhere.
func TestFollowOfProjectsThatMayNotBeSeen(t *testing.T) {
	a := newApp(t)
	a.useFakeShell()
	open := a.project()
	closed, err := a.manager.CreateProject("salaries", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	shown, secret := a.terminal(open, session.Shell), a.terminal(closed, session.Shell)
	limits := map[string]string{}
	a.server.sight = func(device, project string) bool { return limits[device] == "" || limits[device] == project }
	owner, boss := a.approved("Owner")
	key := newKey(t)
	d, err := a.access.Add(key.Public().(ed25519.PublicKey), "Guest")
	if err != nil {
		t.Fatal(err)
	}
	limits[d.ID] = open.ID
	guest := a.connect(key)
	owner.at(api.PresenceArgs{})
	guest.at(api.PresenceArgs{Project: open.ID, Follow: boss.ID})
	within(t, time.Second, "followed", func() bool { return owner.people()["Guest"].Follows })
	owner.at(api.PresenceArgs{Project: open.ID, Terminal: shown.ID, Scroll: 3})
	within(t, time.Second, "seen", func() bool { return guest.people()["Owner"].Scroll == 3 })
	owner.at(api.PresenceArgs{})
	within(t, time.Second, "nowhere", func() bool { return guest.people()["Owner"].Project == "" })
	lists := len(guest.lists())
	owner.at(api.PresenceArgs{Project: closed.ID, Terminal: secret.ID, Scroll: 11})
	time.Sleep(5 * presenceEvery)
	if got := guest.lists(); len(got) != lists {
		t.Error("the guest was told about what it may not see:", got[lists:])
	}
}

// Following is part of presence: without the right to that, nothing is recorded, and agents have no
// operation for it.
func TestFollowRefused(t *testing.T) {
	a := newApp(t)
	p := a.project()
	one, d := a.approved("Laptop")
	one.at(api.PresenceArgs{Project: p.ID})
	within(t, time.Second, "listed", func() bool { return len(one.people()) == 1 })
	if err := a.server.SetAgents(d.ID, access.Agents{Mode: access.AgentsAll}, false); err != nil {
		t.Fatal(err)
	}
	stranger := a.connect(newKey(t))
	if err := stranger.call(api.Presence, api.PresenceArgs{Follow: d.ID}, nil); err == nil || err.Code != api.UnknownDevice {
		t.Error(err)
	}
	for _, op := range []string{"follow", "agent-follow"} {
		if err := one.call(op, struct{}{}, nil); err == nil || err.Code != api.NoRight {
			t.Error(op, err)
		}
	}
	ports := a.connectAs(newKey(t), api.PortsHello("client-1"))
	if err := ports.call(api.Presence, api.PresenceArgs{Follow: d.ID}, nil); err == nil || err.Code != api.NoRight {
		t.Error(err)
	}
	time.Sleep(3 * presenceEvery)
	a.server.mu.Lock()
	defer a.server.mu.Unlock()
	if len(a.server.follows) != 0 {
		t.Error(a.server.follows)
	}
}
