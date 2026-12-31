package client

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"foxterm/internal/adapter/remote/api"
	shared "foxterm/internal/domain/screen"
	"foxterm/internal/domain/session"
	"foxterm/internal/infra/screen/screentest"
)

// page is the page of a window that shows a screen.
type page struct {
	t  *testing.T
	in chan []byte
	// lazy means that it does not say that it has drawn something.
	lazy bool

	mu       sync.Mutex
	pictures [][]byte
	states   []screenNews
	pointers []api.ScreenPointerOf
	delay    int64
	notices  []string
	keys     []bool           // what it was told about SystemKeys
	moves    []clipMoveNews   // the last ones
	seen     [][]clipMoveNews // all of them
	ended    chan struct{}    // the app or the window has closed it
	served   chan struct{}    // ServeScreen has returned
}

func (p *page) Send(m []byte) error {
	select {
	case <-p.ended:
		return io.EOF
	default:
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if m[0] == viewPicture {
		p.pictures = append(p.pictures, m)
		if !p.lazy {
			select {
			case p.in <- []byte(`{"type":"drawn"}`):
			default:
				p.t.Error("the app does not read")
			}
		}
		return nil
	}
	var n screenNews
	if err := json.Unmarshal(m[1:], &n); err != nil {
		p.t.Error(err)
	}
	switch n.Type {
	case "state":
		p.states = append(p.states, n)
	case "pointers":
		p.pointers = n.Pointers
	case "delay":
		p.delay = n.Delay
	case "moves":
		p.moves = n.Moves
		p.seen = append(p.seen, n.Moves)
	case "notice":
		p.notices = append(p.notices, n.Message)
	case "keys":
		p.keys = append(p.keys, n.Got)
	}
	return nil
}

func (p *page) Receive() ([]byte, error) {
	select {
	case m := <-p.in:
		return m, nil
	case <-p.ended:
		return nil, io.EOF
	}
}

func (p *page) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	select {
	case <-p.ended:
	default:
		close(p.ended)
	}
	return nil
}

func (p *page) send(message string) { p.in <- []byte(message) }

func (p *page) state() screenNews {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.states) == 0 {
		return screenNews{}
	}
	return p.states[len(p.states)-1]
}

func (p *page) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.pictures)
}

func (p *page) is(status ScreenStatus) func() bool {
	return func() bool { return p.state().Status == status }
}

func showScreen(t *testing.T, c *Client, lazy bool) *page { return showScreenWith(t, c, lazy, nil) }

func showScreenWith(t *testing.T, c *Client, lazy bool, keys SystemKeys) *page {
	p := &page{t: t, in: make(chan []byte, 1000), lazy: lazy, ended: make(chan struct{}), served: make(chan struct{})}
	go func() { c.ServeScreen(p, keys); close(p.served) }()
	t.Cleanup(func() { p.Close(); <-p.served })
	return p
}

func newScreenHost(t *testing.T) (*app, *screentest.System) {
	system := screentest.New()
	return startAppScreen(t, filepath.Join(t.TempDir(), "remote"), "", system), system
}

func TestScreenIsShown(t *testing.T) {
	a, system := newScreenHost(t)
	c, _ := a.client(a.open)
	p := showScreen(t, c, false)
	eventually(t, "the screen", p.is(ScreenOn))
	if s := p.state(); s.Name == "" || s.Screen == nil || s.Screen.Kind != "screen" || len(s.Screen.Viewers) != 1 || !s.Screen.Viewers[0].You {
		t.Errorf("%+v", s)
	}
	picture := screentest.Test(100_000, true)
	picture.ShownWidth, picture.ShownHeight = 0x0102, 0x0304
	for i := range picture.Data {
		picture.Data[i] = byte(i * 3)
	}
	system.Last().Send(picture)
	system.Last().Send(screentest.Test(5, false))
	eventually(t, "two pictures", func() bool { return p.count() == 2 })
	p.mu.Lock()
	if first := p.pictures[0]; !slices.Equal(first[:6], []byte{viewPicture, 1, 1, 2, 3, 4}) || !slices.Equal(first[6:], picture.Data) {
		t.Error("the picture is not the same", len(first), first[:6])
	}
	if second := p.pictures[1]; second[1] != 0 || len(second) != 11 {
		t.Error(len(second), second[:6])
	}
	p.mu.Unlock()
	eventually(t, "the delay", func() bool { p.mu.Lock(); defer p.mu.Unlock(); return p.delay > 0 })

	// Closing the window ends it on the host.
	p.Close()
	<-p.served
	eventually(t, "nothing is captured", func() bool { return system.Active() == 0 })
}

