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
