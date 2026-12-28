package editorgate

import (
	"context"
	"errors"
	"io"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/wire"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/editor"
)

type fakeLink struct {
	done    chan struct{}
	once    sync.Once
	stopped bool
}

func (l *fakeLink) Open(context.Context, api.EditorOpenArgs) (wire.HalfCloser, error) {
	near, far := wire.Duplex()
	go func() {
		p := wire.NewParts(far)
		_ = p.Write(wire.PartOutput, []byte("hello"))
		_ = p.Write(wire.PartExit, []byte{4})
		_ = far.CloseWrite()
		_, _ = io.Copy(io.Discard, far)
	}()
	return near, nil
}
func (l *fakeLink) Done() <-chan struct{} { return l.done }
func (l *fakeLink) Stopped() bool         { return l.stopped }
func (l *fakeLink) Close()                { l.once.Do(func() { close(l.done) }) }

type fixture struct {
	t      *testing.T
	g      *Gate
	socket string

	mu        sync.Mutex
	origin    editor.Origin
	originErr error
	links     []*fakeLink
	again     []bool
	connect   error
	log       []string
	computers []string
}

func newFixture(t *testing.T) *fixture {
	f := &fixture{t: t, socket: filepath.Join(t.TempDir(), "s"), origin: editor.Origin{Editor: editor.VSCode, PID: 10, Started: time.Unix(1, 0)}}
	g, err := New(Config{
		Listen: func() (net.Listener, error) { return net.Listen("unix", f.socket) },
		Origin: func(net.Conn) (editor.Origin, string, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.origin, "ssh < code", f.originErr
		},
		Connect: func(_ context.Context, _ string, _ editor.ID, again bool) (Link, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.again = append(f.again, again)
			if f.connect != nil {
				return nil, f.connect
			}
			l := &fakeLink{done: make(chan struct{})}
			f.links = append(f.links, l)
			return l, nil
		},
		Settings: func(computers []string, hostKey string) error { f.computers = computers; return nil },
		Name:     func(c string) string { return "Name of " + c },
		Log: func(e access.Event) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.log = append(f.log, e.Result)
		},
		OnChange: func() {},
	})
	if err != nil {
		t.Fatal(err)
	}
	f.g = g
	t.Cleanup(g.Close)
	return f
}

// from sets which editor the next connections come from.
func (f *fixture) from(pid int, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.origin.PID, f.originErr = pid, err
}

// dial connects as ssh does. The error is the one of the login.
func (f *fixture) dial(computer string) (*ssh.Client, error) {
	c, err := net.Dial("unix", f.socket)
	if err != nil {
		return nil, err
	}
	f.t.Cleanup(func() { c.Close() })
	_, _ = io.WriteString(c, computer+"\n")
	conn, channels, requests, err := ssh.NewClientConn(c, "x", &ssh.ClientConfig{User: "x", HostKeyCallback: ssh.InsecureIgnoreHostKey()})
	if err != nil {
		return nil, err
	}
	return ssh.NewClient(conn, channels, requests), nil
}

func (f *fixture) allow(computer string) {
	f.t.Helper()
	if _, err := f.g.Allow(computer, editor.VSCode); err != nil {
		f.t.Fatal(err)
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("never: ", what)
		}
	}
}

func (f *fixture) closed() bool { _, err := net.Dial("unix", f.socket); return err != nil }

