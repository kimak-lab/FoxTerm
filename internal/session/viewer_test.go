package session

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"foxterm/internal/pty"
)

// next returns the next update of a viewer, which must arrive soon.
func next(t *testing.T, v *Viewer) Update {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	u, err := v.Next(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// nothing checks that a viewer has no update.
func nothing(t *testing.T, v *Viewer) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*flushDelay)
	defer cancel()
	if u, err := v.Next(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("unexpected update %+v %v", u, err)
	}
}

func TestViewerUpdates(t *testing.T) {
	term := newTerminal(20, 5)
	term.write([]byte("before"))
	v := term.watch(WatchOptions{History: AllHistory})
	term.write([]byte("!"))
	first := next(t, v)
	if first.Seq != 1 || first.Screen == nil || !strings.Contains(first.Screen.Data, "before!") {
		t.Fatalf("%+v", first)
	}
	nothing(t, v)
	term.write([]byte("a"))
	term.write([]byte("b"))
	if u := next(t, v); string(u.Output) != "ab" || u.Seq != 2 || u.Screen != nil {
		t.Fatalf("%+v", u)
	}

	term.write([]byte("last"))
	term.end()
	if u := next(t, v); string(u.Output) != "last" {
		t.Fatalf("%+v", u)
	}
	if _, err := v.Next(t.Context()); err != io.EOF {
		t.Fatal(err)
	}
	// An ended terminal can still be shown.
	late := term.watch(WatchOptions{})
	if u := next(t, late); !strings.Contains(u.Screen.Data, "before!ablast") {
		t.Fatalf("%+v", u)
	}
	if _, err := late.Next(t.Context()); err != io.EOF {
		t.Fatal(err)
	}
}

func TestViewersAreIndependent(t *testing.T) {
	term := newTerminal(80, 24)
	a, b := term.watch(WatchOptions{}), term.watch(WatchOptions{})
	next(t, a)
	next(t, b)
	go func() {
		for i := range 2000 {
			term.write(fmt.Appendf(nil, "line %d\r\n", i))
		}
		term.write([]byte("done"))
	}()
	read := func(v *Viewer, got chan<- []byte) {
		var all []byte
		for !bytes.HasSuffix(all, []byte("done")) {
			u, err := v.Next(t.Context())
			if err != nil {
				break
			}
			all = append(all, u.Output...)
		}
		got <- all
	}
	gotA, gotB := make(chan []byte, 1), make(chan []byte, 1)
	go read(a, gotA)
	go read(b, gotB)
	first, second := <-gotA, <-gotB
	if !bytes.Equal(first, second) || !bytes.HasPrefix(first, []byte("line 0\r\nline 1\r\n")) || !bytes.HasSuffix(first, []byte("line 1999\r\ndone")) {
		t.Fatalf("the viewers got %d and %d bytes", len(first), len(second))
	}

	a.Close()
	if _, err := a.Next(t.Context()); err != io.EOF {
		t.Fatal(err)
	}
	term.write([]byte("more"))
	if u := next(t, b); string(u.Output) != "more" {
		t.Fatalf("%+v", u)
	}
	b.Close()
	if len(term.viewers) != 0 {
		t.Fatal("a closed viewer is kept")
	}
}

func TestViewerHistory(t *testing.T) {
	term := newTerminal(20, 3)
	for i := range 10 {
		term.write(fmt.Appendf(nil, "line%d\r\n", i))
	}
	for history, want := range map[int]string{0: "line8", 2: "line6", 100: "line0", AllHistory: "line0"} {
		v := term.watch(WatchOptions{History: history})
		if got, _, _ := strings.Cut(next(t, v).Screen.Data, "\x1b"); got != want {
			t.Errorf("history %d starts with %q, want %q", history, got, want)
		}
		v.Close()
	}
}

// A viewer that stops reading must cost little memory and hold up nothing. Nothing depends on how
// long it stops, only on how much output there is meanwhile.
func TestSlowViewer(t *testing.T) {
	t.Parallel()
	const total = 5 * defaultBuffer
	term := newTerminal(80, 24)
	slow := term.watch(WatchOptions{History: AllHistory})
	next(t, slow)
	fast := term.watch(WatchOptions{Buffer: NoLimit})
	next(t, fast)

	got := make(chan int, 1)
	go func() {
		n := 0
		for n < total {
			u, err := fast.Next(t.Context())
			if err != nil {
				break
			}
			n += len(u.Output)
		}
		got <- n
	}()
	chunk := []byte(strings.Repeat("\x1b[32mok\x1b[m some output of a build that does not end\r\n", 600))
	largest := 0
	for written := 0; written < total; {
		p := chunk[:min(len(chunk), total-written)]
		term.write(p)
		written += len(p)
		largest = max(largest, slow.size)
	}
	if n := <-got; n != total {
		t.Errorf("the other viewer got %d bytes", n)
	}
	if largest > defaultBuffer {
		t.Errorf("%d bytes were kept for the slow viewer", largest)
	}

	u := next(t, slow)
	if u.Screen == nil || len(u.Screen.Data) > 10_000 {
		t.Fatalf("want a screen without the lines above it, got %+v", u)
	}
	copied := newTerminal(u.Screen.Cols, u.Screen.Rows)
	copied.write([]byte(u.Screen.Data))
	// From here on it gets the output again.
	term.write([]byte("\x1b[2;2Hnew"))
	copied.write(next(t, slow).Output)
	if got, want := contents(copied), contents(term); got != want {
		t.Errorf("\n got %s\nwant %s", got, want)
	}
}

