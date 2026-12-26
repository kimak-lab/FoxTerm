package mcpserver

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"foxterm/internal/domain/session"
	"foxterm/internal/fakecli"
	"foxterm/internal/infra/agentcli"
	"foxterm/internal/infra/local"
	"foxterm/internal/usecase/sessions"
)

// shown collects the output that the window gets, by viewer.
type shown struct {
	mu   sync.Mutex
	text map[string]string
}

func (s *shown) add(o session.Output) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.text[o.Viewer] += string(o.Data)
}

func (s *shown) has(viewer, text string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Contains(s.text[viewer], text)
}

// The calls of the window run in parallel, so a terminal can be shown again before the call that
// hides it arrives.
func TestLateDetachKeepsNewViewer(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.want(`status: idle`, "start", args{"name": "a", "cwd": folder(t, "shop")})
	h.shows("shop/a", "FAKE")
	id := h.manager.List()[0].ID
	out := &shown{text: map[string]string{}}
	w := sessions.NewWindow(h.manager, out.add)
	attach := func() string {
		t.Helper()
		a, err := w.Attach(id)
		if err != nil || a.Viewer == "" || a.Seq != 1 || a.Cols == 0 || !strings.Contains(string(a.Data), "FAKE") {
			t.Fatalf("%+v %v", a, err)
		}
		return a.Viewer
	}
	old := attach()
	current := attach()
	w.Detach(old)
	if err := h.manager.Input(id, "hello\r", ""); err != nil {
		t.Fatal(err)
	}
	h.eventually("output for the new viewer", func() bool { return out.has(current, "hello") })
	if out.has(old, "hello") {
		t.Error("a detached viewer got output")
	}
	w.Detach(current)
	w.Detach(current)
}

func TestOnlyTheControllerResizes(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("there is no stty to ask for the size")
	}
	changes := make(chan struct{}, 100)
	m, err := sessions.NewManager(sessions.Config{
		Ports:    local.Ports(agentcli.Config{Env: append(os.Environ(), "SHELL=/bin/bash", fakecli.FastExit)}),
		OnChange: func() { changes <- struct{}{} },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Shutdown)
	h := &harness{t: t, manager: m}
	p, err := h.manager.CreateProject("shop", folder(t, "shop"))
	if err != nil {
		t.Fatal(err)
	}
	i, err := h.manager.Start(session.StartOptions{ProjectID: p.ID, Kind: session.Shell})
	if err != nil {
		t.Fatal(err)
	}
	watch := func(o sessions.WatchOptions) *sessions.Viewer {
		t.Helper()
		v, err := h.manager.Watch(i.ID, o)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	window, first, second := watch(sessions.WatchOptions{Local: true}), watch(sessions.WatchOptions{}), watch(sessions.WatchOptions{})
	resize := func(v *sessions.Viewer, cols, rows int, want bool) {
		t.Helper()
		if ok, err := h.manager.Resize(i.ID, v.ID(), cols, rows); err != nil || ok != want {
			t.Fatalf("resized %v %v, want %v", ok, err, want)
		}
	}
	// size checks the size that the program sees.
	asked := 0
	size := func(cols, rows int) {
		t.Helper()
		asked++
		want := fmt.Sprintf("%d=%d %d.", asked, rows, cols)
		if err := h.manager.Input(i.ID, fmt.Sprintf("echo %d=$(stty size).\r", asked), ""); err != nil {
			t.Fatal(err)
		}
		h.eventually(want, func() bool {
			v := watch(sessions.WatchOptions{})
			defer v.Close()
			u, err := v.Next(t.Context())
			return err == nil && strings.Contains(u.Screen.Data, want) && u.Screen.Cols == cols && u.Screen.Rows == rows
		})
	}
	controller := func(want string) {
		t.Helper()
		select {
		case <-changes:
		case <-time.After(5 * time.Second):
			t.Error("the window was not told")
		}
		if got := h.manager.Projects()[0].Terminals[0].Controller; got != want {
			t.Fatalf("%q has control, want %q", got, want)
		}
	}

	resize(first, 60, 20, false)
	resize(window, 90, 30, true)
	size(90, 30)
	for len(changes) > 0 {
		<-changes
	}
	if err := h.manager.TakeControl(i.ID, first.ID()); err != nil {
		t.Fatal(err)
	}
	controller(first.ID())
	resize(window, 100, 40, false)
	resize(second, 100, 40, false)
	resize(first, 60, 20, true)
	size(60, 20)

	// The window can always take control back, also with a viewer that is new.
	for len(changes) > 0 {
		<-changes
	}
	window.Close()
	window = watch(sessions.WatchOptions{Local: true})
	if err := h.manager.TakeControl(i.ID, window.ID()); err != nil {
		t.Fatal(err)
	}
	controller("")
	resize(first, 61, 21, false)
	resize(window, 90, 30, true)

	// Control does not stay with a viewer that is gone.
	if err := h.manager.TakeControl(i.ID, second.ID()); err != nil {
		t.Fatal(err)
	}
	controller(second.ID())
	second.Close()
	controller("")
	resize(window, 91, 31, true)
	size(91, 31)
	if err := h.manager.TakeControl(i.ID, second.ID()); err == nil {
		t.Error("a closed viewer took control")
	}
	if _, err := h.manager.Resize(i.ID, second.ID(), 50, 10); err == nil {
		t.Error("a closed viewer changed the size")
	}
}
