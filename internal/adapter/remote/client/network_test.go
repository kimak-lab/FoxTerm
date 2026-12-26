package client

import (
	"context"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"charm.land/cvt"

	"foxterm/internal/domain/session"
	"foxterm/internal/fakecli"
	"foxterm/internal/usecase/sessions"
)

// network passes bytes on between a client and a host, until it is told not to.
type network struct {
	open Open
	mu   sync.Mutex
	held *sync.Cond
	hold bool
	cut  bool
	ends []net.Conn
	// delay is how long each part takes, if it is set.
	delay func() time.Duration
}

func newNetwork(open Open) *network {
	n := &network{open: open}
	n.held = sync.NewCond(&n.mu)
	return n
}

func (n *network) Open(ctx context.Context, address, command string) (net.Conn, string, error) {
	n.mu.Lock()
	cut := n.cut
	n.mu.Unlock()
	if cut {
		return nil, "", &Error{Message: "no route to host"}
	}
	server, command, err := n.open(ctx, address, command)
	if err != nil {
		return nil, "", err
	}
	client, inner := net.Pipe()
	n.mu.Lock()
	n.ends = append(n.ends, server, inner)
	n.mu.Unlock()
	go n.pass(server, inner)
	go n.pass(inner, server)
	return client, command, nil
}

// pass keeps what is held, and delivers it later even if the sender is gone by then, as TCP does.
func (n *network) pass(to, from net.Conn) {
	type part struct {
		data    []byte
		arrives time.Time
	}
	queue := make(chan part, 1<<16)
	go func() {
		defer close(queue)
		for {
			buffer := make([]byte, 32<<10)
			k, err := from.Read(buffer)
			if k > 0 {
				p := part{buffer[:k], time.Now()}
				if n.delay != nil {
					p.arrives = p.arrives.Add(n.delay())
				}
				queue <- p
			}
			if err != nil {
				return
			}
		}
	}()
	for p := range queue {
		time.Sleep(time.Until(p.arrives))
		n.mu.Lock()
		for n.hold {
			n.held.Wait()
		}
		n.mu.Unlock()
		if _, err := to.Write(p.data); err != nil {
			break
		}
	}
	to.Close()
	_, _ = io.Copy(io.Discard, from)
}

func (n *network) set(hold, cut bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.hold, n.cut = hold, cut
	n.held.Broadcast()
	if cut {
		for _, c := range n.ends {
			c.Close()
		}
		n.ends = nil
	}
}

// The defaults keep the test short. TEST_OUTAGES sets how many there are, and TEST_OUTAGE how long
// each one takes, for example 60s.
func outages(t *testing.T) (count int, length time.Duration) {
	t.Helper()
	// Longer than the time after which the host refuses what was typed.
	count, length = 20, 6*time.Second
	var err error
	if s := os.Getenv("TEST_OUTAGES"); s != "" {
		if count, err = strconv.Atoi(s); err != nil {
			t.Fatal(err)
		}
	}
	if s := os.Getenv("TEST_OUTAGE"); s != "" {
		if length, err = time.ParseDuration(s); err != nil {
			t.Fatal(err)
		}
	}
	return count, length
}

// The network is gone for a while, in which the user goes on typing. For half of the clients the
// connection is closed, and for the others everything arrives late. Nothing of what was typed may
// reach the program, and afterwards the screens are the same.
func TestNothingIsTypedLate(t *testing.T) {
	clients, length := outages(t)
	apps := []*app{newApp(t), newApp(t)} // a host takes fewer connections than that
	for _, a := range apps {
		a.useFakeShell()
		if _, err := a.manager.CreateProject("work", t.TempDir()); err != nil {
			t.Fatal(err)
		}
	}
	var all sync.WaitGroup
	for i := range clients {
		all.Go(func() {
			a := apps[i%len(apps)]
			info, err := a.manager.Start(session.StartOptions{ProjectID: a.manager.Projects()[0].ID, Kind: session.Shell, Name: fmt.Sprint("sh", i)})
			if err != nil {
				t.Error(err)
				return
			}
			n := newNetwork(a.open)
			c, s := a.client(n.Open)
			wait := func(what string, ok func() bool) bool {
				for deadline := time.Now().Add(40 * time.Second); !ok(); time.Sleep(50 * time.Millisecond) {
					if time.Now().After(deadline) {
						t.Errorf("client %d: did not happen: %s; the client is %s, %s", i, what, c.State().Status, s.arrived())
						return false
					}
				}
				return true
			}
			id := "h1:" + info.ID
			if !wait("online", isOnline(c)) || !wait("the terminal", func() bool { return len(c.Projects()) == 1 }) {
				return
			}
			shown, err := c.Attach(id)
			if err != nil {
				t.Error(err)
				return
			}
			say := func(word string) func() bool {
				return func() bool {
					return c.Input(id, shown.Viewer, "echo "+word[:2]+"''"+word[2:]+"\r", "") == nil
				}
			}
			shows := func(word string) func() bool { return func() bool { return s.has(shown.Viewer, word) } }
			if !wait("the prompt", shows(fakecli.Prompt)) {
				return
			}
			word := fmt.Sprint("start", i, "x")
			if !wait("typing", say(word)) || !wait("the output", shows(word)) {
				return
			}
			cut := (i/len(apps))%2 == 0
			n.set(!cut, cut)
			late := fmt.Sprint("late", i, "x")
			for range 3 {
				go say(late)()
				time.Sleep(50 * time.Millisecond)
			}
			time.Sleep(length)
			n.set(false, false)
			word = fmt.Sprint("after", i, "x")
			if !wait("typing again", say(word)) || !wait("the output", shows(word)) {
				return
			}
			if text := hostScreen(t, a, info.ID); strings.Contains(text, late) {
				t.Errorf("client %d typed late", i)
			}
			wait("the same screen", func() bool {
				return draw(s.text(shown.Viewer), shown.Cols, shown.Rows) == draw(hostScreen(t, a, info.ID), shown.Cols, shown.Rows)
			})
		})
	}
	all.Wait()
}

