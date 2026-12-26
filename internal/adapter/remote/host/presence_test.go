package host

import (
	"crypto/ed25519"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/session"
)

// at reports where the user of a device is.
func (d *device) at(place api.PresenceArgs) {
	d.t.Helper()
	if err := d.w.JSON(api.Request{Op: api.Presence, At: time.Now().UnixMilli(), Args: marshal(place)}); err != nil {
		d.t.Fatal(err)
	}
}

// lists returns every list of people that the device got, as it was sent.
func (d *device) lists() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := []string{}
	for _, m := range d.events {
		if m.Event == api.PeopleChanged {
			out = append(out, string(m.Data))
		}
	}
	return out
}

// people returns the newest list, by the name of the device.
func (d *device) people() map[string]api.Someone {
	d.t.Helper()
	lists := d.lists()
	out := map[string]api.Someone{}
	if len(lists) == 0 {
		return out
	}
	var p api.People
	if err := json.Unmarshal([]byte(lists[len(lists)-1]), &p); err != nil {
		d.t.Fatal(err)
	}
	for _, one := range p.People {
		out[one.Device] = one
	}
	return out
}

// within waits for something that has to happen in a given time.
func within(t *testing.T, limit time.Duration, what string, ok func() bool) time.Duration {
	t.Helper()
	start := time.Now()
	for !ok() {
		if time.Since(start) > limit {
			t.Fatalf("not within %v: %s", limit, what)
		}
		time.Sleep(5 * time.Millisecond)
	}
	return time.Since(start)
}

func TestPresence(t *testing.T) {
	a := newApp(t)
	a.useFakeShell()
	p := a.project()
	first, second := a.terminal(p, session.Shell), a.terminal(p, session.Shell)
	one, _ := a.approved("Laptop")
	two, _ := a.approved("Tablet")

	// Nothing is sent to a device that has not asked.
	one.must("projects", struct{}{}, nil)
	one.at(api.PresenceArgs{Project: p.ID, Terminal: first.ID})
	within(t, time.Second, "the first list", func() bool { return len(one.people()) == 2 })
	if got := len(two.lists()); got != 0 {
		t.Fatal("a device got a list without asking", two.lists())
	}
	if me := one.people()["Laptop"]; !me.You || me.Project != p.ID || me.Terminal != first.ID || me.Person.ID != api.OwnerID {
		t.Fatalf("%+v", me)
	}
	two.at(api.PresenceArgs{Project: p.ID, Terminal: second.ID})
	within(t, time.Second, "where the other one is", func() bool { return one.people()["Tablet"].Terminal == second.ID })
	if one.people()["Tablet"].You {
		t.Fatal("another device is the receiver")
	}
	within(t, time.Second, "the list of the second", func() bool { return two.people()["Laptop"].Terminal == first.ID })

	// Another terminal.
	two.at(api.PresenceArgs{Project: p.ID, Terminal: first.ID})
	within(t, time.Second, "the move", func() bool { return one.people()["Tablet"].Terminal == first.ID })

	// The app window here.
	a.server.SetWindow(Window{Project: p.ID, Terminal: second.ID, Open: true})
	within(t, time.Second, "the window of the host", func() bool { return len(one.people()) == 3 })
	var window api.Someone
	for _, someone := range one.people() {
		if someone.ID == api.HostWindow {
			window = someone
		}
	}
	if window.Terminal != second.ID || window.You {
		t.Fatalf("%+v", window)
	}
	if here := a.server.People(); len(here) != 3 || here[0].ID != api.HostWindow || !here[0].You || here[1].Device != "Laptop" {
		t.Fatalf("%+v", here)
	}
	a.server.SetWindow(Window{})
	within(t, time.Second, "the closed window", func() bool { return len(one.people()) == 2 })

	// Typing is told from what arrives, and not for every key.
	two.must("watch", api.WatchArgs{Watch: 1, Terminal: second.ID}, nil)
	two.must("input", api.InputArgs{Watch: 1, Data: "\x1b[I"}, nil) // the terminal says that it has the focus
	before := len(one.lists())
	for range 20 {
		two.must("input", api.InputArgs{Watch: 1, Data: "x"}, nil)
		time.Sleep(20 * time.Millisecond)
	}
	typed := time.Now()
	within(t, time.Second, "typing", func() bool { return one.people()["Tablet"].Typing == second.ID })
	if got := len(one.lists()) - before; got != 1 {
		t.Error("lists for 20 keys:", got)
	}
	within(t, typingFor+time.Second, "typing has ended", func() bool { return one.people()["Tablet"].Typing == "" })
	if since := time.Since(typed); since < typingFor-200*time.Millisecond {
		t.Error("typing ended after", since)
	}
	// The window here types too.
	a.server.SetWindow(Window{Open: true})
	a.server.Typed(first.ID)
	within(t, time.Second, "typing of the host", func() bool {
		return slices.ContainsFunc(a.server.People(), func(s api.Someone) bool { return s.ID == api.HostWindow && s.Typing == first.ID })
	})
	a.server.SetWindow(Window{})

	// Hidden: still listed, without where they are, also while typing.
	two.at(api.PresenceArgs{Project: p.ID, Terminal: second.ID, Hide: true})
	two.must("input", api.InputArgs{Watch: 1, Data: "y"}, nil)
	within(t, time.Second, "hidden", func() bool { return one.people()["Tablet"].Terminal == "" })
	time.Sleep(3 * presenceEvery)
	if got := one.people()["Tablet"]; got.ID == "" || got.Project != "" || got.Typing != "" {
		t.Fatalf("%+v", got)
	}

	// What does not exist is not passed on.
	two.at(api.PresenceArgs{Project: "<b>secret</b>", Terminal: "other"})
	time.Sleep(3 * presenceEvery)
	if all := strings.Join(one.lists(), "\n"); strings.Contains(all, "secret") || strings.Contains(all, "other") {
		t.Error(all)
	}

	// A connection that ends is gone right away.
	two.raw.Close()
	within(t, time.Second, "gone", func() bool { return len(one.people()) == 1 })
}

