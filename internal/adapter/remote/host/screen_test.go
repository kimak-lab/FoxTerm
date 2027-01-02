package host

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/wire"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/screen"
	"foxterm/internal/infra/screen/screentest"
)

// screenDevice puts the pictures together that a device gets.
type screenDevice struct {
	noAck atomic.Bool

	mu       sync.Mutex
	open     []byte
	pictures []wire.ScreenPart // whole ones
}

func (s *screenDevice) got(d *device, body []byte) {
	p, err := wire.ParseScreen(body)
	if err != nil {
		d.t.Error(err)
		return
	}
	s.mu.Lock()
	if p.First {
		s.open = nil
	}
	s.open = append(s.open, p.Data...)
	if p.Last {
		whole := p
		whole.Data = s.open
		s.pictures = append(s.pictures, whole)
		s.open = nil
	}
	s.mu.Unlock()
	if !s.noAck.Load() {
		_ = d.w.JSON(api.Request{Op: api.ScreenAck, Args: marshal(api.AckArgs{Bytes: len(p.Data)})})
	}
}

func (s *screenDevice) all() []wire.ScreenPart {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.pictures)
}

func newScreenApp(t *testing.T) (*app, *screentest.System) {
	system := screentest.New()
	return newAppScreen(t, filepath.Join(t.TempDir(), "remote"), "", system), system
}

// watcher is an approved device with a connection for the screen.
func (a *app) watcher(name string) (*device, access.Device) {
	a.t.Helper()
	key := newKey(a.t)
	d, err := a.access.Add(key.Public().(ed25519.PublicKey), name)
	if err != nil {
		a.t.Fatal(err)
	}
	return a.connectAs(key, api.ScreenHello("client-1")), d
}

func (d *device) openScreen() api.ScreenState {
	d.t.Helper()
	var state api.ScreenState
	d.must(api.ScreenOpen, struct{}{}, &state)
	return state
}

// lastEvent reads the newest event with a name into v.
func (d *device) lastEvent(name string, v any) bool {
	reflect.ValueOf(v).Elem().SetZero()
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, m := range slices.Backward(d.events) {
		if m.Event == name {
			if err := json.Unmarshal(m.Data, v); err != nil {
				d.t.Error(err)
			}
			return true
		}
	}
	return false
}

func (d *device) holder() string {
	var state api.ScreenState
	d.lastEvent(api.ScreenChanged, &state)
	return state.Holder
}

func (d *device) endedWith() api.Code {
	var e api.Error
	d.lastEvent(api.ScreenEnded, &e)
	return e.Code
}

func inputs(list ...api.ScreenInputOne) api.ScreenInputArgs { return api.ScreenInputArgs{Inputs: list} }

func screenLog(a *app) (out []string) {
	for _, s := range a.log() {
		if strings.HasPrefix(s, "screen-") {
			out = append(out, s)
		}
	}
	return out
}

func TestScreenIsWatched(t *testing.T) {
	a, system := newScreenApp(t)
	d, info := a.watcher("Laptop")
	if system.Active() != 0 {
		t.Fatal("the screen is captured before anybody has opened it")
	}
	state := d.openScreen()
	want := api.ScreenState{Kind: "screen", CanControl: true, Clipboard: api.ClipNotAllowed, Viewers: []api.ScreenViewer{{ID: info.ID, Person: api.Person{ID: api.OwnerID}, Device: "Laptop", You: true}}}
	if fmt.Sprint(state) != fmt.Sprint(want) {
		t.Errorf("%+v, want %+v", state, want)
	}
	c := system.Last()
	// The first picture that a device gets needs no other one.
	c.Send(screentest.Test(10, false))
	big := screentest.Test(100_000, true)
	for i := range big.Data {
		big.Data[i] = byte(i * 7)
	}
	big.ShownWidth = 800
	c.Send(big)
	c.Send(screentest.Test(20, false))
	eventually(t, "two pictures", func() bool { return len(d.screen.all()) == 2 })
	got := d.screen.all()
	if !got[0].Key || got[0].Width != 800 || got[0].Height != 1080 || !bytes.Equal(got[0].Data, big.Data) || got[1].Key || len(got[1].Data) != 20 {
		t.Errorf("%+v", []int{len(got[0].Data), len(got[1].Data)})
	}
	if system.Awake() != 1 {
		t.Error("the screen may lock itself while it is watched")
	}
	d.must(api.ScreenClose, struct{}{}, nil)
	eventually(t, "nothing is captured", func() bool { return system.Active() == 0 && system.Awake() == 0 })
	eventually(t, "the log", func() bool { return len(screenLog(a)) == 4 })
	if got := screenLog(a); !slices.Equal(got, []string{"screen-start=ok: screen Laptop", "screen-watch=ok Laptop", "screen-leave=ok Laptop", "screen-end=ok: nobody watches"}) {
		t.Errorf("%q", got)
	}
}

