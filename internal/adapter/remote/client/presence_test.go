package client

import (
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/host"
	"foxterm/internal/domain/session"
)

// within waits for something that has to happen in a given time.
func within(t *testing.T, limit time.Duration, what string, ok func() bool) {
	t.Helper()
	for start := time.Now(); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Since(start) > limit {
			t.Fatalf("not within %v: %s", limit, what)
		}
	}
}

// you returns the entry of the client itself, and other returns the one of another device.
func you(c *Client) (out api.Someone) {
	for _, p := range c.People() {
		if p.You {
			return p
		}
	}
	return out
}

func other(c *Client) (out api.Someone) {
	for _, p := range c.People() {
		if !p.You && p.ID != api.HostWindow {
			return p
		}
	}
	return out
}

// Two computers see each other and the window of the host, with the IDs that they use themselves.
func TestPeople(t *testing.T) {
	a := newApp(t)
	a.useFakeShell()
	p, err := a.manager.CreateProject("work", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	shell, err := a.manager.Start(session.StartOptions{ProjectID: p.ID, Kind: session.Shell})
	if err != nil {
		t.Fatal(err)
	}
	one, s := a.client(a.open)
	// Set before the connection is there, and told once it is.
	one.SetPresence(api.PresenceArgs{Project: p.ID, Terminal: shell.ID})
	two, _ := a.client(a.open)
	within(t, 5*time.Second, "both", func() bool { return len(one.People()) == 2 && len(two.People()) == 2 })
	want := func(got api.Someone, project, terminal string) bool {
		return got.Project == project && got.Terminal == terminal
	}
	within(t, time.Second, "where the first is", func() bool { return want(other(two), "h1:"+p.ID, "h1:"+shell.ID) })

	a.server.SetWindow(host.Window{Project: p.ID, Open: true})
	within(t, time.Second, "the window of the host", func() bool { return len(one.People()) == 3 })
	if list := one.People(); list[0].ID != api.HostWindow || list[0].Device != "Desktop" || list[0].Project != "h1:"+p.ID {
		t.Errorf("%+v", list)
	}

	two.SetPresence(api.PresenceArgs{Project: p.ID})
	within(t, time.Second, "where the second is", func() bool { return want(other(one), "h1:"+p.ID, "") })

	shown, err := one.Attach("h1:" + shell.ID)
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "the prompt", func() bool { return len(s.text(shown.Viewer)) > 0 })
	if err := one.Input("h1:"+shell.ID, shown.Viewer, "x", ""); err != nil {
		t.Fatal(err)
	}
	within(t, time.Second, "typing", func() bool { return other(two).Typing == "h1:"+shell.ID })
	within(t, 3*time.Second, "typing has ended", func() bool { return other(two).Typing == "" })

	two.SetPresence(api.PresenceArgs{Hide: true})
	within(t, time.Second, "hidden", func() bool { return want(other(one), "", "") })

	two.Close()
	within(t, time.Second, "closed", func() bool { return len(one.People()) == 2 })
	if got := two.People(); len(got) != 0 {
		t.Error("a closed client still has a list", got)
	}
}