// arrives waits for more than want bytes of output. How fast a terminal passes output on differs a lot
// between computers, so this only fails once hardly anything arrives anymore.
func arrives(t *testing.T, want int, received func() int) {
	t.Helper()
	const least, within = 64 << 10, 20 * time.Second
	start := time.Now()
	for n, since := 0, start; ; time.Sleep(10 * time.Millisecond) {
		now := received()
		if now > want {
			return
		}
		if now >= n+least {
			n, since = now, time.Now()
		} else if time.Since(since) > within {
			t.Fatalf("the output stopped after %d of %d bytes in %v", now, want, time.Since(start))
		}
	}
}

func hostScreen(t *testing.T, a *app, id string) string {
	v, err := a.manager.Watch(id, sessions.WatchOptions{History: 2000})
	if err != nil {
		t.Error(err)
		return ""
	}
	defer v.Close()
	u, err := v.Next(t.Context())
	if err != nil {
		t.Error(err)
		return ""
	}
	return u.Screen.Data
}

// draw returns what a terminal shows after some output.
func draw(output string, cols, rows int) string {
	e := cvt.NewEmulator(cols, rows)
	defer e.Close()
	go io.Copy(io.Discard, e) // answers to the program
	_, _ = io.WriteString(e, output)
	return e.String()
}

// A network with a round trip of 200 ms that loses 2% of the packets, each of which is sent again after
// a while. A lot of output is stopped in time, and then the screens are the same.
func TestSlowNetwork(t *testing.T) {
	a := newApp(t)
	a.useFakeShell()
	n := newNetwork(a.open)
	n.delay = func() time.Duration {
		if rand.IntN(100) < 2 {
			return 400 * time.Millisecond
		}
		return 100 * time.Millisecond
	}
	p, err := a.manager.CreateProject("work", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	info, err := a.manager.Start(session.StartOptions{ProjectID: p.ID, Kind: session.Shell})
	if err != nil {
		t.Fatal(err)
	}
	c, s := a.client(n.Open)
	eventually(t, "online", isOnline(c))
	id := "h1:" + info.ID
	shown, err := c.Attach(id)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if t.Failed() {
			t.Log(s.arrived())
		}
	})
	eventually(t, "the prompt", func() bool { return s.has(shown.Viewer, fakecli.Prompt) })
	if err := c.Input(id, shown.Viewer, fakecli.Flood, ""); err != nil {
		t.Fatal(err)
	}
	arrives(t, 2<<20, s.received)
	start := time.Now()
	if err := c.Input(id, shown.Viewer, "\x03", ""); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Error("typing took", took)
	}
	if err := c.Input(id, shown.Viewer, "echo do''ne\r", ""); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the program goes on", func() bool { return strings.Contains(hostScreen(t, a, info.ID), "done") })
	var here, there string
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("the screen of the client:\n%s\nof the host:\n%s", here, there)
		}
	})
	eventually(t, "the same screen", func() bool {
		here, there = draw(s.text(shown.Viewer), shown.Cols, shown.Rows), draw(hostScreen(t, a, info.ID), shown.Cols, shown.Rows)
		return strings.Contains(here, "done") && here == there
	})
	if len(s.bad) > 0 {
		t.Error("output was out of order", s.bad)
	}
}

// How long a key takes to the program and back, without the time of the network. The goal is 30 ms for
// 95 of 100 keys. The test allows more, because other tests can run at the same time.
func TestTypingIsFast(t *testing.T) {
	a := newApp(t)
	p, err := a.manager.CreateProject("work", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	info, err := a.manager.Start(session.StartOptions{ProjectID: p.ID, Kind: session.Shell})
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
	time.Sleep(300 * time.Millisecond)
	var took []time.Duration
	for range 200 {
		before := len(s.text(shown.Viewer))
		start := time.Now()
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
	}
	slices.Sort(took)
	t.Logf("50%%: %v, 95%%: %v, 100%%: %v", took[100], took[190], took[199])
	if took[190] > 200*time.Millisecond {
		t.Error("typing is slow")
	}
}