func TestScreenRefused(t *testing.T) {
	a, system := newScreenApp(t)
	d, _ := a.watcher("Laptop")
	for _, c := range []struct {
		change func(*screen.Status)
		want   api.Code
	}{
		{func(s *screen.Status) { s.SetUp = false }, api.ScreenNotSetUp},
		{func(s *screen.Status) { s.SetUp, s.Locked = true, true }, api.ScreenLocked},
		{func(s *screen.Status) { s.Locked, s.Supported = false, false }, api.Failed},
	} {
		system.Set(c.change)
		if err := d.call(api.ScreenOpen, struct{}{}, nil); err == nil || err.Code != c.want || err.Message == "" {
			t.Errorf("%+v, want %s", err, c.want)
		}
	}
	if len(system.Captures()) != 0 {
		t.Error("something was captured")
	}
	// With the extension, a locked screen can be opened.
	system.Set(func(s *screen.Status) { s.Supported, s.Locked, s.Extension = true, true, screen.ExtensionOn })
	if state := d.openScreen(); !state.Locked {
		t.Error("the device is not told that the screen is locked")
	}
}

// Whoever may not use this computer does not see its screen either, and neither does a connection for
// something else.
func TestScreenRights(t *testing.T) {
	a, system := newScreenApp(t)
	stranger := a.connectAs(newKey(t), api.ScreenHello("client-1"))
	if err := stranger.call(api.ScreenOpen, struct{}{}, nil); err == nil || err.Code != api.UnknownDevice {
		t.Errorf("a stranger: %+v", err)
	}
	d, _ := a.watcher("Laptop")
	for _, op := range []string{"projects", "create-project", api.PortOn, api.FilesList} {
		if err := d.call(op, struct{}{}, nil); err == nil || err.Code != api.NoRight {
			t.Errorf("%s on a connection for the screen: %+v", op, err)
		}
	}
	terminals, _ := a.approved("Tablet")
	for _, op := range []string{api.ScreenOpen, api.ScreenControl, api.ScreenInput} {
		if err := terminals.call(op, struct{}{}, nil); err == nil || err.Code != api.NoRight {
			t.Errorf("%s on a connection for terminals: %+v", op, err)
		}
	}
	if len(system.Captures()) != 0 {
		t.Error("something was captured")
	}

	// A role that this version does not know.
	folder := t.TempDir()
	key := newKey(t)
	pub := key.Public().(ed25519.PublicKey)
	body, _ := json.Marshal([]access.Device{{ID: access.DeviceID(pub), Name: "Guest", Role: "view", Key: pub}})
	if err := os.WriteFile(filepath.Join(folder, "devices.json"), body, 0o600); err != nil {
		t.Fatal(err)
	}
	other := newAppScreen(t, folder, "", system)
	guest := other.connectAs(key, api.ScreenHello("client-1"))
	for _, op := range []string{api.ScreenOpen, api.ScreenControl, api.ScreenInput} {
		if err := guest.call(op, struct{}{}, nil); err == nil || err.Code != api.NoRight {
			t.Errorf("%s with an unknown role: %+v", op, err)
		}
	}
}

// A connection for the screen does not look like a second device or person, and a host without a screen
// does not claim to have one.
func TestScreenConnectionIsNoDevice(t *testing.T) {
	a, _ := newScreenApp(t)
	key := newKey(t)
	info, err := a.access.Add(key.Public().(ed25519.PublicKey), "Laptop")
	if err != nil {
		t.Fatal(err)
	}
	d := a.connectAs(key, api.ScreenHello("client-1"))
	d.openScreen()
	if n := len(a.server.State().Connections); n != 1 {
		t.Error(n, "connections with only the screen")
	}
	if slices.ContainsFunc(a.server.People(), func(p api.Someone) bool { return p.ID == info.ID }) {
		t.Error("a connection for the screen counts as someone")
	}
	a.connect(key).must("projects", struct{}{}, nil)
	if n := len(a.server.State().Connections); n != 1 {
		t.Error(n, "connections of one device")
	}
	if s := a.server.State().Screen; s == nil || len(s.Viewers) != 1 || s.Viewers[0].DeviceID != info.ID {
		t.Errorf("%+v", s)
	}

	for _, with := range []bool{true, false} {
		b := a
		if !with {
			b = newApp(t)
		}
		raw := b.begin()
		tls, err := wire.Client(t.Context(), raw, newKey(t), wire.Pin(b.access.Key().Public().(ed25519.PublicKey)))
		if err != nil {
			t.Fatal(err)
		}
		_, hello, err := wire.Greet(tls, api.Hello("client-1"))
		if err != nil || slices.Contains(hello.Features, api.FeatureScreen) != with {
			t.Error(with, hello.Features, err)
		}
	}
}