// Everything a page may do arrives at the host, in order.
func TestScreenInput(t *testing.T) {
	a, system := newScreenHost(t)
	c, _ := a.client(a.open)
	p := showScreen(t, c, false)
	eventually(t, "the screen", p.is(ScreenOn))
	p.send(`{"type":"control","take":true}`)
	eventually(t, "control", func() bool { s := p.state().Screen; return s != nil && s.Holder != "" && s.Holder == s.Viewers[0].ID })
	var list []api.ScreenInputOne
	for i := range 200 {
		list = append(list, api.ScreenInputOne{Kind: "wheel", Y: float64(i%5 + 1)})
	}
	body, _ := json.Marshal(map[string]any{"type": "input", "inputs": list})
	p.in <- body
	p.send(`{"type":"input","inputs":[{"kind":"key","key":"KeyA","down":true},{"kind":"release"}]}`)
	eventually(t, "the input", func() bool { return len(system.Last().Inputs()) == 202 })
	if got := system.Last().Inputs(); got[0] != "wheel 0 1" || got[199] != "wheel 0 5" || got[200] != "key KeyA down" || got[201] != "release" {
		t.Errorf("%q", got[198:])
	}
	p.send(`{"type":"control"}`)
	eventually(t, "nobody has control", func() bool { return p.state().Screen.Holder == "" })

	system.AllowControl(false)
	system.Last().End(shared.ErrEnded)
	eventually(t, "the end", p.is(ScreenStopped))
	if s := p.state(); s.Code != api.ScreenGone || s.Message == "" {
		t.Errorf("%+v", s)
	}
	p.send(`{"type":"retry"}`)
	eventually(t, "the screen again", p.is(ScreenOn))
	p.send(`{"type":"control","take":true}`)
	eventually(t, "the reason", func() bool { p.mu.Lock(); defer p.mu.Unlock(); return len(p.notices) == 1 })
}

// fakeKeys is a desktop that hands over its keys at once.
type fakeKeys struct {
	mu      sync.Mutex
	taken   []bool
	changed func(bool)
}

func (k *fakeKeys) Take(take bool, changed func(bool)) {
	k.mu.Lock()
	k.taken, k.changed = append(k.taken, take), changed
	k.mu.Unlock()
	if take {
		changed(true)
	}
}

func (k *fakeKeys) got() []bool { k.mu.Lock(); defer k.mu.Unlock(); return slices.Clone(k.taken) }

func (p *page) toldKeys(want ...bool) func() bool {
	return func() bool { p.mu.Lock(); defer p.mu.Unlock(); return slices.Equal(p.keys, want) }
}

// The keys of the desktop have to come back also when there is no connection to the host, and with the window.
func TestScreenSystemKeys(t *testing.T) {
	a, _ := newScreenHost(t)
	n := newNetwork(a.open)
	c, _ := a.client(n.Open)
	keys := &fakeKeys{}
	p := showScreenWith(t, c, false, keys)
	eventually(t, "the screen", p.is(ScreenOn))
	n.set(false, true)
	eventually(t, "no connection", p.is(ScreenWaiting))
	p.send(`{"type":"keys","take":true}`)
	eventually(t, "the keys", p.toldKeys(true))
	keys.changed(false) // the desktop takes them back
	eventually(t, "the loss of the keys", p.toldKeys(true, false))
	p.send(`{"type":"keys","take":false}`)
	p.send(`{"type":"keys","take":true}`)
	eventually(t, "the keys again", p.toldKeys(true, false, true))
	p.Close()
	<-p.served
	if got := keys.got(); !slices.Equal(got, []bool{true, false, true, false}) {
		t.Errorf("the desktop was asked %v", got)
	}

	// Without a way to get them.
	p = showScreen(t, c, false)
	p.send(`{"type":"keys","take":false}`)
	p.send(`{"type":"keys","take":true}`)
	eventually(t, "the answer", p.toldKeys(false))
}

