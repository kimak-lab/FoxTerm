package client

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"foxterm/internal/adapter/control"
	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/host"
	"foxterm/internal/domain/access"
	shared "foxterm/internal/domain/screen"
	"foxterm/internal/domain/session"
	"foxterm/internal/fakecli"
	"foxterm/internal/infra/agentcli"
	"foxterm/internal/infra/clipfiles"
	localfiles "foxterm/internal/infra/files"
	"foxterm/internal/infra/hostkeys"
	localports "foxterm/internal/infra/local"
	"foxterm/internal/infra/socket"
	"foxterm/internal/infra/storage"
	"foxterm/internal/usecase/devices"
	"foxterm/internal/usecase/sessions"
)

// app is a host with fake CLIs.
type app struct {
	t       *testing.T
	manager *sessions.Manager
	access  *devices.Store
	server  *host.Server
	socket  string
	stop    func()
	// files are those of the host, and desk is what new clients get.
	files *clipfiles.System
	desk  *clipDesk
}

func startApp(t *testing.T, folder, store string) *app {
	return startAppScreen(t, folder, store, nil)
}

// startAppScreen has a screen that can be shared, unless it is nil.
func startAppScreen(t *testing.T, folder, store string, system shared.System) *app {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// Short, because the path of a socket is limited to about 104 bytes.
	dir, err := os.MkdirTemp("", "aci")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	a := &app{t: t, socket: filepath.Join(dir, "r")}
	if a.access, err = devices.Open(hostkeys.Vault(folder)); err != nil {
		t.Fatal(err)
	}
	a.manager, err = sessions.NewManager(sessions.Config{
		Ports:     localports.Ports(agentcli.Config{Hook: []string{exe, "hook"}, Socket: filepath.Join(dir, "s"), Env: append(os.Environ(), fakecli.FastExit, fakecli.Shell)}),
		Options:   session.Options{Claude: exe, Codex: exe, Shell: testShell},
		Store:     storage.At(store),
		OnChange:  func() { a.server.Changed() },
		OnControl: func(e session.ControlEvent) { a.server.Controlled(e) },
	})
	if err != nil {
		t.Fatal(err)
	}
	a.files = clipfiles.New(filepath.Join(dir, "clipboard"))
	a.server = host.New(host.Config{ClipFiles: a.files, Manager: a.manager, Access: a.access, App: "host", Files: localfiles.System{}, Addrs: localports.Addrs, Screen: system, Defaults: func() api.Defaults {
		return api.Defaults{Kind: session.Codex}
	}, Identify: guest})
	hooks, ok, err := socket.Listen(filepath.Join(dir, "s"))
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	go control.Serve(hooks, a.manager, nil, func() {})
	l, err := host.Listen(a.socket)
	if err != nil {
		t.Fatal(err)
	}
	go a.server.Serve(l)
	a.stop = sync.OnceFunc(func() { l.Close(); a.server.Close(); a.manager.Shutdown(); hooks.Close() })
	t.Cleanup(a.stop)
	return a
}

func newApp(t *testing.T) *app {
	t.Helper()
	return startApp(t, filepath.Join(t.TempDir(), "remote"), "")
}

// useFakeShell makes new shells the one of package fakecli, whose speed does not depend on the system.
func (a *app) useFakeShell() {
	a.t.Helper()
	exe, err := os.Executable()
	if err != nil {
		a.t.Fatal(err)
	}
	a.manager.Configure(session.Options{Claude: exe, Codex: exe, Shell: exe})
}

// open connects like "foxterm connect" does.
func (a *app) open(context.Context, string, string) (net.Conn, string, error) {
	conn, err := net.Dial("unix", a.socket)
	if err != nil {
		return nil, "", &Error{Message: err.Error()}
	}
	line, _ := json.Marshal(api.Caller{From: "100.64.77.2", To: "100.64.77.1"})
	_, _ = conn.Write(append(line, '\n'))
	status := make([]byte, 3)
	if _, err := io.ReadFull(conn, status); err != nil || string(status) != "ok\n" {
		return nil, "", fmt.Errorf("%q %v", status, err)
	}
	return conn, "foxterm connect", nil
}