func TestScreenIsCapturedOnce(t *testing.T) {
	a, system := newScreenApp(t)
	var list []*device
	for i := range maxScreenViewers {
		d, _ := a.watcher(fmt.Sprint("Laptop ", i))
		list = append(list, d)
	}
	var wait sync.WaitGroup
	for _, d := range list {
		wait.Go(func() { d.openScreen() })
	}
	wait.Wait()
	if n := len(system.Captures()); n != 1 {
		t.Fatal(n, "captures")
	}
	system.Last().Send(screentest.Test(50_000, true))
	for _, d := range list {
		eventually(t, "a picture", func() bool { return len(d.screen.all()) == 1 })
	}
	more, _ := a.watcher("One more")
	if err := more.call(api.ScreenOpen, struct{}{}, nil); err == nil || err.Code != api.ScreenFull {
		t.Errorf("%+v", err)
	}
	list[0].raw.Close()
	eventually(t, "room for another one", func() bool { return more.call(api.ScreenOpen, struct{}{}, nil) == nil })
	if system.Active() != 1 {
		t.Error("the screen is not shared anymore")
	}
}

// A device that connects again takes the place of its old connection.
func TestScreenSameDeviceAgain(t *testing.T) {
	a, system := newScreenApp(t)
	key := newKey(t)
	if _, err := a.access.Add(key.Public().(ed25519.PublicKey), "Laptop"); err != nil {
		t.Fatal(err)
	}
	old := a.connectAs(key, api.ScreenHello("client-1"))
	old.openScreen()
	d := a.connectAs(key, api.ScreenHello("client-1"))
	if state := d.openScreen(); len(state.Viewers) != 1 {
		t.Errorf("%+v", state.Viewers)
	}
	select {
	case <-old.ended:
	case <-time.After(5 * time.Second):
		t.Error("the old connection is still there")
	}
	if len(system.Captures()) != 1 || system.Active() != 1 {
		t.Error("the screen was captured again")
	}
}

// A device that does not read holds nobody up, and what waits for it is limited.
func TestScreenWithSlowDevice(t *testing.T) {
	a, system := newScreenApp(t)
	slow, _ := a.watcher("Slow")
	fast, _ := a.watcher("Fast")
	slow.openScreen()
	fast.openScreen()
	slow.screen.noAck.Store(true)
	slow.gate.Lock()
	defer slow.gate.Unlock()
	c := system.Last()
	const pictures = 900 // of half a minute, with a complete one every second
	waiting := 0
	for i := range pictures {
		for !c.Send(screentest.Test(40_000, i%30 == 0)) {
			time.Sleep(time.Millisecond)
		}
		eventually(t, "a picture for the other device", func() bool { return len(fast.screen.all()) == i+1 })
		x := a.server.screens
		x.mu.Lock()
		for _, v := range x.share.viewers {
			waiting = max(waiting, v.queued)
		}
		x.mu.Unlock()
	}
	if waiting > wire.MaxPicture {
		t.Error(waiting, "bytes waited")
	}
	if n := len(slow.screen.all()); n > 200 {
		t.Error("the slow device got", n)
	}
}

// A screen that no device can take is not encoded, and a device that is behind asks for a picture to go on with.
func TestScreenWaitsForDevices(t *testing.T) {
	a, system := newScreenApp(t)
	slow, _ := a.watcher("Slow")
	slow.openScreen()
	c := system.Last()
	if c.Refreshes() != 0 {
		t.Error("the first picture was asked for")
	}
	slow.screen.noAck.Store(true)
	c.Send(screentest.Test(1000, true))
	eventually(t, "the picture", func() bool { return len(slow.screen.all()) == 1 })
	time.Sleep(2 * screenLate)
	c.Send(screentest.Test(1000, false))
	eventually(t, "nobody can take pictures", c.Held)

	fast, _ := a.watcher("Fast")
	fast.openScreen()
	if c.Held() || c.Refreshes() != 1 {
		t.Errorf("held %v and asked %d times for a new device", c.Held(), c.Refreshes())
	}
	c.Send(screentest.Test(1000, true))
	eventually(t, "a picture for the other device", func() bool { return len(fast.screen.all()) == 1 })
	if c.Held() {
		t.Error("one slow device holds up the others")
	}
	a.server.screens.mu.Lock()
	for _, v := range a.server.screens.share.viewers {
		v.dropQueue()
		v.asked = time.Time{}
	}
	a.server.screens.mu.Unlock()
	started := time.Now()
	eventually(t, "the fast device asks", func() bool {
		c.Send(screentest.Test(1000, false))
		return c.Refreshes() > 1
	})
	c.Send(screentest.Test(1000, false))
	time.Sleep(50 * time.Millisecond)
	if n := c.Refreshes(); n != 2 && time.Since(started) < screenRefresh {
		t.Error("asked", n, "times")
	}
	_ = fast.w.JSON(api.Request{ID: 90, Op: api.ScreenClose})
	eventually(t, "only the slow one is left", c.Held)
	_ = slow.w.JSON(api.Request{Op: api.ScreenAck, Args: marshal(api.AckArgs{Bytes: 1000})})
	eventually(t, "it goes on", func() bool {
		_ = slow.w.JSON(api.Request{Op: api.ScreenAck, Args: marshal(api.AckArgs{Bytes: 1})})
		return !c.Held()
	})
}

