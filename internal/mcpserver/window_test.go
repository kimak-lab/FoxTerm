package mcpserver

import (
	"strings"
	"sync"
	"testing"

	"foxterm/internal/session"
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
	id := h.manager.List()[0].ID
	out := &shown{text: map[string]string{}}
	w := session.NewWindow(h.manager, out.add)
	attach := func() string {
		t.Helper()
		a, err := w.Attach(id)
		if err != nil || a.Viewer == "" || a.Seq != 1 || a.Cols == 0 || !strings.Contains(a.Data, "FAKE") {
			t.Fatalf("%+v %v", a, err)
		}
		return a.Viewer
	}
	old := attach()
	current := attach()
	w.Detach(old)
	if err := h.manager.Input(id, "hello\r"); err != nil {
		t.Fatal(err)
	}
	h.eventually("output for the new viewer", func() bool { return out.has(current, "hello") })
	if out.has(old, "hello") {
		t.Error("a detached viewer got output")
	}
	w.Detach(current)
	w.Detach(current)
}