func TestOneClickOneEditor(t *testing.T) {
	f := newFixture(t)
	if _, err := f.g.Allow("a", editor.VSCode); err == nil {
		t.Error("allowed for a computer that is off")
	}
	if err := f.g.SetComputers([]string{"a"}); err != nil || len(f.computers) != 1 {
		t.Fatal(err, f.computers)
	}
	if !f.closed() {
		t.Error("there is a socket before a click")
	}
	f.allow("a")
	first, err := f.dial("a")
	if err != nil {
		t.Fatal(err)
	}
	s, err := first.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.Output("x")
	var exit *ssh.ExitError
	if string(out) != "hello" || !errors.As(err, &exit) || exit.ExitStatus() != 4 {
		t.Errorf("%q %v", out, err)
	}
	if c := f.g.State().Connections; len(c) != 1 || c[0].Computer != "a" || c[0].Editor != "VS Code" {
		t.Errorf("%+v", c)
	}

	// The same editor may connect again, and others have to be allowed by the user.
	if _, err := f.dial("a"); err != nil {
		t.Error(err)
	}
	for _, ok := range []bool{false, true} {
		f.from(20, nil)
		answer := make(chan error, 1)
		go func() { _, err := f.dial("a"); answer <- err }()
		eventually(t, "question", func() bool { return len(f.g.State().Questions) == 1 })
		q := f.g.State().Questions[0]
		if q.Computer != "a" || q.Programs != "ssh < code" {
			t.Errorf("%+v", q)
		}
		f.g.Decide(q.ID, ok)
		if err := <-answer; (err == nil) != ok {
			t.Errorf("answer %v: %v", ok, err)
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if want := []bool{false, true, false}; len(f.again) != 3 || f.again[0] != want[0] || f.again[1] != want[1] || f.again[2] != want[2] {
		t.Error(f.again)
	}
}

func TestOtherEditorsAreRefused(t *testing.T) {
	f := newFixture(t)
	_ = f.g.SetComputers([]string{"a"})
	f.allow("a")
	f.from(10, editor.ErrFromAgent)
	if _, err := f.dial("a"); err == nil {
		t.Error("an agent got in")
	}
	f.from(10, nil)
	if _, err := f.dial("b"); err == nil {
		t.Error("a computer that is off")
	}
	eventually(t, "log", func() bool { f.mu.Lock(); defer f.mu.Unlock(); return len(f.log) == 2 })
	if !strings.Contains(f.log[0], "AI session") {
		t.Error(f.log)
	}
	// Neither has used up the click.
	if _, err := f.dial("a"); err != nil {
		t.Error(err)
	}
}

func TestStop(t *testing.T) {
	f := newFixture(t)
	_ = f.g.SetComputers([]string{"a"})
	f.allow("a")
	c, err := f.dial("a")
	if err != nil {
		t.Fatal(err)
	}
	f.g.Stop("a")
	if c.Wait() == nil || !f.closed() {
		t.Error("it goes on")
	}
	eventually(t, "nothing is connected", func() bool { return len(f.g.State().Connections) == 0 })

	// The same when the user of the other computer stops it, and when editors are turned off.
	f.allow("a")
	if c, err = f.dial("a"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "link", func() bool { f.mu.Lock(); defer f.mu.Unlock(); return len(f.links) == 2 })
	f.links[1].stopped = true
	f.links[1].Close()
	_ = c.Wait()
	eventually(t, "no socket", f.closed)

	f.allow("a")
	if c, err = f.dial("a"); err != nil {
		t.Fatal(err)
	}
	if err := f.g.SetComputers(nil); err != nil {
		t.Fatal(err)
	}
	_ = c.Wait()
	eventually(t, "no socket", f.closed)
}

func TestStoppedThereWhileAway(t *testing.T) {
	f := newFixture(t)
	_ = f.g.SetComputers([]string{"a"})
	f.connect = ErrStopped
	f.allow("a")
	if _, err := f.dial("a"); err == nil {
		t.Error("connected")
	}
	eventually(t, "no socket", f.closed)
}

func TestTooLate(t *testing.T) {
	click, answer, rest := clickTime, answerTime, restTime
	t.Cleanup(func() { clickTime, answerTime, restTime = click, answer, rest })
	clickTime, answerTime, restTime = 100*time.Millisecond, 100*time.Millisecond, 200*time.Millisecond
	f := newFixture(t)
	_ = f.g.SetComputers([]string{"a"})
	f.allow("a")
	eventually(t, "the click is too old", f.closed)

	f.allow("a")
	c, err := f.dial("a")
	if err != nil {
		t.Fatal(err)
	}
	f.from(20, nil)
	if _, err := f.dial("a"); err == nil {
		t.Error("let in without an answer")
	}
	time.Sleep(2 * restTime)
	if f.closed() {
		t.Error("closed while an editor is connected")
	}
	c.Close()
	eventually(t, "the editor was away too long", f.closed)

	undo, err := f.g.Allow("a", editor.VSCode)
	if err != nil {
		t.Fatal(err)
	}
	undo()
	if !f.closed() {
		t.Error("the click still counts")
	}
}

func TestOnlyLoopback(t *testing.T) {
	f := newFixture(t)
	_ = f.g.SetComputers([]string{"a"})
	f.allow("a")
	c, err := f.dial("a")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Dial("tcp", "192.168.1.1:80"); err == nil {
		t.Error("connected to the network")
	}
	if _, err := c.Listen("tcp", "127.0.0.1:0"); err == nil {
		t.Error("listens there")
	}
	if c, err := c.Dial("tcp", "127.0.0.1:80"); err != nil {
		t.Error(err)
	} else {
		c.Close()
	}
}