// A device with a version without presence uses the terminals as before, and is listed without where it
// is. Nothing is sent to it.
func TestPresenceWithOldClient(t *testing.T) {
	a := newApp(t)
	a.useFakeShell()
	p := a.project()
	shell := a.terminal(p, session.Shell)
	key := newKey(t)
	if _, err := a.access.Add(key.Public().(ed25519.PublicKey), "Old"); err != nil {
		t.Fatal(err)
	}
	hello := api.Hello("client-0")
	hello.Features = []string{api.FeatureAgents, api.FeaturePorts, api.FeatureFiles}
	old := a.connectAs(key, hello)
	one, _ := a.approved("Laptop")

	old.must("projects", struct{}{}, nil)
	old.must("watch", api.WatchArgs{Watch: 1, Terminal: shell.ID}, nil)
	eventually(t, "the terminal is shown", func() bool { return old.received(1) > 0 })
	old.must("input", api.InputArgs{Watch: 1, Data: "old\r"}, nil)
	eventually(t, "what it typed", func() bool { return old.shows(1, "old") })
	old.at(api.PresenceArgs{Project: p.ID, Terminal: shell.ID}) // nothing that it would send

	one.at(api.PresenceArgs{Project: p.ID})
	within(t, time.Second, "both", func() bool { return len(one.people()) == 2 })
	if got := one.people()["Old"]; got.Project != "" || got.Terminal != "" || got.Typing != "" {
		t.Errorf("%+v", got)
	}
	// It sends no sign of life every second, so it is not hidden while it is silent.
	time.Sleep(silentAfter + 500*time.Millisecond)
	if len(one.lists()) == 0 || one.people()["Old"].ID == "" {
		t.Error("an old device was hidden")
	}
	if got := old.lists(); len(got) != 0 {
		t.Error("an old device got", got)
	}
}