// What a client says about what has arrived cannot be more than what was sent.
func TestScreenAckTooMuch(t *testing.T) {
	a, _ := newScreenApp(t)
	d, _ := a.watcher("Laptop")
	d.openScreen()
	_ = d.w.JSON(api.Request{Op: api.ScreenAck, Args: marshal(api.AckArgs{Bytes: 1})})
	select {
	case <-d.ended:
	case <-time.After(5 * time.Second):
		t.Error("the connection goes on")
	}
}

func TestScreenStop(t *testing.T) {
	a, system := newScreenApp(t)
	var list []*device
	for i := range maxScreenViewers {
		d, _ := a.watcher(fmt.Sprint("Laptop ", i))
		d.openScreen()
		list = append(list, d)
	}
	c := system.Last()
	stop := make(chan struct{})
	var sending sync.WaitGroup
	sending.Go(func() {
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			case <-time.After(5 * time.Millisecond):
				c.Send(screentest.Test(30_000, i%20 == 0))
			}
		}
	})
	defer func() { close(stop); sending.Wait() }()
	eventually(t, "pictures", func() bool { return len(list[4].screen.all()) > 3 })
	start := time.Now()
	if err := a.server.screens.stop(); err != nil {
		t.Fatal(err)
	}
	for _, d := range list {
		eventually(t, "the end", func() bool { return d.endedWith() == api.ScreenStopped })
	}
	if d := time.Since(start); d > time.Second {
		t.Error("stopping took", d)
	}
	if !c.Ended() {
		t.Error("the screen is still captured")
	}
	refused := func(d *device) {
		t.Helper()
		if err := d.call(api.ScreenOpen, struct{}{}, nil); err == nil || err.Code != api.ScreenStopped {
			t.Errorf("%+v", err)
		}
	}
	refused(list[0])

	// Also after the app was started again, until the user allows it.
	b := newAppScreen(t, a.folder, "", system)
	d, _ := b.watcher("Tablet")
	refused(d)
	if err := b.access.SetScreenStopped(false); err != nil {
		t.Fatal(err)
	}
	d.openScreen()
}

func TestScreenOfRemovedDevice(t *testing.T) {
	a, system := newScreenApp(t)
	d, info := a.watcher("Laptop")
	d.openScreen()
	d.must(api.ScreenControl, api.ScreenControlArgs{Take: true}, nil)
	d.must(api.ScreenInput, inputs(api.ScreenInputOne{Kind: "key", Key: "ShiftLeft", Down: true}), nil)
	c := system.Last()
	start := time.Now()
	if err := a.server.Remove(info.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-c.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the screen is still captured")
	}
	if took := time.Since(start); took > time.Second || c.Down() != 0 {
		t.Error("ended after", took, "with", c.Down(), "keys down")
	}
	if got := screenLog(a); !slices.Contains(got, "screen-leave=ok Laptop") {
		t.Errorf("%q", got) // with the name, although the device is gone
	}
}