func TestScreenPointersOfOthers(t *testing.T) {
	a, _ := newScreenHost(t)
	one, _ := a.client(a.open)
	two, _ := a.client(a.open)
	first, second := showScreen(t, one, false), showScreen(t, two, false)
	eventually(t, "both watch", func() bool {
		s := first.state().Screen
		return s != nil && len(s.Viewers) == 2 && second.state().Status == ScreenOn
	})
	first.send(`{"type":"pointer","x":0.5,"y":0.25}`)
	seen := func() []api.ScreenPointerOf { second.mu.Lock(); defer second.mu.Unlock(); return second.pointers }
	eventually(t, "the pointer", func() bool { l := seen(); return len(l) == 1 && l[0].X == 0.5 && l[0].Y == 0.25 })
	first.Close()
	eventually(t, "it is gone", func() bool { return len(seen()) == 0 })
}

func TestScreenRefusedByHost(t *testing.T) {
	a, system := newScreenHost(t)
	system.Set(func(s *shared.Status) { s.SetUp = false })
	c, _ := a.client(a.open)
	p := showScreen(t, c, false)
	eventually(t, "the reason", p.is(ScreenStopped))
	if s := p.state(); s.Code != api.ScreenNotSetUp || !strings.Contains(s.Message, "Settings") {
		t.Errorf("%+v", s)
	}
	system.Set(func(s *shared.Status) { s.SetUp = true })
	p.send(`{"type":"retry"}`)
	eventually(t, "the screen", p.is(ScreenOn))
}

// A host that is too old, or on a system without this, still has its terminals.
func TestScreenOfOldHost(t *testing.T) {
	a := newApp(t)
	c, _ := a.client(a.open)
	eventually(t, "online", isOnline(c))
	p := showScreen(t, c, false)
	eventually(t, "the reason", p.is(ScreenStopped))
	want := "FoxTerm on Desktop is too old for this."
	if runtime.GOOS != "linux" {
		want = "FoxTerm on Desktop cannot share its screen. For now, this only works on Linux."
	}
	if s := p.state(); s.Message != want {
		t.Errorf("%+v", s)
	}
	if !isOnline(c)() {
		t.Error("the connection for terminals has ended")
	}
	for os, want := range map[string]string{"": "too old", "linux": "too old", "windows": "only works on Linux", "darwin": "only works on Linux"} {
		if err := (&screenViewer{client: c}).unable(os); !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", os, err)
		}
	}
}

func TestScreenConnectsAgain(t *testing.T) {
	a, system := newScreenHost(t)
	n := newNetwork(a.open)
	c, _ := a.client(n.Open)
	p := showScreen(t, c, false)
	eventually(t, "the screen", p.is(ScreenOn))
	n.set(false, true)
	eventually(t, "the reason", func() bool { s := p.state(); return s.Status == ScreenWaiting && s.Message != "" })
	eventually(t, "nothing is captured", func() bool { return system.Active() == 0 })
	n.set(false, false)
	c.Retry()
	eventually(t, "the screen again", p.is(ScreenOn))
	system.Last().Send(screentest.Test(9, true))
	eventually(t, "a picture", func() bool { return p.count() > 0 })
}

// A second window for the same computer takes over, and Close ends the last one.
func TestScreenWindows(t *testing.T) {
	a, _ := newScreenHost(t)
	c, _ := a.client(a.open)
	first := showScreen(t, c, false)
	eventually(t, "the screen", first.is(ScreenOn))
	second := showScreen(t, c, false)
	select {
	case <-first.served:
	case <-time.After(10 * time.Second):
		t.Fatal("the first window is still served")
	}
	eventually(t, "the screen", second.is(ScreenOn))
	c.Close()
	select {
	case <-second.served:
	case <-time.After(10 * time.Second):
		t.Fatal("the second window is still served")
	}
}