// A device from which nothing arrives is hidden without ending its connection, and is back with its next
// message.
func TestPresenceSilent(t *testing.T) {
	a := newApp(t)
	p := a.project()
	one, _ := a.approved("Laptop")
	two, _ := a.approved("Tablet")
	two.at(api.PresenceArgs{Project: p.ID})
	one.at(api.PresenceArgs{Project: p.ID})
	within(t, time.Second, "both", func() bool { return len(one.people()) == 2 })

	// The first one keeps giving a sign of life, without an ID, and the second one stops.
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-stop:
				return
			case <-time.After(time.Second):
				_ = one.w.JSON(api.Request{Op: api.Ping})
			}
		}
	}()
	defer func() { close(stop); <-stopped }()
	took := within(t, 5*time.Second, "the silent one is gone", func() bool { return len(one.people()) == 1 })
	if took < silentAfter-time.Second {
		t.Error("gone after", took)
	}
	if two.hasEnded(0) {
		t.Fatal("the connection has ended")
	}
	if err := two.w.JSON(api.Request{Op: api.Ping}); err != nil {
		t.Fatal(err)
	}
	within(t, time.Second, "it is back", func() bool { return one.people()["Tablet"].Project == p.ID })
}

// A device with two connections, such as an old one that has not ended yet, is listed once. The newer
// one says where its user is, once it has said anything, also that it is nowhere.
func TestPresenceOfTwoConnections(t *testing.T) {
	a := newApp(t)
	p := a.project()
	one, _ := a.approved("Laptop")
	key := newKey(t)
	if _, err := a.access.Add(key.Public().(ed25519.PublicKey), "Tablet"); err != nil {
		t.Fatal(err)
	}
	old := a.connect(key)
	old.at(api.PresenceArgs{Project: p.ID})
	one.at(api.PresenceArgs{})
	within(t, time.Second, "the old one", func() bool { return one.people()["Tablet"].Project == p.ID })
	next := a.connect(key)
	next.must("projects", struct{}{}, nil)
	time.Sleep(3 * presenceEvery)
	if got := one.people(); len(got) != 2 || got["Tablet"].Project != p.ID {
		t.Fatalf("%+v", got)
	}
	next.at(api.PresenceArgs{})
	within(t, time.Second, "nowhere", func() bool { return len(one.people()) == 2 && one.people()["Tablet"].Project == "" })
}

