package host

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"foxterm/internal/usecase/guests"
	"foxterm/protocol/api"
)

// fakeRelay hands out one end of each connection.
type fakeRelay struct {
	mu    sync.Mutex
	paths []string
	conns chan net.Conn
	fail  atomic.Bool
}

func (f *fakeRelay) dial(_ context.Context, p guests.Place, path, join string) (net.Conn, error) {
	f.mu.Lock()
	f.paths = append(f.paths, p.Org+" "+path+" "+join)
	f.mu.Unlock()
	if f.fail.Load() {
		return nil, errors.New("no relay")
	}
	a, b := net.Pipe()
	f.conns <- b
	return a, nil
}

func closed(c net.Conn, limit time.Duration) bool {
	_ = c.SetReadDeadline(time.Now().Add(limit))
	b := make([]byte, 100)
	for {
		if _, err := c.Read(b); err != nil {
			e, ok := errors.AsType[net.Error](err)
			return !ok || !e.Timeout()
		}
	}
}

func drain(c net.Conn) { _, _ = io.Copy(io.Discard, c) }

func TestRelays(t *testing.T) {
	old := relayRetry
	relayRetry = []time.Duration{20 * time.Millisecond}
	defer func() { relayRetry = old }()
	f := &fakeRelay{conns: make(chan net.Conn, 200)}
	served := make(chan net.Conn, 200)
	r := NewRelays(RelaysConfig{Dial: f.dial, OnChange: func() {}, Serve: func(_ context.Context, c net.Conn, _ guests.Place) { served <- c; _, _ = c.Read(make([]byte, 1)) }})
	defer r.Close()
	time.Sleep(50 * time.Millisecond)
	if len(f.paths) != 0 {
		t.Fatal("it calls out before anything is turned on", f.paths)
	}
	a := guests.Place{Account: "x", Org: "a"}
	r.Set([]guests.Place{a})
	r.Set([]guests.Place{a}) // no second one
	control := <-f.conns
	go drain(control) // its beats
	if _, err := control.Write([]byte("\nCODE\n" + strings.Repeat("x", maxCode+1) + "\n")); err != nil {
		t.Fatal(err)
	}
	client := <-f.conns
	<-served
	f.mu.Lock()
	if got := strings.Join(f.paths, ","); got != "a "+api.PathRelayHost+" ,a "+api.PathRelayJoin+" CODE" {
		t.Error(got)
	}
	f.mu.Unlock()
	if s := r.State(); len(s) != 1 || !s[0].Online {
		t.Errorf("%+v", s)
	}
	// Turning it off ends the clients too.
	start := time.Now()
	r.Set(nil)
	if !closed(client, time.Second) || time.Since(start) > time.Second {
		t.Error("a client stays")
	}
	if len(r.State()) != 0 {
		t.Error(r.State())
	}

	f.fail.Store(true)
	r.Set([]guests.Place{a})
	eventually(t, "the problem", func() bool { s := r.State(); return !s[0].Online && s[0].Problem == "no relay" })
	f.fail.Store(false)
	// A relay that sends more codes than anybody could need.
	control = <-f.conns
	go drain(control)
	for range 3 * maxJoining {
		if _, err := control.Write([]byte("C\n")); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(100 * time.Millisecond)
	if n := len(served); n != maxJoining {
		t.Error(n, "connections")
	}
	// A line that never ends.
	go func() { _, _ = control.Write([]byte(strings.Repeat("y", 1000))) }()
	eventually(t, "it is ended", func() bool { return !r.State()[0].Online || len(f.conns) > maxJoining })
}