// A page that draws nothing, or that nobody sees, gets no more than a few pictures. It goes on later.
func TestScreenPageIsBehind(t *testing.T) {
	a, system := newScreenHost(t)
	c, _ := a.client(a.open)
	p := showScreen(t, c, false)
	eventually(t, "the screen", p.is(ScreenOn))
	p.send(`{"type":"visible","visible":false}`)
	time.Sleep(50 * time.Millisecond)
	capture := system.Last()
	sent := 0
	send := func(n int) {
		for range n {
			for !capture.Send(screentest.Test(60_000, sent%10 == 0)) {
				time.Sleep(time.Millisecond)
			}
			sent++
			time.Sleep(2 * time.Millisecond)
		}
	}
	send(400)
	before := p.count()
	if before > 150 { // 4 MiB can be on their way, and what waits on the host
		t.Error(before, "of", sent, "pictures arrived at a window that nobody sees")
	}
	if p.state().Status != ScreenOn {
		t.Error("it is not watched anymore")
	}
	p.send(`{"type":"visible","visible":true}`)
	send(60)
	eventually(t, "more pictures", func() bool { return p.count() > before+20 })
}

// Typing in a terminal does not wait behind the pictures.
func TestTypingIsFastWithScreen(t *testing.T) {
	a, system := newScreenHost(t)
	a.useFakeShell()
	project, err := a.manager.CreateProject("work", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	info, err := a.manager.Start(session.StartOptions{ProjectID: project.ID, Kind: session.Shell})
	if err != nil {
		t.Fatal(err)
	}
	c, s := a.client(a.open)
	eventually(t, "online", isOnline(c))
	id := "h1:" + info.ID
	shown, err := c.Attach(id)
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "the prompt", func() bool { return len(s.text(shown.Viewer)) > 0 })
	keys := func() time.Duration {
		var took []time.Duration
		for range 200 {
			before, start := len(s.text(shown.Viewer)), time.Now()
			if err := c.Input(id, shown.Viewer, "x", ""); err != nil {
				t.Fatal(err)
			}
			for len(s.text(shown.Viewer)) == before {
				if time.Since(start) > 5*time.Second {
					t.Fatal("a key was not shown")
				}
				time.Sleep(100 * time.Microsecond)
			}
			took = append(took, time.Since(start))
			time.Sleep(5 * time.Millisecond)
		}
		slices.Sort(took)
		return took[190]
	}
	alone := keys()
	p := showScreen(t, c, false)
	eventually(t, "the screen", p.is(ScreenOn))
	stop := make(chan struct{})
	var sending sync.WaitGroup
	sending.Go(func() {
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			case <-time.After(33 * time.Millisecond):
				system.Last().Send(screentest.Test(35_000, i%60 == 0)) // 8 Mbit a second
			}
		}
	})
	with := keys()
	close(stop)
	sending.Wait()
	t.Logf("95%% of the keys: %v without and %v with a screen, %d pictures", alone, with, p.count())
	if with > alone+30*time.Millisecond {
		t.Error("typing is slower with a screen")
	}
	if p.count() < 20 {
		t.Error("only", p.count(), "pictures")
	}
}

// The connection for the screen is one of its own.
func TestScreenHasItsOwnConnection(t *testing.T) {
	a, _ := newScreenHost(t)
	var mu sync.Mutex
	own := 0
	var block error
	c, _ := a.client(func(ctx context.Context, address string) (net.Conn, error) {
		mu.Lock()
		defer mu.Unlock()
		if ctx.Value(purpose{}) != nil {
			if own++; block != nil {
				return nil, block
			}
		}
		return a.open(ctx, address)
	})
	block = errors.New("no")
	p := showScreen(t, c, false)
	eventually(t, "waits", p.is(ScreenWaiting))
	mu.Lock()
	block = nil
	mu.Unlock()
	eventually(t, "the screen", p.is(ScreenOn))
	mu.Lock()
	defer mu.Unlock()
	if own < 2 {
		t.Error(own, "connections")
	}
}