// While the user shares a window, devices get that and nothing else.
func TestScreenSharedByHost(t *testing.T) {
	a, system := newScreenApp(t)
	early, _ := a.watcher("Early")
	early.openScreen()
	whole := system.Last()
	if err := a.server.screens.start(t.Context(), screen.Window); err != nil {
		t.Fatal(err)
	}
	if !whole.Ended() {
		t.Error("the whole screen is still captured")
	}
	late, _ := a.watcher("Late")
	if state := late.openScreen(); state.Kind != "window" {
		t.Errorf("%+v", state)
	}
	window := system.Last()
	window.Send(screentest.Test(10, true))
	for _, d := range []*device{early, late} {
		eventually(t, "a picture of the window", func() bool { return len(d.screen.all()) == 1 })
	}
	// It goes on while nobody watches.
	early.raw.Close()
	late.must(api.ScreenClose, struct{}{}, nil)
	eventually(t, "nobody watches", func() bool { s := a.server.State().Screen; return s != nil && len(s.Viewers) == 0 })
	eventually(t, "the screen can lock itself", func() bool { return system.Awake() == 0 })
	if window.Ended() {
		t.Error("the window is not shared anymore")
	}
	late.openScreen()
	window.End(screen.ErrEnded)
	eventually(t, "the end", func() bool { return late.endedWith() == api.ScreenGone })
	if a.server.State().Screen != nil {
		t.Error("something is still shared")
	}
}

// After a change of the scale, the video stops. Whoever watches goes on, and keeps control.
func TestScreenOpensAgain(t *testing.T) {
	a, system := newScreenApp(t)
	d, info := a.watcher("Laptop")
	d.openScreen()
	d.must(api.ScreenControl, api.ScreenControlArgs{Take: true}, nil)
	for i := range maxScreenRestarts {
		system.Last().End(screen.ErrStopped)
		eventually(t, "it is opened again", func() bool { return len(system.Captures()) == i+2 && system.Active() == 1 })
		eventually(t, "a picture", func() bool { system.Last().Send(screentest.Test(9, true)); return len(d.screen.all()) > i })
	}
	d.must(api.ScreenInput, inputs(api.ScreenInputOne{Kind: "key", Key: "KeyA", Down: true}), nil)
	if s := a.server.State().Screen; system.Last().Down() != 1 || s == nil || s.Holder != info.ID {
		t.Errorf("control is gone: %+v", s)
	}
	// Not without end.
	system.Last().End(screen.ErrStopped)
	eventually(t, "the end", func() bool { return d.endedWith() == api.ScreenGone })
}

// The dialog is open once at a time, and closes when remote access is turned off.
func TestScreenDialog(t *testing.T) {
	a, system := newScreenApp(t)
	system.Set(func(s *screen.Status) { s.SetUp = false })
	system.HoldOpen()
	x := a.server.screens
	first := make(chan error, 1)
	go func() { _, err := x.setUp(context.Background()); first <- err }()
	eventually(t, "the dialog", func() bool { x.mu.Lock(); defer x.mu.Unlock(); return x.asking })
	if err := x.start(t.Context(), screen.Window); err != errScreenAsking {
		t.Error(err)
	}
	d, _ := a.watcher("Laptop")
	if err := d.call(api.ScreenOpen, struct{}{}, nil); err == nil || err.Code != api.Busy {
		t.Errorf("%+v", err)
	}
	a.server.Close()
	select {
	case err := <-first:
		if err == nil {
			t.Error("the screen was set up")
		}
	case <-time.After(5 * time.Second):
		t.Error("the dialog is still open")
	}
}

func TestScreenControl(t *testing.T) {
	a, system := newScreenApp(t)
	one, first := a.watcher("One")
	two, second := a.watcher("Two")
	one.openScreen()
	two.openScreen()
	c := system.Last()
	key := inputs(api.ScreenInputOne{Kind: "key", Key: "KeyA", Down: true})
	refused := func(d *device) {
		t.Helper()
		if err := d.call(api.ScreenInput, key, nil); err == nil || err.Code != api.ScreenNoControl {
			t.Errorf("%+v", err)
		}
	}
	refused(one)
	one.must(api.ScreenControl, api.ScreenControlArgs{Take: true}, nil)
	one.must(api.ScreenInput, inputs(
		api.ScreenInputOne{Kind: "move", X: 0.5, Y: 7},
		api.ScreenInputOne{Kind: "button", Down: true},
		api.ScreenInputOne{Kind: "button"},
		api.ScreenInputOne{Kind: "button", Button: 9, Down: true},
		api.ScreenInputOne{Kind: "wheel", Y: -2},
		api.ScreenInputOne{Kind: "key", Key: "KeyA", Down: true},
		api.ScreenInputOne{Kind: "key", Key: "Power", Down: true},
		api.ScreenInputOne{Kind: "other"}), nil)
	want := []string{"move 0.5 1", "button 0 down", "button 0 up", "wheel 0 -2", "key KeyA down"}
	if got := c.Inputs(); !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
	refused(two)
	eventually(t, "who has control", func() bool { return two.holder() == first.ID })

	// Another device takes it at once, and what was pressed is let go.
	two.must(api.ScreenControl, api.ScreenControlArgs{Take: true}, nil)
	if c.Down() != 0 {
		t.Error("a key stays down")
	}
	refused(one)
	eventually(t, "who has control", func() bool { return one.holder() == second.ID })
	two.must(api.ScreenInput, key, nil)

	// The user of the host takes it back.
	a.server.screens.loseControl(nil, access.Event{Event: "screen-control", Result: "ok: taken back here"})
	if c.Down() != 0 {
		t.Error("a key stays down")
	}
	refused(two)
	before := len(c.Inputs())

	// Giving it up, and leaving with it.
	two.must(api.ScreenControl, api.ScreenControlArgs{Take: true}, nil)
	two.must(api.ScreenInput, key, nil)
	two.must(api.ScreenControl, api.ScreenControlArgs{}, nil)
	refused(two)
	if c.Down() != 0 || len(c.Inputs()) == before {
		t.Error("a key stays down")
	}
	two.must(api.ScreenControl, api.ScreenControlArgs{Take: true}, nil)
	two.must(api.ScreenInput, key, nil)
	two.raw.Close()
	eventually(t, "nobody has control", func() bool { return one.holder() == "" && c.Down() == 0 })

	if body, err := os.ReadFile(filepath.Join(a.folder, "access.log")); err != nil || bytes.Contains(body, []byte("KeyA")) || !bytes.Contains(body, []byte("ok: taken back here")) {
		t.Errorf("%v %s", err, body)
	}
}