// screen collects the output of the viewers, as the app window does.
type screen struct {
	mu    sync.Mutex
	out   map[string]string
	seq   map[string]uint64
	bad   []string
	size  map[string]session.Size
	total int // bytes of output
	// began is when the client was started, and first when there was text in the output.
	began, first time.Time
}

func newScreen() *screen {
	return &screen{out: map[string]string{}, seq: map[string]uint64{}, size: map[string]session.Size{}, began: time.Now()}
}

func (s *screen) add(o session.Output) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.seq[o.Viewer]++; o.Seq != s.seq[o.Viewer] {
		s.bad = append(s.bad, fmt.Sprintf("%d after %d", o.Seq, s.seq[o.Viewer]))
	}
	if o.Reset {
		s.out[o.Viewer] = ""
	}
	if o.Size != nil {
		s.size[o.Viewer] = *o.Size
	}
	s.total += len(o.Data)
	if s.first.IsZero() && strings.TrimSpace(ansi.Strip(string(o.Data))) != "" {
		s.first = time.Now()
	}
	s.out[o.Viewer] += string(o.Data)
}

func (s *screen) received() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.total
}

// arrived says how much output there was, and when, for a test that fails.
func (s *screen) arrived() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.first.IsZero() {
		return fmt.Sprintf("%d bytes of output, without any text", s.total)
	}
	return fmt.Sprintf("%d bytes of output, with the first text after %v", s.total, s.first.Sub(s.began))
}

func (s *screen) has(viewer, text string) bool { return strings.Contains(s.text(viewer), text) }

func (s *screen) text(viewer string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.out[viewer]
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("did not happen: %s", what)
		}
	}
}

func newKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// client returns a client that the host has approved.
func (a *app) client(open Open) (*Client, *screen) {
	a.t.Helper()
	key := newKey(a.t)
	if _, err := a.access.Add(key.Public().(ed25519.PublicKey), "Laptop "+access.DeviceID(key.Public().(ed25519.PublicKey))); err != nil {
		a.t.Fatal(err)
	}
	return a.clientWith(key, a.access.Key().Public().(ed25519.PublicKey), open)
}

func (a *app) clientWith(key ed25519.PrivateKey, hostKey ed25519.PublicKey, open Open) (*Client, *screen) {
	s := newScreen()
	c := Start(Config{desk: a.desk, Host: Host{ID: "h1", Name: "Desktop", Address: "desktop", Key: hostKey}, Key: key, App: "client", Open: open,
		OnOutput: s.add, OnChange: func() {}})
	a.t.Cleanup(c.Close)
	return c, s
}

func isOnline(c *Client) func() bool { return func() bool { return c.State().Status == Online } }

func find(list []session.Project, name string) (i session.Info) {
	for _, p := range list {
		for _, t := range p.Terminals {
			if t.Name == name {
				return t
			}
		}
	}
	return i
}