// A follower is told how far the followed one has scrolled, and the followed one who follows. A host without
// following gets neither, because it would refuse the whole report.
func TestPeopleFollow(t *testing.T) {
	a := newApp(t)
	a.useFakeShell()
	p, err := a.manager.CreateProject("work", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	shell, err := a.manager.Start(session.StartOptions{ProjectID: p.ID, Kind: session.Shell})
	if err != nil {
		t.Fatal(err)
	}
	one, _ := a.client(a.open)
	two, _ := a.client(a.open)
	one.SetPresence(api.PresenceArgs{Project: p.ID, Terminal: shell.ID})
	two.SetPresence(api.PresenceArgs{})
	within(t, 5*time.Second, "both", func() bool { return other(two).CanFollow })
	two.SetPresence(api.PresenceArgs{Follow: other(two).ID})
	within(t, time.Second, "told", func() bool { return other(one).Follows })
	start := time.Now()
	one.SetPresence(api.PresenceArgs{Project: p.ID, Terminal: shell.ID, Scroll: 12})
	within(t, time.Second, "the position", func() bool {
		got := other(two)
		return got.Terminal == "h1:"+shell.ID && got.Scroll == 12
	})
	t.Log("the position arrived after", time.Since(start))

	a.server.SetWindow(host.Window{Project: p.ID, Terminal: shell.ID, Scroll: 5, Open: true, Follow: you(one).ID})
	within(t, time.Second, "the window follows", func() bool { return len(one.People()) == 3 && one.People()[0].Follows })
}

// A computer whose network is gone without a word is not shown anymore within 5 seconds, although its
// connection stays. It is back with the network. A client without a connection has no list.
func TestPeopleWhenTheNetworkIsGone(t *testing.T) {
	a := newApp(t)
	p, err := a.manager.CreateProject("work", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	n := newNetwork(a.open)
	one, _ := a.client(a.open)
	two, _ := a.client(n.Open)
	one.SetPresence(api.PresenceArgs{Project: p.ID})
	two.SetPresence(api.PresenceArgs{Project: p.ID})
	within(t, 5*time.Second, "both", func() bool { return other(one).Project != "" && other(two).Project != "" })

	start := time.Now()
	n.set(true, false)
	within(t, 5*time.Second, "gone", func() bool { return len(one.People()) == 1 })
	t.Log("gone after", time.Since(start))
	if two.State().Status != Online {
		t.Fatal("the connection has ended")
	}
	n.set(false, false)
	within(t, 2*time.Second, "back", func() bool { return other(one).Project == "h1:"+p.ID })

	// The connection is closed: the client forgets its list.
	n.set(false, true)
	within(t, 5*time.Second, "no list", func() bool { return len(two.People()) == 0 })
	within(t, time.Second, "gone", func() bool { return len(one.People()) == 1 })
}

// On a slow network whose packets are late now and then, nobody disappears.
func TestPeopleOnASlowNetwork(t *testing.T) {
	a := newApp(t)
	n := newNetwork(a.open)
	n.delay = func() time.Duration {
		if rand.IntN(100) < 2 {
			return 700 * time.Millisecond
		}
		return time.Duration(300+rand.IntN(200)) * time.Millisecond
	}
	if _, err := a.manager.CreateProject("work", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	one, _ := a.client(a.open)
	two, _ := a.client(n.Open)
	one.SetPresence(api.PresenceArgs{})
	eventually(t, "both", func() bool { return len(one.People()) == 2 && len(two.People()) == 2 })
	for end := time.Now().Add(12 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if len(one.People()) != 2 {
			t.Fatal("the slow one disappeared")
		}
	}
}

// A host without presence is told nothing, and gets no sign of life. A host with it is told where the
// user is at most 10 times a second, and the last place counts.
func TestPeopleReports(t *testing.T) {
	for _, features := range [][]string{{api.FeatureAgents}, {api.FeaturePresence}, {api.FeaturePresence, api.FeatureFollow}} {
		knows := slices.Contains(features, api.FeaturePresence)
		s := newStranger(t, features...)
		s.set("projects", struct{}{})
		c := Start(Config{Host: s.host("Desktop"), Key: newKey(t), App: "client", Open: s.open, OnOutput: func(session.Output) {}, OnChange: func() {}})
		t.Cleanup(c.Close)
		eventually(t, "online", isOnline(c))
		count := func(op string) (n int) {
			s.mu.Lock()
			defer s.mu.Unlock()
			for _, asked := range s.asked {
				if asked == op {
					n++
				}
			}
			return n
		}
		before := count(api.Ping)
		for i := range 100 {
			c.SetPresence(api.PresenceArgs{Project: "p", Terminal: string(rune('a' + i%26)), Scroll: i, Follow: "x"})
			time.Sleep(10 * time.Millisecond)
		}
		time.Sleep(2500 * time.Millisecond)
		reports, pings := count(api.Presence), count(api.Ping)-before
		switch {
		case !knows && (reports != 0 || pings != 0):
			t.Errorf("an earlier version got %d reports and %d pings", reports, pings)
		case knows && (reports < 2 || reports > 14):
			t.Errorf("%d reports in a second of changes", reports)
		case knows && pings < 2:
			t.Errorf("%d signs of life", pings)
		}
		// What only following needs is not sent to a host that does not know it: it would refuse all of it.
		c.SetPresence(api.PresenceArgs{Project: "p", Terminal: "t"})
		time.Sleep(3 * reportEvery)
		before = count(api.Presence)
		c.SetPresence(api.PresenceArgs{Project: "p", Terminal: "t", Scroll: 3, Follow: "x"})
		time.Sleep(3 * reportEvery)
		want := 0
		if slices.Contains(features, api.FeatureFollow) {
			want = 1
		}
		if got := count(api.Presence) - before; got != want {
			t.Errorf("%v: %d reports for a change of what only following needs", features, got)
		}
	}
}

func TestPeopleFromElsewhereAreCleaned(t *testing.T) {
	long := strings.Repeat("é", 500)
	got := cleanPeople([]api.Someone{
		{ID: "a", Device: "My\x1b[31m\nlaptop\u202e", Person: api.Person{ID: "owner", Name: long}, Project: "p\x00", Terminal: long, Typing: "\n"},
		{ID: "a", Device: "twice"},
		{ID: "", Device: "nobody"},
		{ID: "b"},
	})
	if len(got) != 2 || got[0].Device != "My[31mlaptop" || len([]rune(got[0].Person.Name)) != 64 || got[0].Project != "p" ||
		len([]rune(got[0].Terminal)) != 64 || got[0].Typing != "" || got[1].Device != "Unnamed" {
		t.Errorf("%+v", got)
	}
	many := make([]api.Someone, 10_000)
	for i := range many {
		many[i].ID = time.Duration(i).String()
	}
	if got := len(cleanPeople(many)); got != maxPeople {
		t.Error(got)
	}
}

// Each computer only learns about a place on it.
func TestPlaceOfEachComputer(t *testing.T) {
	for _, c := range []struct {
		place place
		want  api.PresenceArgs
	}{
		{place{project: "h1:p", terminal: "h1:t", scroll: 3}, api.PresenceArgs{Project: "p", Terminal: "t", Scroll: 3}},
		{place{project: "h1:p", scroll: 3}, api.PresenceArgs{Project: "p"}},
		{place{project: "h1:p", terminal: "t", scroll: 3}, api.PresenceArgs{Project: "p"}},
		{place{project: "h2:p", terminal: "h2:t", scroll: 3}, api.PresenceArgs{}},
		{place{project: "p", terminal: "t"}, api.PresenceArgs{}}, // on this computer
		{place{project: "h1:p", terminal: "h1:t", scroll: 3, hide: true}, api.PresenceArgs{Hide: true}},
		// Only the computer of who is followed is told, also while the user hides where they are.
		{place{followOn: "h1", follow: "a"}, api.PresenceArgs{Follow: "a"}},
		{place{followOn: "h2", follow: "a"}, api.PresenceArgs{}},
		{place{followOn: "", follow: "a"}, api.PresenceArgs{}}, // on this computer
		{place{hide: true, followOn: "h1", follow: "a"}, api.PresenceArgs{Hide: true, Follow: "a"}},
	} {
		if got := c.place.on("h1"); got != c.want {
			t.Errorf("%+v: %+v", c.place, got)
		}
	}
}

// Five computers that move about all the time do not slow down what one of them types. The goal is at
// most 30 ms more for 95 of 100 keys. The test allows as much as TestTypingIsFast, because other tests
// can run at the same time.
func TestTypingIsFastWithPeople(t *testing.T) {
	a := newApp(t)
	p, err := a.manager.CreateProject("work", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	info, err := a.manager.Start(session.StartOptions{ProjectID: p.ID, Kind: session.Shell})
	if err != nil {
		t.Fatal(err)
	}
	id := "h1:" + info.ID
	var clients []*Client
	var typist *screen
	var viewer string
	for i := range 5 {
		c, s := a.client(a.open)
		eventually(t, "online", isOnline(c))
		shown, err := c.Attach(id)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			typist, viewer = s, shown.Viewer
		}
		clients = append(clients, c)
	}
	eventually(t, "the prompt", func() bool { return len(typist.text(viewer)) > 0 })
	time.Sleep(300 * time.Millisecond)
	// keys returns how long 95 of 100 keys take at most.
	keys := func() time.Duration {
		var took []time.Duration
		for range 200 {
			before := len(typist.text(viewer))
			start := time.Now()
			if err := clients[0].Input(id, viewer, "x", ""); err != nil {
				t.Fatal(err)
			}
			for len(typist.text(viewer)) == before {
				if time.Since(start) > 5*time.Second {
					t.Fatal("a key was not shown")
				}
				time.Sleep(100 * time.Microsecond)
			}
			took = append(took, time.Since(start))
			time.Sleep(10 * time.Millisecond)
		}
		slices.Sort(took)
		return took[190]
	}
	alone := keys()
	for _, c := range clients {
		c.SetPresence(api.PresenceArgs{Project: p.ID})
	}
	within(t, 5*time.Second, "all five", func() bool { return len(clients[4].People()) == 5 })
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			case <-time.After(10 * time.Millisecond):
			}
			place := api.PresenceArgs{Project: p.ID}
			if i%2 == 0 {
				place.Terminal = info.ID
			}
			clients[i/2%len(clients)].SetPresence(place)
		}
	}()
	together := keys()
	close(stop)
	<-stopped
	t.Logf("95%% of the keys: %v alone, %v with five computers that move about", alone, together)
	if together > 200*time.Millisecond {
		t.Error("typing is slow")
	}
}
