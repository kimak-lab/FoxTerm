package ui

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"foxterm/internal/adapter/control"
	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/client"
	"foxterm/internal/adapter/remote/host"
	"foxterm/internal/domain/notify"
	"foxterm/internal/domain/session"
	"foxterm/internal/domain/settings"
	"foxterm/internal/fakecli"
	"foxterm/internal/infra/agentcli"
	localfiles "foxterm/internal/infra/files"
	"foxterm/internal/infra/hostkeys"
	"foxterm/internal/infra/local"
	"foxterm/internal/infra/socket"
	"foxterm/internal/usecase/devices"
	"foxterm/internal/usecase/sessions"
)

// TestMain also lets the test binary be the fake Claude and Codex.
func TestMain(m *testing.M) {
	if !fakecli.Run() {
		os.Exit(m.Run())
	}
}

// otherApp is a second app on this computer, and the connection of this one to it.
type otherApp struct {
	manager   *sessions.Manager
	computers *client.Computers

	mu    sync.Mutex
	conns []net.Conn
	down  bool
}

// cut ends the connection, and keeps a new one from being made until restore.
func (a *otherApp) cut() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.down = true
	for _, c := range a.conns {
		_ = c.Close()
	}
	a.conns = nil
}

func (a *otherApp) restore() {
	a.mu.Lock()
	a.down = false
	a.mu.Unlock()
	for _, c := range a.computers.List() {
		if one, err := a.computers.Get(c.ID); err == nil {
			one.Retry()
		}
	}
}