func TestEverythingFromHere(t *testing.T) {
	a := newApp(t)
	c, s := a.client(a.open)
	eventually(t, "online", isOnline(c))
	p, err := c.CreateProject("work", t.TempDir())
	if err != nil || !strings.HasPrefix(p.ID, "h1:") {
		t.Fatal(p, err)
	}
	if p, err = c.RenameProject(p.ID, "far"); err != nil || p.Name != "far" {
		t.Fatal(p, err)
	}
	if p, err = c.ChangeProjectFolder(p.ID, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if _, err := c.CreateProject("second", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	eventually(t, "both projects", func() bool { return len(c.Projects()) == 2 })
	if err := c.MoveProject(c.Projects()[1].ID, p.ID, false); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the new order", func() bool { return c.Projects()[1].ID == p.ID })

	cli, err := c.Start(session.StartOptions{ProjectID: p.ID, Kind: session.Claude, PermissionMode: "manual"})
	if err != nil || !strings.HasPrefix(cli.ID, "h1:") || cli.ProjectID != p.ID {
		t.Fatal(cli, err)
	}
	is := func(want session.Status) func() bool {
		return func() bool {
			return find(c.Projects(), "claude").Status == want && find(a.manager.Projects(), "claude").Status == want
		}
	}
	eventually(t, "ready", is(session.Idle))
	shown, err := c.Attach(cli.ID)
	if err != nil || shown.Cols == 0 || len(shown.Data) > 0 {
		t.Fatal(shown, err)
	}
	eventually(t, "the screen", func() bool { return s.has(shown.Viewer, "FAKE source=startup") })

	// A terminal that was opened here gets the size of this window.
	eventually(t, "control", func() bool { return find(c.Projects(), "claude").Controller == "" })
	if ok, err := c.Resize(cli.ID, shown.Viewer, 91, 31); !ok || err != nil {
		t.Fatal(ok, err)
	}
	eventually(t, "the new size", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.size[shown.Viewer] == session.Size{Cols: 91, Rows: 31, By: shown.Viewer}
	})

	// A permission dialog, and the question of an agent.
	if err := c.Input(cli.ID, shown.Viewer, "need permission\r", ""); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the CLI asks", is(session.Permission))
	if err := c.Input(cli.ID, shown.Viewer, "y\r", ""); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the CLI goes on", is(session.Idle))
	if _, err := a.manager.Type("far/claude", "from an agent"); err != nil {
		t.Fatal(err)
	}
	go a.manager.Submit(t.Context(), "far/claude")
	eventually(t, "the agent asks", is(session.Confirm))
	if err := c.Answer(cli.ID, find(c.Projects(), "claude").ConfirmID, session.Answer{OK: true}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "sent", func() bool { return is(session.Idle)() && s.has(shown.Viewer, "from an agent") })

	// The window on the host takes control back, and this one follows.
	local, err := a.manager.Watch(c.own(cli.ID), sessions.WatchOptions{Local: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.manager.TakeControl(c.own(cli.ID), local.ID()); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the host has control", func() bool { return find(c.Projects(), "claude").Controller == hostWindow })
	if ok, err := c.Resize(cli.ID, shown.Viewer, 60, 20); ok || err != nil {
		t.Error("the size was changed without control", err)
	}
	if err := c.TakeControl(cli.ID, shown.Viewer); err != nil {
		t.Fatal(err)
	}
	eventually(t, "control", func() bool { return find(c.Projects(), "claude").Controller == "" })

	// A paste of more than one request arrives whole.
	paste := strings.Repeat("é€😀x", maxInput/5)
	var joined strings.Builder
	for part := range parts(paste) {
		if len(part) > maxInput || !strings.HasPrefix(paste[joined.Len():], part) || strings.ToValidUTF8(part, "") != part {
			t.Fatal("a part is wrong")
		}
		joined.WriteString(part)
	}
	if joined.String() != paste {
		t.Error("the parts are not the whole")
	}

	c.Detach(shown.Viewer)
	if err := c.Input(cli.ID, shown.Viewer, "x", ""); err == nil {
		t.Error("typed into a terminal that is not shown")
	}
	eventually(t, "the host has control", func() bool { return find(a.manager.Projects(), "claude").Controller == "" })

	if err := a.manager.Input(c.own(cli.ID), "exit\r", ""); err != nil {
		t.Fatal(err)
	}
	eventually(t, "ended", is(session.Ended))
	again, err := c.Open(cli.ID)
	if err != nil || again.ID == cli.ID {
		t.Fatal(again, err)
	}
	if err := c.Remove(again.ID); err != nil {
		t.Fatal(err)
	}
	if models, err := c.Models(t.Context(), session.Claude); err != nil || len(models) != 1 {
		t.Error(models, err)
	}
	if f, err := c.ListFolder(t.TempDir(), ""); err != nil || f.Path == "" || len(f.Folders) != 0 {
		t.Error(f, err)
	}
	if d, err := c.Defaults(); err != nil || d.Kind != session.Codex {
		t.Error(d, err)
	}
	if err := c.RemoveProject(p.ID); err != nil {
		t.Fatal(err)
	}
	eventually(t, "one project", func() bool { return len(c.Projects()) == 1 && len(a.manager.Projects()) == 1 })
	if len(s.bad) > 0 {
		t.Error("output was out of order", s.bad)
	}
}

func TestPairing(t *testing.T) {
	a := newApp(t)
	key := newKey(t)
	cfg := Config{Host: Host{Name: "Desktop", Address: "desktop"}, Key: key, App: "client", Open: a.open}
	if _, err := Pair(t.Context(), cfg, "Laptop", func(string) {}); err == nil {
		t.Fatal("approved without the owner")
	}
	if err := a.server.OpenEnrolment(); err != nil {
		t.Fatal(err)
	}
	request := func() *host.EnrolRequest {
		if e := a.server.State().Enrolment; e != nil {
			return e.Request
		}
		return nil
	}

	// The user gives up on this side.
	ctx, cancel := context.WithCancel(t.Context())
	failed := make(chan error, 1)
	go func() { _, err := Pair(ctx, cfg, "Laptop", func(string) {}); failed <- err }()
	eventually(t, "the device asks", func() bool { return request() != nil })
	cancel()
	if err := <-failed; !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	eventually(t, "the request is gone", func() bool { return request() == nil })

	code := make(chan string, 1)
	type result struct {
		host Host
		err  error
	}
	done := make(chan result, 1)
	go func() {
		h, err := Pair(t.Context(), cfg, "Laptop", func(c string) { code <- c })
		done <- result{h, err}
	}()
	eventually(t, "the device asks", func() bool { return request() != nil })
	r := request()
	if c := <-code; c != r.Code || r.Name != "Laptop" {
		t.Errorf("%s and %+v", c, r)
	}
	if err := a.server.Approve(r.ID, r.Name); err != nil {
		t.Fatal(err)
	}
	got := <-done
	if got.err != nil || !got.host.Key.Equal(a.access.Key().Public()) || got.host.ID == "" || got.host.Command != "foxterm connect" {
		t.Fatalf("%+v", got)
	}
	c, _ := a.clientWith(key, got.host.Key, a.open)
	eventually(t, "online", isOnline(c))
}

// These wait for the user, and are not tried again and again.
func TestErrorsThatStop(t *testing.T) {
	a := newApp(t)
	key := newKey(t)
	for name, c := range map[string]struct {
		hostKey ed25519.PublicKey
		open    Open
		want    string
	}{
		"not approved": {a.access.Key().Public().(ed25519.PublicKey), a.open, "not approved"},
		"another key":  {newKey(t).Public().(ed25519.PublicKey), a.open, "different key"},
		"refused by ssh": {newKey(t).Public().(ed25519.PublicKey), func(context.Context, string, string) (net.Conn, string, error) {
			return nil, "", &Error{Message: "Permission denied (publickey).", Permanent: true, Login: true}
		}, "Permission denied"},
	} {
		client, _ := a.clientWith(key, c.hostKey, c.open)
		eventually(t, name, func() bool { return client.State().Status == Stopped })
		if s := client.State(); !strings.Contains(s.Message, c.want) || s.Login != (name == "refused by ssh") {
			t.Errorf("%s: %+v", name, s)
		}
		if err := client.Input("h1:x", "x", "x", ""); !errors.Is(err, errOffline) {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := client.Attach("h1:x"); !errors.Is(err, errOffline) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestRemovedWhileConnected(t *testing.T) {
	a := newApp(t)
	c, _ := a.client(a.open)
	eventually(t, "online", isOnline(c))
	if err := a.server.Remove(a.access.Devices()[0].ID); err != nil {
		t.Fatal(err)
	}
	eventually(t, "stopped", func() bool { return c.State().Status == Stopped })
	if m := c.State().Message; !strings.Contains(m, "not approved") {
		t.Error(m)
	}
	// Once it is approved again, the user can connect again.
	key := c.cfg.Key.Public().(ed25519.PublicKey)
	if _, err := a.access.Add(key, "Laptop"); err != nil {
		t.Fatal(err)
	}
	c.Retry()
	eventually(t, "online", isOnline(c))
}

// The app on the host is closed and opened again. Its terminals have other IDs then.
func TestHostRestarts(t *testing.T) {
	folder, store := filepath.Join(t.TempDir(), "remote"), filepath.Join(t.TempDir(), "projects.json")
	a := startApp(t, folder, store)
	var mu sync.Mutex
	current := a
	c, _ := a.client(func(ctx context.Context, x, y string) (net.Conn, string, error) {
		mu.Lock()
		defer mu.Unlock()
		return current.open(ctx, x, y)
	})
	eventually(t, "online", isOnline(c))
	p, err := c.CreateProject("work", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	shell, err := c.Start(session.StartOptions{ProjectID: p.ID, Kind: session.Shell})
	if err != nil {
		t.Fatal(err)
	}
	shown, err := c.Attach(shell.ID)
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "a current list", func() bool { return c.State().Fresh && find(c.Projects(), "shell").ID == shell.ID })
	a.stop()
	eventually(t, "offline", func() bool { return c.State().Status == Waiting })
	if s := c.State(); s.Fresh || len(s.Projects) == 0 {
		t.Error("the last list is taken for a current one, or is gone", s.Fresh, len(s.Projects))
	}
	b := startApp(t, folder, store)
	mu.Lock()
	current = b
	mu.Unlock()
	c.Retry()
	eventually(t, "online with the saved terminal", func() bool {
		return c.State().Fresh && find(c.Projects(), "shell").Status == session.Saved
	})
	eventually(t, "the old terminal is forgotten", func() bool { return c.watched(shown.Viewer) == nil })
	if find(c.Projects(), "shell").ID == shell.ID {
		t.Error("the ID is the same")
	}
}

func TestHosts(t *testing.T) {
	folder := t.TempDir()
	h, err := OpenHosts(hostkeys.Vault(folder))
	if err != nil {
		t.Fatal(err)
	}
	key := newKey(t).Public().(ed25519.PublicKey)
	for _, bad := range []string{"", "-oProxyCommand=x", "a b", "a\nb", "a\x00"} {
		if CheckAddress(bad) == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	if err := h.Put(Host{ID: "a", Name: "Desktop", Address: "me@desktop", Key: key}); err != nil {
		t.Fatal(err)
	}
	if h.Put(Host{ID: "b", Name: "desktop", Address: "x", Key: key}) == nil || h.Put(Host{ID: "b", Name: "x\ny", Address: "x", Key: key}) == nil {
		t.Error("a bad name was accepted")
	}
	if err := h.Put(Host{ID: "a", Name: "Desktop", Address: "me@desktop", Command: "x", Key: key}); err != nil {
		t.Fatal(err)
	}
	if err := h.Put(Host{ID: "b", Name: "Server", Address: "server", Key: key}); err != nil {
		t.Fatal(err)
	}
	h, err = OpenHosts(hostkeys.Vault(folder))
	if err != nil || len(h.List()) != 2 || h.List()[0].Command != "x" {
		t.Fatal(h.List(), err)
	}
	if err := h.Remove("a"); err != nil || len(h.List()) != 1 {
		t.Error(h.List(), err)
	}
	// A file that was changed by hand cannot bring an option for ssh.
	list := []Host{{ID: "x", Name: "x", Address: "-oProxyCommand=x", Key: key}, {ID: "y", Name: "y", Address: "y"}}
	body, _ := json.Marshal(list)
	if err := os.WriteFile(filepath.Join(folder, "hosts.json"), body, 0o600); err != nil {
		t.Fatal(err)
	}
	if h, err = OpenHosts(hostkeys.Vault(folder)); err != nil || len(h.List()) != 0 {
		t.Error(h.List(), err)
	}
	if !slices.IsSorted(retryAfter) {
		t.Error("the attempts become more frequent")
	}
}

// What another computer sends must not break the window here.
func TestStrangeMessages(t *testing.T) {
	s := newScreen()
	w := &watch{terminal: "t", id: "h1:v", number: 1}
	c := &Client{cfg: Config{OnOutput: s.add, OnChange: func() {}}, prefix: "h1:", watches: []*watch{w}}
	c.forward = newForwarder(c) // as Start does
	for _, size := range []string{`{"watch":1,"cols":2000000000,"rows":-5}`, `{"watch":1}`} {
		c.event("size", []byte(size))
		if got := s.size["h1:v"]; got.Cols < 1 || got.Cols > maxCols || got.Rows < 1 || got.Rows > maxRows {
			t.Errorf("%s: %+v", size, got)
		}
	}
	c.event("projects", []byte(`[{"id":"a","terminals":[{"id":"1","name":"x"},{"id":"2","name":"x"},{"id":"1","name":"y"}]},{"id":"a"},{"id":"b","terminals":[{"id":"3","name":"x"}]}]`))
	list := c.Projects()
	if len(list) != 2 || len(list[0].Terminals) != 1 || len(list[1].Terminals) != 1 {
		t.Errorf("%+v", list)
	}
	for _, bad := range []string{"", "{", `{"id":1}`, "null"} {
		for _, name := range []string{"projects", "screen", "size", "end", "", "new"} {
			c.event(name, []byte(bad))
		}
	}
}