// A click that was made seconds ago must not hit what is there now.
func TestLateScreenRequests(t *testing.T) {
	a, system := newScreenApp(t)
	d, _ := a.watcher("Laptop")
	d.openScreen()
	d.must(api.ScreenControl, api.ScreenControlArgs{Take: true}, nil)
	for _, at := range []time.Time{time.Now().Add(-6 * time.Second), time.Now().Add(6 * time.Second), time.UnixMilli(0)} {
		for op, args := range map[string]any{
			api.ScreenOpen: struct{}{}, api.ScreenControl: api.ScreenControlArgs{Take: true},
			api.ScreenInput: inputs(api.ScreenInputOne{Kind: "button", Down: true}),
		} {
			if err := d.callAt(at, op, args, nil); err == nil || err.Code != api.Stale {
				t.Errorf("%s: %+v", op, err)
			}
		}
	}
	// What was late may have been letting go of a key, so all are let go, and control is lost.
	if got := system.Last().Inputs(); len(got) != 1 || got[0] != "release" {
		t.Errorf("%q", got)
	}
}

func TestScreenWithoutInput(t *testing.T) {
	a, system := newScreenApp(t)
	system.AllowControl(false)
	d, _ := a.watcher("Laptop")
	if d.openScreen().CanControl {
		t.Error("control is offered")
	}
	if err := d.call(api.ScreenControl, api.ScreenControlArgs{Take: true}, nil); err == nil {
		t.Error("control was given")
	}
}

// A network can end without a word. The keys do not stay down until the connection times out.
func TestScreenControlOfSilentDevice(t *testing.T) {
	a, system := newScreenApp(t)
	d, _ := a.watcher("Laptop")
	d.openScreen()
	d.must(api.ScreenControl, api.ScreenControlArgs{Take: true}, nil)
	d.must(api.ScreenInput, inputs(api.ScreenInputOne{Kind: "key", Key: "ShiftLeft", Down: true}), nil)
	c, start := system.Last(), time.Now()
	eventually(t, "the key is let go", func() bool { return c.Down() == 0 })
	if took := time.Since(start); took < silentAfter-time.Second || took > silentAfter+2*time.Second {
		t.Error("after", took)
	}
	if s := a.server.State().Screen; s == nil || s.Holder != "" || len(s.Viewers) != 1 {
		t.Errorf("%+v", s)
	}
}

func TestScreenPointers(t *testing.T) {
	a, _ := newScreenApp(t)
	one, first := a.watcher("One")
	two, _ := a.watcher("Two")
	one.openScreen()
	two.openScreen()
	seen := func(d *device) []api.ScreenPointerOf {
		var list api.ScreenPointerList
		d.lastEvent(api.ScreenPointers, &list)
		return list.Pointers
	}
	point := func(p api.ScreenPointerArgs) {
		_ = one.w.JSON(api.Request{Op: api.ScreenPointer, At: time.Now().UnixMilli(), Args: marshal(p)})
	}
	point(api.ScreenPointerArgs{X: 0.25, Y: -3})
	eventually(t, "the pointer", func() bool { return slices.Equal(seen(two), []api.ScreenPointerOf{{ID: first.ID, X: 0.25}}) })
	if len(seen(one)) != 0 {
		t.Error("a device sees its own pointer")
	}
	point(api.ScreenPointerArgs{Away: true})
	eventually(t, "no pointer", func() bool { return len(seen(two)) == 0 })
	point(api.ScreenPointerArgs{X: 1, Y: 1})
	eventually(t, "the pointer", func() bool { return len(seen(two)) == 1 })
	one.raw.Close()
	eventually(t, "no pointer of who has left", func() bool { return len(seen(two)) == 0 })
}