// A device only learns about projects that it may see, and not even that someone is there. Until there
// are guests, every device may see everything, so the limit here is one for tests.
func TestPresenceOfProjectsThatMayNotBeSeen(t *testing.T) {
	a := newApp(t)
	a.useFakeShell()
	open := a.project()
	closed, err := a.manager.CreateProject("salaries", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	shown, secret := a.terminal(open, session.Shell), a.terminal(closed, session.Shell)

	limits := map[string]string{} // by device, the only project that it may see
	a.server.sight = func(device, project string) bool { return limits[device] == "" || limits[device] == project }
	keys := map[string]ed25519.PrivateKey{}
	for _, name := range []string{"Owner", "Guest of work", "Guest of salaries"} {
		key := newKey(t)
		d, err := a.access.Add(key.Public().(ed25519.PublicKey), name)
		if err != nil {
			t.Fatal(err)
		}
		keys[name] = key
		switch name {
		case "Guest of work":
			limits[d.ID] = open.ID
		case "Guest of salaries":
			limits[d.ID] = closed.ID
		}
	}
	owner, guest, other := a.connect(keys["Owner"]), a.connect(keys["Guest of work"]), a.connect(keys["Guest of salaries"])

	guest.at(api.PresenceArgs{Project: open.ID, Terminal: shown.ID})
	owner.at(api.PresenceArgs{Project: closed.ID, Terminal: secret.ID})
	other.at(api.PresenceArgs{Project: closed.ID, Terminal: secret.ID})
	other.must("watch", api.WatchArgs{Watch: 1, Terminal: secret.ID}, nil)
	other.must("input", api.InputArgs{Watch: 1, Data: "x"}, nil)
	within(t, time.Second, "the owner sees all", func() bool {
		return owner.people()["Guest of salaries"].Typing == secret.ID && owner.people()["Guest of work"].Terminal == shown.ID
	})
	within(t, time.Second, "the guest sees the owner", func() bool { return len(guest.people()) == 2 })
	if got := guest.people()["Owner"]; got.ID == "" || got.Project != "" || got.Terminal != "" {
		t.Errorf("the owner, to a guest: %+v", got)
	}
	// Also a report about a project that the device itself may not see is ignored.
	other.at(api.PresenceArgs{Project: open.ID, Terminal: shown.ID})
	within(t, time.Second, "ignored", func() bool { return owner.people()["Guest of salaries"].Project == "" })

	// The owner moves between a project that the guest may see and one that it may not. In the second,
	// what the guest gets is the same as when the owner is nowhere.
	owner.at(api.PresenceArgs{Project: open.ID, Terminal: shown.ID})
	within(t, time.Second, "the owner is in work", func() bool { return guest.people()["Owner"].Terminal == shown.ID })
	owner.at(api.PresenceArgs{})
	within(t, time.Second, "the owner is nowhere", func() bool { return guest.people()["Owner"].Project == "" })
	lists := len(guest.lists())
	owner.at(api.PresenceArgs{Project: closed.ID, Terminal: secret.ID})
	other.at(api.PresenceArgs{Project: closed.ID})
	other.must("input", api.InputArgs{Watch: 1, Data: "y"}, nil)
	time.Sleep(typingFor + 5*presenceEvery)
	if got := guest.lists(); len(got) != lists {
		t.Error("the guest was told about what it may not see:", got[lists:])
	}
	all := strings.Join(guest.lists(), "\n")
	for _, text := range []string{closed.ID, secret.ID, "salaries", "Guest of salaries"} {
		if strings.Contains(all, text) {
			t.Errorf("the guest of work got %q: %s", text, all)
		}
	}
	all = strings.Join(other.lists(), "\n")
	for _, text := range []string{open.ID, shown.ID, "Guest of work"} {
		if strings.Contains(all, text) {
			t.Errorf("the guest of salaries got %q: %s", text, all)
		}
	}
}

// Only approved devices of a role with the right may report and get the list. Agents on a device have no
// operation for it.
func TestPresenceRefused(t *testing.T) {
	a := newApp(t)
	p := a.project()
	stranger := a.connect(newKey(t))
	if err := stranger.call(api.Presence, api.PresenceArgs{Project: p.ID}, nil); err == nil || err.Code != api.UnknownDevice {
		t.Error(err)
	}
	one, d := a.approved("Laptop")
	if err := a.server.SetAgents(d.ID, access.Agents{Mode: access.AgentsAll}, false); err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"agent-presence", "agent-people"} {
		if err := one.call(op, struct{}{}, nil); err == nil || err.Code != api.NoRight {
			t.Error(op, err)
		}
	}
	// A connection that is only for ports has nothing to say about where its user is.
	ports := a.connectAs(newKey(t), api.PortsHello("client-1"))
	if err := ports.call(api.Presence, api.PresenceArgs{}, nil); err == nil || err.Code != api.NoRight {
		t.Error(err)
	}
	time.Sleep(3 * presenceEvery)
	if got := append(stranger.lists(), ports.lists()...); len(got) != 0 {
		t.Error("got", got)
	}
	if got := a.server.People(); len(got) != 1 || got[0].Device != "Laptop" {
		t.Errorf("%+v", got)
	}
	// Removing a device takes it from the list.
	two, other := a.approved("Tablet")
	two.at(api.PresenceArgs{})
	within(t, time.Second, "listed", func() bool { return len(two.people()) == 2 })
	if err := a.server.Remove(other.ID); err != nil {
		t.Fatal(err)
	}
	within(t, time.Second, "removed", func() bool { return len(a.server.People()) == 1 })
}