func TestSlowViewerGetsEnd(t *testing.T) {
	term := newTerminal(20, 5)
	v := term.watch(WatchOptions{Buffer: 10})
	next(t, v)
	term.write([]byte("0123456789"))
	term.write([]byte("last"))
	term.end()
	if u := next(t, v); u.Screen == nil || !strings.Contains(u.Screen.Data, "last") {
		t.Fatalf("%+v", u)
	}
	if _, err := v.Next(t.Context()); err != io.EOF {
		t.Fatal(err)
	}
}

// Viewers can only draw the output if they know which size each part of it is meant for.
func TestSizesAreInOrder(t *testing.T) {
	term := newTerminal(20, 5)
	a, b := term.watch(WatchOptions{Local: true}), term.watch(WatchOptions{})
	copies := map[*Viewer]*terminal{}
	for _, v := range []*Viewer{a, b} {
		s := next(t, v).Screen
		copies[v] = newTerminal(s.Cols, s.Rows)
	}
	term.write([]byte(strings.Repeat("x", 30)))
	term.resize("", Size{Cols: 30, Rows: 6, By: a.ID()})
	term.resize("", Size{Cols: 40, Rows: 8, By: a.ID()}) // only the last of several sizes matters
	term.write([]byte("\r\n" + strings.Repeat("y", 35)))
	term.resize("", Size{Cols: 40, Rows: 8, By: a.ID()}) // no change
	term.resize("", Size{Cols: 25, Rows: 5, By: a.ID()})
	term.write([]byte("z"))

	want := contents(term) // this is one more update for both
	for v, copied := range copies {
		var steps []string
		for range 5 {
			switch u := next(t, v); {
			case u.Size != nil:
				steps = append(steps, fmt.Sprintf("%dx%d", u.Size.Cols, u.Size.Rows))
				copied.resize("", *u.Size)
				if u.Size.By != a.ID() {
					t.Errorf("set by %q", u.Size.By)
				}
			default:
				steps = append(steps, fmt.Sprint(len(u.Output)))
				copied.write(u.Output)
			}
		}
		if got := strings.Join(steps, " "); got != "30 40x8 37 25x5 9" {
			t.Errorf("got %s", got)
		}
		nothing(t, v)
		if got := contents(copied); got != want {
			t.Errorf("\n got %s\nwant %s", got, want)
		}
	}

	// A viewer that starts later has the size from the screen.
	if s := look(t, term); s.Cols != 25 || s.Rows != 5 {
		t.Errorf("%dx%d", s.Cols, s.Rows)
	}
}

// What one viewer does to look at a terminal must not change the size for the others.
func TestLookingDoesNotChangeTheSize(t *testing.T) {
	term := newTerminal(80, 24)
	// The app window has control, and another computer watches.
	window, far := term.watch(WatchOptions{Local: true}), term.watch(WatchOptions{})
	m := &Manager{sessions: []*session{{id: "a", project: &project{}, term: term, pty: &pty.PTY{}}}, cfg: Config{OnChange: func() {}}}
	for _, v := range []*Viewer{window, far} {
		next(t, v)
	}
	term.write([]byte(strings.Repeat("line\r\n", 100)))
	next(t, window)
	next(t, far)
	unchanged := func(after string) {
		t.Helper()
		nothing(t, window)
		nothing(t, far)
		term.mu.Lock()
		defer term.mu.Unlock()
		if term.cols != 80 || term.rows != 24 || term.controller != "" {
			t.Errorf("after %s the size is %dx%d, and %q has control", after, term.cols, term.rows, term.controller)
		}
	}

	// Scrolling up takes the lines above the screen, which only a new viewer gets.
	other := term.watch(WatchOptions{History: AllHistory})
	if u := next(t, other); u.Screen == nil || strings.Count(u.Screen.Data, "line") < 100 {
		t.Fatalf("%+v", u)
	}
	unchanged("watching")
	for _, viewer := range []*Viewer{far, other} {
		if ok, err := m.Resize("a", viewer.ID(), 100, 40); ok || err != nil {
			t.Error("a viewer without control changed the size", err)
		}
	}
	unchanged("a resize without control")
	other.Close()
	unchanged("releasing a viewer")
	far.Close()
	nothing(t, window)
	if s := look(t, term); s.Cols != 80 || s.Rows != 24 {
		t.Errorf("%dx%d", s.Cols, s.Rows)
	}
}

// Whoever had control gives it back without changing the size by itself. Only the app window can change it then.
func TestReleasingControl(t *testing.T) {
	term := newTerminal(80, 24)
	window, far := term.watch(WatchOptions{Local: true}), term.watch(WatchOptions{})
	m := &Manager{sessions: []*session{{id: "a", project: &project{}, term: term, pty: &pty.PTY{}}}, cfg: Config{OnChange: func() {}}}
	next(t, window)
	next(t, far)
	if err := m.TakeControl("a", far.ID()); err != nil {
		t.Fatal(err)
	}
	if ok, err := m.Resize("a", window.ID(), 100, 40); ok || err != nil {
		t.Error("the app window changed the size without control", err)
	}
	nothing(t, window)
	far.Close()
	nothing(t, window)
	if s := look(t, term); s.Cols != 80 || s.Rows != 24 || term.controlledBy() != "" {
		t.Errorf("%dx%d, control is with %q", s.Cols, s.Rows, term.controlledBy())
	}
}

func TestTyped(t *testing.T) {
	for data, want := range map[string]bool{
		"": false, "\x1b[I": false, "\x1b[O": false, "\x1b[<35;4;7M": false, "\x1b[<64;4;7M\x1b[<64;4;7M": false,
		"a": true, "\r": true, "\x03": true, "\x1b": true, "\x1b[A": true, "\x1b\r": true, "\x1b[Ix": true,
		pasteStart + pasteEnd: true,
	} {
		if Typed(data) != want {
			t.Errorf("%q: got %v", data, !want)
		}
	}
}