func TestScreenLocksAgain(t *testing.T) {
	a, system := newScreenApp(t)
	system.Set(func(s *screen.Status) { s.Locked, s.Extension = true, screen.ExtensionOn })
	d, _ := a.watcher("Laptop")
	d.openScreen()
	d.must(api.ScreenControl, api.ScreenControlArgs{Take: true}, nil)
	system.SetLocked(false) // with the password that the device has typed
	var state api.ScreenState
	eventually(t, "the device knows", func() bool { return d.lastEvent(api.ScreenChanged, &state) && !state.Locked && state.Holder != "" })
	if system.Locks() != 0 {
		t.Error("the screen was locked while it is watched")
	}
	d.raw.Close()
	eventually(t, "the screen is locked", func() bool { return system.Locks() == 1 })

	// Not if the user of the host has unlocked it.
	d, _ = a.watcher("Tablet")
	d.openScreen()
	system.SetLocked(false)
	d.must(api.ScreenClose, struct{}{}, nil)
	eventually(t, "nothing is captured", func() bool { return system.Active() == 0 })
	if system.Locks() != 1 {
		t.Error("the screen was locked again")
	}
}

// Without the extension, the desktop ends the capture when the screen is locked.
func TestScreenLockedWhileWatched(t *testing.T) {
	a, system := newScreenApp(t)
	d, _ := a.watcher("Laptop")
	d.openScreen()
	system.SetLocked(true)
	system.Last().End(screen.ErrEnded)
	eventually(t, "the reason", func() bool { return d.endedWith() == api.ScreenLocked })
}

// slowScreen is a screen whose Status or Lock waits for the test, as on a slow desktop.
type slowScreen struct {
	*screentest.System
	mu           sync.Mutex
	status, lock chan struct{} // to go on
	reached      chan struct{}
}

func newSlowScreen(t *testing.T) (*app, *slowScreen) {
	s := &slowScreen{System: screentest.New(), reached: make(chan struct{}, 16)}
	return newAppScreen(t, filepath.Join(t.TempDir(), "remote"), "", s), s
}

func (s *slowScreen) wait(which *chan struct{}) {
	s.mu.Lock()
	c := *which
	s.mu.Unlock()
	if c != nil {
		s.reached <- struct{}{}
		<-c
	}
}

func (s *slowScreen) Status(ctx context.Context) screen.Status {
	s.wait(&s.status)
	return s.System.Status(ctx)
}

func (s *slowScreen) Lock() error {
	s.wait(&s.lock)
	return s.System.Lock()
}

// hold lets the next calls wait until release is called.
func (s *slowScreen) hold(which *chan struct{}) (release func()) {
	c := make(chan struct{})
	s.mu.Lock()
	*which = c
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		*which = nil
		s.mu.Unlock()
		close(c)
	}
}

func TestScreenStoppedWhileItOpens(t *testing.T) {
	a, system := newSlowScreen(t)
	d, _ := a.watcher("Laptop")
	release := system.hold(&system.status)
	answer := make(chan *api.Error, 1)
	go func() { answer <- d.call(api.ScreenOpen, struct{}{}, nil) }()
	<-system.reached
	if err := a.server.screens.stop(); err != nil {
		t.Fatal(err)
	}
	release()
	if err := <-answer; err == nil || err.Code != api.ScreenStopped {
		t.Errorf("%+v", err)
	}
	if system.Active() != 0 {
		t.Error("the screen is captured after it was stopped")
	}
}

func TestScreenWindowSharedWhileItOpens(t *testing.T) {
	a, system := newSlowScreen(t)
	d, _ := a.watcher("Laptop")
	release := system.hold(&system.status)
	answer := make(chan *api.Error, 1)
	go func() { answer <- d.call(api.ScreenOpen, struct{}{}, nil) }()
	<-system.reached // the device has the whole screen, which is not shared yet
	system.mu.Lock()
	system.status = nil // only the device has to wait
	system.mu.Unlock()
	if err := a.server.screens.start(t.Context(), screen.Window); err != nil {
		t.Fatal(err)
	}
	release()
	if err := <-answer; err != nil {
		t.Fatal(err)
	}
	if s := a.server.State().Screen; s == nil || s.Kind != "window" || !s.ByHost || len(s.Viewers) != 1 || system.Active() != 1 {
		t.Errorf("%+v, %d captured", s, system.Active())
	}
}

