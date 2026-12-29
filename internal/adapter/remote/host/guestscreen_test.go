package host

import (
	"crypto/ed25519"
	"crypto/x509"
	"net"
	"slices"
	"testing"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/wire"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/screen"
	"foxterm/internal/infra/screen/screentest"
	"foxterm/internal/usecase/guests"
	"foxterm/protocol/cert"
)

func newSharedScreen(t *testing.T, members ...string) (*sharing, *screentest.System) {
	t.Helper()
	s, system := newShared(t, "acme", "other"), screentest.New()
	s.server.screens = newScreens(s.server, system)
	t.Cleanup(s.server.screens.close)
	for _, m := range members {
		s.seesScreen("acme", m, true)
	}
	return s, system
}

func (s *sharing) seesScreen(org, member string, control bool) {
	s.t.Helper()
	g := access.ScreenGrant{Guest: access.Guest{Account: "work", Org: org, Member: member}, Name: member, Control: control, Expires: time.Now().Add(time.Hour)}
	if err := s.store.GiveScreen(g, member); err != nil {
		s.t.Fatal(err)
	}
}

// watcherOf connects an approved device of a member for the screen.
func (s *sharing) watcherOf(org, member string) *device {
	s.t.Helper()
	return must(s.tryWatcherOf(org, member))
}

func (s *sharing) tryWatcherOf(org, member string) (*device, error) {
	s.t.Helper()
	key := newKey(s.t)
	x := s.teams[org].issue(member, 1, key, cert.Client, s.now().Add(time.Hour))
	if err := s.store.Approve(must(s.store.Identify(org, []*x509.Certificate{x}, cert.Client)), member, "laptop"); err != nil {
		s.t.Fatal(err)
	}
	hello := api.Hello("guest-1")
	hello.Name, hello.Features = "laptop", append(hello.Features, api.FeatureScreenOnly)
	return s.enterWith(hello, org, key, x, nil)
}

// The connection for the screen is for nothing else, and the other one is not for the screen.
func TestGuestScreenOperations(t *testing.T) {
	s, system := newSharedScreen(t, "rani")
	s.useFakeShell()
	p := s.named("opened")
	shell := s.shell(p, "a")
	s.shareAs("acme", "rani", p, access.Full)
	d := s.watcherOf("acme", "rani")
	state := d.openScreen()
	if !state.CanControl || state.Clipboard != "" || len(state.Viewers) != 1 {
		t.Errorf("%+v", state)
	}
	allowed := []string{api.ScreenOpen, api.ScreenClose, api.ScreenAck, api.ScreenPointer, api.ScreenControl, api.ScreenInput}
	all := s.everything(p, shell.ID)
	all["enroll"], all["new-operation"] = api.EnrollArgs{Name: "x"}, struct{}{}
	for op, args := range all {
		if op == api.Direct || slices.Contains(allowed, op) {
			continue
		}
		if err := d.call(op, args, nil); err == nil || err.Code != api.NoRight {
			t.Errorf("%s: %+v", op, err)
		}
	}
	d.mu.Lock()
	for _, m := range d.events {
		if slices.Contains([]string{api.Projects, api.PeopleChanged, api.ControlChanged, api.DraftChanged}, m.Event) {
			t.Error("the connection for the screen gets", m.Event)
		}
	}
	d.mu.Unlock()
	if system.Active() != 1 {
		t.Error(system.Active())
	}

	other := s.approvedGuest("acme", "rani") // it asks, because the key is another one
	for _, op := range allowed {
		if err := other.call(op, all[op], nil); err == nil || err.Code != api.NoRight {
			t.Errorf("%s on the connection for the terminals: %+v", op, err)
		}
	}
}

// Guests leave room for the devices of the owner, and those of two organizations do not learn about each other.
func TestGuestsOnScreen(t *testing.T) {
	s, _ := newSharedScreen(t, "rani", "budi", "citra", "dewi")
	s.seesScreen("other", "eko", true)
	rani := s.watcherOf("acme", "rani")
	rani.openScreen()
	eko := s.watcherOf("other", "eko")
	for _, v := range eko.openScreen().Viewers {
		if !v.You && (v.Person.ID != "other" || v.Person.Name != "Somebody else" || v.Device != "") {
			t.Errorf("%+v", v)
		}
	}
	for _, v := range s.watcherOf("acme", "budi").openScreen().Viewers {
		if v.Person.Name == "rani" && v.Device == "" || v.Person.Name == "eko" {
			t.Errorf("%+v", v)
		}
	}
	if err := s.watcherOf("acme", "citra").call(api.ScreenOpen, struct{}{}, nil); err == nil || err.Code != api.ScreenFull {
		t.Errorf("%+v", err)
	}
	laptop, _ := s.watcher("Laptop")
	laptop.openScreen()

	// The holder has another ID for each of them.
	rani.must(api.ScreenControl, api.ScreenControlArgs{Take: true}, nil)
	eventually(t, "somebody has control", func() bool { return eko.holder() != "" && rani.holder() != "" })
	if eko.holder() == rani.holder() {
		t.Error("a guest of another organization learns who has control")
	}
	if err := eko.call(api.ScreenControl, api.ScreenControlArgs{Take: true}, nil); err == nil || err.Code != api.ScreenNoControl {
		t.Errorf("%+v", err)
	}
	s.seesScreen("acme", "rani", false)
	eventually(t, "without the right, no control", func() bool { return eko.holder() == "" })
	if !rani.hasEnded(5 * time.Second) {
		t.Error("she watches what the owner does not share")
	}
}