// startOtherApp starts a host with fake CLIs, and connects to it without ssh. name is what this computer
// calls it.
func startOtherApp(t *testing.T, name string) *otherApp {
	t.Helper()
	must := func(err error) {
		if err != nil {
			t.Helper()
			t.Fatal(err)
		}
	}
	exe, err := os.Executable()
	must(err)
	// Short, because the path of a socket is limited to about 104 bytes.
	dir, err := os.MkdirTemp("", "ftn")
	must(err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	hooks, remote := filepath.Join(dir, "s"), filepath.Join(dir, "r")
	store, err := devices.Open(hostkeys.Vault(filepath.Join(t.TempDir(), "host")))
	must(err)
	a := &otherApp{}
	var server *host.Server
	a.manager, err = sessions.NewManager(sessions.Config{
		Options:  session.Options{Claude: exe, Codex: exe},
		Ports:    local.Ports(agentcli.Config{Hook: []string{exe, "hook"}, Socket: hooks, Env: append(os.Environ(), fakecli.FastExit)}),
		OnChange: func() { server.Changed() },
	})
	must(err)
	server = host.New(host.Config{Manager: a.manager, Access: store, Files: localfiles.System{}, Addrs: local.Addrs, App: "host", Defaults: func() api.Defaults { return api.Defaults{} }})
	hookListener, ok, err := socket.Listen(hooks)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	go control.Serve(hookListener, a.manager, nil, func() {})
	listener, err := host.Listen(remote)
	must(err)
	go server.Serve(listener)
	t.Cleanup(func() { _ = listener.Close(); server.Close(); a.manager.Shutdown(); _ = hookListener.Close() })

	folder := hostkeys.Vault(filepath.Join(t.TempDir(), "client"))
	key, err := folder.DeviceKey()
	must(err)
	_, err = store.Add(key.Public().(ed25519.PublicKey), "Laptop")
	must(err)
	hosts, err := client.OpenHosts(folder)
	must(err)
	must(hosts.Put(client.Host{ID: "h1", Name: name, Address: "desk", Key: store.Key().Public().(ed25519.PublicKey)}))
	a.computers = client.NewComputers(client.ComputersConfig{
		Folder: folder, App: "client", OnOutput: func(session.Output) {}, OnChange: func() {},
		// As "foxterm connect" does.
		Open: func(context.Context, string, string) (net.Conn, string, error) {
			a.mu.Lock()
			defer a.mu.Unlock()
			if a.down {
				return nil, "", &client.Error{Message: "The network is down."}
			}
			conn, err := net.Dial("unix", remote)
			if err != nil {
				return nil, "", &client.Error{Message: err.Error()}
			}
			line, _ := json.Marshal(api.Caller{From: "100.64.77.2", To: "100.64.77.1"})
			_, _ = conn.Write(append(line, '\n'))
			if _, err := io.ReadFull(conn, make([]byte, len("ok\n"))); err != nil {
				return nil, "", &client.Error{Message: err.Error()}
			}
			a.conns = append(a.conns, conn)
			return conn, "foxterm connect", nil
		},
	})
	t.Cleanup(a.computers.Close)
	must(a.computers.Start())
	return a
}

// sessionsOf returns the sessions of the other app as this one has them, by name.
func (a *otherApp) sessionsOf() map[string]session.Info {
	sessions, _ := otherSessions(a.computers.List(), nil)
	out := map[string]session.Info{}
	for _, i := range sessions {
		out[i.Name] = i
	}
	return out
}

// Two apps on one computer: a session that waits on the other one gives one notification here, however
// often the connection is lost, and the choice for that computer decides whether it does.
func TestNotificationsFromAnotherComputer(t *testing.T) {
	// As long as the app gives the rules, see events.go: time only moves forward.
	now := time.Now()
	const name = "<b>desk</b>"
	a := startOtherApp(t, name)
	wait := func(what string, ok func() bool) {
		t.Helper()
		for deadline := time.Now().Add(20 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("did not happen: %s", what)
			}
		}
	}
	project, err := a.manager.CreateProject("shop", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// One that the user of the other computer has opened, and one of an agent.
	if _, err := a.manager.Start(session.StartOptions{ProjectID: project.ID, Kind: session.Claude, Name: "mine"}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.manager.StartDelegated(session.Origin{Device: "d", Name: "laptop"}, session.StartOptions{ProjectID: project.ID, Kind: session.Claude, Name: "agent"}); err != nil {
		t.Fatal(err)
	}
	for _, i := range a.manager.List() {
		wait("ready", func() bool {
			return slices.ContainsFunc(a.manager.List(), func(s session.Info) bool { return s.ID == i.ID && s.Status == session.Idle })
		})
		if err := a.manager.Input(i.ID, "need permission\r", ""); err != nil {
			t.Fatal(err)
		}
	}
	waits := func() bool {
		got := a.sessionsOf()
		return a.computers.List()[0].Fresh && got["mine"].Status == session.Permission && got["agent"].Status == session.Permission
	}
	wait("both ask", waits)

	// look is what the app does after a change, and again once the events have waited long enough.
	look := func(r *notify.Rules, choices map[string]settings.OtherSessions) {
		sessions, remote := otherSessions(a.computers.List(), choices)
		state := notify.State{Sessions: sessions, Remote: remote}
		r.Update(now, state)
		now = now.Add(2 * time.Second)
		r.Update(now, state)
	}

	d := &fakeDesktop{}
	s := startNotifications(t, d)
	rules := notify.NewRules(s.notifier)
	look(rules, nil)
	wait("told", func() bool { _, messages, _ := d.recorded(); return len(messages) == 2 })
	for range 5 {
		a.cut()
		wait("offline", func() bool { return !a.computers.List()[0].Fresh })
		look(rules, nil)
		a.restore()
		wait("back", waits)
		look(rules, nil)
	}
	if err := s.ServiceShutdown(); err != nil {
		t.Fatal(err)
	}
	calls, messages, _ := d.recorded()
	sent, withdrawn := 0, 0
	for _, c := range calls {
		if strings.HasPrefix(c, "send ") {
			sent++
		} else {
			withdrawn++
		}
	}
	if sent != 2 || withdrawn != 2 {
		t.Errorf("sent %d, withdrawn %d: %v", sent, withdrawn, calls)
	}
	body := "Claude Code on " + name
	if runtime.GOOS == "linux" {
		body = "Claude Code on ‹b›desk‹/b›"
	}
	var titles []string
	for _, m := range messages {
		titles = append(titles, m.title)
		if m.body != body {
			t.Errorf("body %q, want %q", m.body, body)
		}
	}
	slices.Sort(titles)
	if want := []string{"shop/agent needs your permission", "shop/mine needs your permission"}; !slices.Equal(titles, want) {
		t.Errorf("titles %q", titles)
	}

	// A click leads to the terminal of that computer, by the IDs that the window has for it.
	sessions, _ := otherSessions(a.computers.List(), nil)
	for _, m := range messages {
		var shown []target
		s.notifier.open(m.id, sessions, func() {}, func(t target) { shown = append(shown, t) })
		if len(shown) != 1 || shown[0].ProjectID != "h1:"+project.ID || !strings.Contains(m.title, "/"+shown[0].Name+" ") {
			t.Errorf("%q: %+v", m.title, shown)
		}
	}

	for choice, want := range map[settings.OtherSessions][]string{
		settings.AllSessions:   {"shop/agent needs your permission", "shop/mine needs your permission"},
		settings.AgentSessions: {"shop/agent needs your permission"},
		settings.NoSessions:    nil,
	} {
		d := &fakeDesktop{}
		s := startNotifications(t, d)
		look(notify.NewRules(s.notifier), map[string]settings.OtherSessions{"h1": choice})
		if err := s.ServiceShutdown(); err != nil {
			t.Fatal(err)
		}
		_, messages, _ := d.recorded()
		var got []string
		for _, m := range messages {
			got = append(got, m.title)
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", choice, got, want)
		}
	}
}

// What another computer sends is not trusted: it is cleaned and cut here, also in the notification.
func TestNotificationOfAHostileComputer(t *testing.T) {
	i := session.Info{
		ID: "h1:t", ProjectID: "h1:p", Project: "shop\u202e\x1b[31m\nx", Name: strings.Repeat("a", 5000), Kind: session.Claude,
		Status: session.Permission,
	}
	computers := []client.State{{ID: "h1", Name: "desk\u200b\x07<i>", Fresh: true, Projects: []session.Project{{ID: "h1:p", Terminals: []session.Info{i}}}}}
	sessions, remote := otherSessions(computers, nil)
	d := &fakeDesktop{}
	s := startNotifications(t, d)
	rules := notify.NewRules(s.notifier)
	now := time.Now()
	rules.Update(now, notify.State{Sessions: sessions, Remote: remote})
	rules.Update(now.Add(2*time.Second), notify.State{Sessions: sessions, Remote: remote})
	if err := s.ServiceShutdown(); err != nil {
		t.Fatal(err)
	}
	_, messages, _ := d.recorded()
	if len(messages) != 1 {
		t.Fatal(messages)
	}
	title, body := "shop [31m x/"+strings.Repeat("a", 32)+"… needs your permission", "Claude Code on desk <i>"
	if runtime.GOOS == "linux" {
		body = "Claude Code on desk ‹i›"
	}
	if m := messages[0]; m.title != title || m.body != body {
		t.Errorf("%q %q", m.title, m.body)
	}
	// The click still looks for the terminal by its whole name.
	var shown []target
	s.notifier.open(messages[0].id, sessions, func() {}, func(t target) { shown = append(shown, t) })
	if len(shown) != 1 || shown[0].Name != i.Name {
		t.Errorf("%d", len(shown))
	}
}