func TestScreenLeftWhileItOpensAgain(t *testing.T) {
	a, system := newSlowScreen(t)
	system.Set(func(s *screen.Status) { s.Locked, s.Extension = true, screen.ExtensionOn })
	d, _ := a.watcher("Laptop")
	d.openScreen()
	d.must(api.ScreenControl, api.ScreenControlArgs{Take: true}, nil)
	system.SetLocked(false)
	open := system.HoldOpen()
	lock := system.hold(&system.lock)
	system.Last().End(screen.ErrStopped)
	d.raw.Close()
	<-system.reached // it is locked again, which takes a while
	open()
	time.Sleep(100 * time.Millisecond)
	lock()
	eventually(t, "nothing is captured", func() bool { return system.Active() == 0 && a.server.State().Screen == nil })
}

// The desktop needs a moment to check a password, and the device may be gone by then.
func TestScreenUnlockedAfterDeviceLeft(t *testing.T) {
	for name, leave := range map[string]func(*device){
		"connection lost": func(d *device) { d.raw.Close() },
		"closed":          func(d *device) { d.must(api.ScreenClose, struct{}{}, nil) },
	} {
		t.Run(name, func(t *testing.T) {
			a, system := newScreenApp(t)
			system.Set(func(s *screen.Status) { s.Locked, s.Extension = true, screen.ExtensionOn })
			d, _ := a.watcher("Laptop")
			d.openScreen()
			d.must(api.ScreenControl, api.ScreenControlArgs{Take: true}, nil)
			d.must(api.ScreenInput, inputs(api.ScreenInputOne{Kind: "key", Key: "Enter", Down: true}, api.ScreenInputOne{Kind: "key", Key: "Enter"}), nil)
			leave(d)
			eventually(t, "nothing is captured", func() bool { return system.Active() == 0 })
			if system.Locks() != 0 {
				t.Error("it was locked already")
			}
			system.SetLocked(false)
			eventually(t, "the screen is locked", func() bool { return system.Locks() == 1 })
		})
	}
}

func TestScreenUnlockedAfterControlWasLost(t *testing.T) {
	a, system := newScreenApp(t)
	system.Set(func(s *screen.Status) { s.Locked, s.Extension = true, screen.ExtensionOn })
	d, _ := a.watcher("Laptop")
	d.openScreen()
	d.must(api.ScreenControl, api.ScreenControlArgs{Take: true}, nil)
	d.must(api.ScreenInput, inputs(api.ScreenInputOne{Kind: "key", Key: "Enter", Down: true}), nil)
	a.server.screens.loseControl(nil, a.server.screens.here("screen-control", "ok: taken back here"))
	system.SetLocked(false)
	d.raw.Close()
	eventually(t, "the screen is locked", func() bool { return system.Locks() == 1 })
}

func TestScreenInputTooLate(t *testing.T) {
	a, system := newScreenApp(t)
	d, _ := a.watcher("Laptop")
	d.openScreen()
	d.must(api.ScreenControl, api.ScreenControlArgs{Take: true}, nil)
	d.must(api.ScreenInput, inputs(api.ScreenInputOne{Kind: "key", Key: "KeyA", Down: true}), nil)
	if system.Last().Down() != 1 {
		t.Fatal("the key is not down")
	}
	if err := d.callAt(time.Now().Add(-2*staleAfter), api.ScreenInput, inputs(api.ScreenInputOne{Kind: "key", Key: "KeyA"}), nil); err == nil || err.Code != api.Stale {
		t.Fatalf("%+v", err)
	}
	if s := a.server.State().Screen; system.Last().Down() != 0 || s.Holder != "" {
		t.Errorf("%d keys down, %+v", system.Last().Down(), s)
	}
}

func TestScreenInputEnds(t *testing.T) {
	a, system := newScreenApp(t)
	d, _ := a.watcher("Laptop")
	d.openScreen()
	d.must(api.ScreenControl, api.ScreenControlArgs{Take: true}, nil)
	system.Last().EndInput()
	if err := d.call(api.ScreenInput, inputs(api.ScreenInputOne{Kind: "key", Key: "KeyA", Down: true}), nil); err == nil {
		t.Error("it was accepted")
	}
	var state api.ScreenState
	eventually(t, "the device knows", func() bool { return d.lastEvent(api.ScreenChanged, &state) && state.Holder == "" && !state.CanControl })
}
