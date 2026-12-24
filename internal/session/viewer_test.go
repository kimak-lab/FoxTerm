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