// The screen stays awake and unlocked for the owner, not for a guest who is left.
func TestGuestStaysAfterOwner(t *testing.T) {
	s, system := newSharedScreen(t, "rani")
	system.Set(func(st *screen.Status) { st.Locked, st.Extension = true, screen.ExtensionOn })
	laptop, _ := s.watcher("Laptop")
	laptop.openScreen()
	laptop.must(api.ScreenControl, api.ScreenControlArgs{Take: true}, nil)
	system.SetLocked(false)
	var state api.ScreenState
	eventually(t, "it is unlocked", func() bool { return laptop.lastEvent(api.ScreenChanged, &state) && !state.Locked })
	rani := s.watcherOf("acme", "rani")
	rani.openScreen()
	if system.Awake() != 1 || system.Locks() != 0 {
		t.Error(system.Awake(), system.Locks())
	}
	laptop.raw.Close()
	eventually(t, "it is locked, and may sleep", func() bool { return system.Awake() == 0 && system.Locks() == 1 })
	if err := rani.call(api.ScreenControl, api.ScreenControlArgs{Take: true}, nil); err == nil || err.Code != api.ScreenLocked {
		t.Errorf("%+v", err)
	}
}

// A device that is removed between its handshake and its hello is a stranger, and strangers cannot ask over the internet.
func TestNoEnrolmentOverRelay(t *testing.T) {
	s := newShared(t, "acme")
	place := guests.Place{Account: "work", Org: "acme"}
	if err := s.store.SetOwn(place, true); err != nil {
		t.Fatal(err)
	}
	key := newKey(t)
	dev := must(s.access.Add(key.Public().(ed25519.PublicKey), "Laptop"))
	a, b := net.Pipe()
	defer a.Close()
	go s.server.ServeRelayed(t.Context(), b, place)
	// Those who have proven nothing at the other gate do not push it out.
	for range maxWaiting {
		c := must(dialAt(s.gate))
		defer c.Close()
	}
	tls := must(wire.Client(t.Context(), a, key, wire.Pin(s.access.Key().Public().(ed25519.PublicKey))))
	time.Sleep(100 * time.Millisecond) // the host waits for the hello
	if err := s.server.Remove(dev.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.server.OpenEnrolment(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := wire.Greet(tls, api.Hello("thief")); err == nil {
		_ = wire.NewWriter(tls, wire.MaxToHost).JSON(api.Request{ID: 1, Op: api.Enroll, Args: marshal(api.EnrollArgs{Name: "New laptop"})})
	}
	if !closed(a, 5*time.Second) {
		t.Error("it stays connected")
	}
	if e := s.server.State().Enrolment; e == nil || e.Request != nil {
		t.Errorf("%+v", e)
	}
}

func TestGuestsCannotFillTheLog(t *testing.T) {
	s := newShared(t, "acme")
	s.share("acme", "budi", s.named("work"))
	key := newKey(t)
	x := s.teams["acme"].issue("budi", 1, key, cert.Client, s.now().Add(time.Hour))
	hello := api.Hello("guest-1")
	hello.Features = append(hello.Features, api.FeatureScreenOnly)
	for range 150 {
		if d, err := s.enterWith(hello, "acme", key, x, nil); err == nil {
			d.raw.Close()
		}
	}
	eventually(t, "all have left", func() bool { return len(s.server.allGuests()) == 0 })
	count := map[string]int{}
	for _, e := range must(s.access.Log.Recent(1000)) {
		count[e.Event]++
	}
	// Both have the same limit, which lets more through the longer this takes.
	if in, out := count["guest-connect"], count["guest-disconnect"]; in >= 150 || out > in+20 {
		t.Error(in, out)
	}
}

// Whoever can only watch sees what the owner shares, until the owner stops, and not the next time.
func TestWatchOnlyWhileShared(t *testing.T) {
	s, system := newSharedScreen(t)
	x := s.server.screens
	system.AllowControl(true)
	s.seesScreen("acme", "budi", false)
	early := s.watcherOf("acme", "budi")
	if !early.hasEnded(5 * time.Second) {
		if err := early.call(api.ScreenOpen, struct{}{}, nil); err == nil || system.Active() != 0 {
			t.Fatal("a guest has opened the screen by themselves")
		}
	}
	laptop, _ := s.watcher("Laptop")
	laptop.openScreen()
	if err := s.watcherOf("acme", "budi").call(api.ScreenOpen, struct{}{}, nil); err == nil {
		t.Fatal("a guest watches because a device of the owner does")
	}
	if err := x.start(t.Context(), screen.Monitor); err != nil {
		t.Fatal(err)
	}
	budi := s.watcherOf("acme", "budi")
	if state := budi.openScreen(); state.CanControl {
		t.Errorf("%+v", state)
	}
	if err := budi.call(api.ScreenControl, api.ScreenControlArgs{Take: true}, nil); err == nil {
		t.Error("with control")
	}
	// Another choice goes on with those who watch.
	if err := x.start(t.Context(), screen.Window); err != nil {
		t.Fatal(err)
	}
	if n := len(x.sharing().Viewers); n != 2 || len(s.store.ScreenShares()) != 1 {
		t.Error(n, s.store.ScreenShares())
	}
	if err := x.stop(); err != nil {
		t.Fatal(err)
	}
	if !budi.hasEnded(5*time.Second) || len(s.store.ScreenShares()) != 0 {
		t.Error("the grant is still there:", s.store.ScreenShares())
	}
	if err := x.start(t.Context(), screen.Monitor); err != nil {
		t.Fatal(err)
	}
	again, err := s.tryWatcherOf("acme", "budi")
	if err == nil && again.call(api.ScreenOpen, struct{}{}, nil) == nil {
		t.Error("the next one is shared with them too")
	}
}
