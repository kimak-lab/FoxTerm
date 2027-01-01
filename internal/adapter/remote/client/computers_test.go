package client

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"foxterm/internal/adapter/control"
	"foxterm/internal/adapter/remote/host"
	"foxterm/internal/domain/session"
	localfiles "foxterm/internal/infra/files"
	"foxterm/internal/infra/hostkeys"
	"foxterm/internal/usecase/sessions"
)

// approve answers the next request for approval on a.
func (a *app) approve() {
	a.t.Helper()
	if err := a.server.OpenEnrolment(); err != nil {
		a.t.Fatal(err)
	}
	go func() {
		var r *host.EnrolRequest
		eventually(a.t, "a device asks", func() bool {
			if e := a.server.State().Enrolment; e != nil {
				r = e.Request
			}
			return r != nil
		})
		if err := a.server.Approve(r.ID, "Laptop"); err != nil {
			a.t.Error(err)
		}
	}()
}

// Two apps on one computer, without ssh: this is what the windows of both do.
func TestTwoApps(t *testing.T) {
	far, near := newApp(t), newApp(t)
	folder := filepath.Join(t.TempDir(), "remote")
	s := newScreen()
	computers := NewComputers(ComputersConfig{Folder: hostkeys.Vault(folder), App: "near", Open: far.open, OnOutput: s.add, OnChange: func() {}})
	t.Cleanup(computers.Close)
	if err := computers.Start(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(folder); !os.IsNotExist(err) || len(computers.List()) != 0 {
		t.Error("there is something before a computer was added", err)
	}
	far.approve()
	var code string
	computer, err := computers.Add(t.Context(), "Desktop", " me@desktop ", func(c string) { code = c })
	if err != nil || code == "" {
		t.Fatal(code, err)
	}
	eventually(t, "online", func() bool { return computers.List()[0].Status == Online })

	windows := newScreen()
	terminals := NewTerminals(near.manager, sessions.NewWindow(near.manager, windows.add), localfiles.System{}, computers, nil)
	on := func(id string) Backend {
		b, err := terminals.On(id)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	of := func(id string) Backend {
		b, err := terminals.Of(id)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}

	// The same steps on both computers, with the same names.
	for _, c := range []struct {
		id      string
		screen  *screen
		manager *sessions.Manager
	}{{"", windows, near.manager}, {computer, s, far.manager}} {
		p, err := on(c.id).CreateProject("work", t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(p.ID, computer+":") != (c.id != "") {
			t.Error(p.ID)
		}
		cli, err := of(p.ID).Start(session.StartOptions{ProjectID: p.ID, Kind: session.Claude, Name: "agent"})
		if err != nil {
			t.Fatal(err)
		}
		is := func(want session.Status) func() bool {
			return func() bool { return find(c.manager.Projects(), "agent").Status == want }
		}
		eventually(t, "ready", is(session.Idle))
		shown, err := of(cli.ID).Attach(cli.ID)
		if err != nil {
			t.Fatal(err)
		}
		write := func(data string) {
			if err := of(cli.ID).Input(cli.ID, shown.Viewer, data, ""); err != nil {
				t.Fatal(err)
			}
		}
		write("need permission\r")
		eventually(t, "the CLI asks", is(session.Permission))
		write("y\r")
		eventually(t, "the CLI goes on", is(session.Idle))
		eventually(t, "output", func() bool { return c.screen.text(shown.Viewer) != "" })
		of(shown.Viewer).Detach(shown.Viewer)
	}

	// Agents on this computer only see its own terminals.
	list, _, err := control.NewClient(filepath.Join(filepath.Dir(near.socket), "s")).List(t.Context())
	if err != nil || len(list) != 1 || strings.Contains(list[0].ID, ":") {
		t.Errorf("%+v %v", list, err)
	}

	id := find(computers.List()[0].Projects, "agent").ID
	if err := of(id).Remove(id); err != nil {
		t.Fatal(err)
	}
	if n := len(near.manager.List()); n != 1 {
		t.Error("closed on the wrong computer", n)
	}

	// The same computer again is not a second one. It has approved this one already.
	again, err := computers.Add(t.Context(), "Tower", "me@tower", func(string) {})
	if err != nil || again != computer {
		t.Error(again, err)
	}
	if list := computers.List(); len(list) != 1 || list[0].Name != "Tower" || list[0].Address != "tower" {
		t.Errorf("%+v", list)
	}

	// The list is there after a restart, and the command that has worked.
	computers.Close()
	next := NewComputers(computers.cfg)
	t.Cleanup(next.Close)
	if err := next.Start(); err != nil {
		t.Fatal(err)
	}
	eventually(t, "online again", func() bool { return next.List()[0].Status == Online })
	if h := next.hosts.List()[0]; h.Address != "tower" {
		t.Errorf("%+v", h)
	}
	terminals = NewTerminals(near.manager, nil, localfiles.System{}, next, nil)
	if err := next.Remove(computer); err != nil {
		t.Fatal(err)
	}
	if b, err := terminals.Of(computer + ":x"); err == nil || b != nil || len(next.List()) != 0 {
		t.Error("still there after it was removed", b, err)
	}
	if list, _ := OpenHosts(hostkeys.Vault(folder)); len(list.List()) != 0 {
		t.Error("still in the file")
	}
	eventually(t, "disconnected", func() bool { return len(far.server.State().Connections) == 0 })
}

// The app keeps what it remembers of the projects of another computer in step with this.
func TestProjectsAreTold(t *testing.T) {
	folder, store := filepath.Join(t.TempDir(), "remote"), filepath.Join(t.TempDir(), "projects.json")
	far := startApp(t, folder, store)
	p, err := far.manager.CreateProject("shop", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var told []string
	open := far.open
	computers := NewComputers(ComputersConfig{
		Folder: hostkeys.Vault(filepath.Join(t.TempDir(), "remote")),
		Open: func(ctx context.Context, address string) (net.Conn, error) {
			mu.Lock()
			connect := open
			mu.Unlock()
			return connect(ctx, address)
		},
		OnChange: func() {},
		OnProjects: func(computer string, projects []session.Project) {
			list := computer + " has"
			for _, p := range projects {
				list += " " + p.ID + " " + p.Name
			}
			mu.Lock()
			defer mu.Unlock()
			told = append(told, list)
		},
	})
	t.Cleanup(computers.Close)
	far.approve()
	computer, err := computers.Add(t.Context(), "Desktop", "me@desktop", func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	last := func(want string) func() bool {
		return func() bool {
			mu.Lock()
			defer mu.Unlock()
			return len(told) > 0 && told[len(told)-1] == computer+" has"+want
		}
	}
	eventually(t, "the project", last(" "+p.ID+" shop"))

	// The app there starts again. Nothing is told that could pass for a removed project.
	far.stop()
	eventually(t, "offline", func() bool { return computers.List()[0].Status != Online })
	next := startApp(t, folder, store)
	mu.Lock()
	open, told = next.open, nil
	mu.Unlock()
	one, err := computers.Get(computer)
	if err != nil {
		t.Fatal(err)
	}
	one.Retry()
	eventually(t, "the project again", last(" "+p.ID+" shop"))
	mu.Lock()
	for _, list := range told {
		if list != computer+" has "+p.ID+" shop" {
			t.Errorf("told %q after a restart", list)
		}
	}
	mu.Unlock()

	if _, err := next.manager.RenameProject(p.ID, "store"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the new name", last(" "+p.ID+" store"))
	if err := next.manager.RemoveProject(p.ID); err != nil {
		t.Fatal(err)
	}
	eventually(t, "no project", last(""))

	mu.Lock()
	told = nil
	mu.Unlock()
	if err := computers.Remove(computer); err != nil {
		t.Fatal(err)
	}
	if !last("")() {
		t.Errorf("told %q when the computer was removed", told)
	}
}

// The size of a terminal belongs to whoever types.
func TestTypingHereTakesControlBack(t *testing.T) {
	a := newApp(t)
	c, _ := a.client(a.open)
	eventually(t, "online", isOnline(c))
	p, err := a.manager.CreateProject("work", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	info, err := a.manager.Start(session.StartOptions{ProjectID: p.ID, Kind: session.Shell, Name: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	here := NewTerminals(a.manager, sessions.NewWindow(a.manager, func(session.Output) {}), localfiles.System{}, NewComputers(ComputersConfig{}), nil).local
	mine, err := here.Attach(info.ID)
	if err != nil {
		t.Fatal(err)
	}
	theirs, err := c.Attach("h1:" + info.ID)
	if err != nil {
		t.Fatal(err)
	}
	controlled := func() bool { return find(a.manager.Projects(), "sh").Controller != "" }
	if controlled() {
		t.Error("looking takes control")
	}
	if err := c.Input("h1:"+info.ID, theirs.Viewer, "x", ""); err != nil || controlled() {
		t.Error("typing there takes control", err)
	}
	if err := c.TakeControl("h1:"+info.ID, theirs.Viewer); err != nil || !controlled() {
		t.Error("control cannot be taken there", err)
	}
	if err := here.Input(info.ID, mine.Viewer, "x", ""); err != nil || controlled() {
		t.Error("typing here does not take control", err)
	}
	if err := here.Input(info.ID, "gone", "x", ""); err != nil {
		t.Error(err)
	}
}

func TestAddingFails(t *testing.T) {
	a := newApp(t)
	folder := filepath.Join(t.TempDir(), "remote")
	open := a.open
	c := NewComputers(ComputersConfig{Folder: hostkeys.Vault(folder), Open: func(ctx context.Context, address string) (net.Conn, error) {
		return open(ctx, address)
	}, OnChange: func() {}})
	t.Cleanup(c.Close)
	add := func(name, address string) error {
		_, err := c.Add(t.Context(), name, address, func(string) {})
		return err
	}
	for _, bad := range [][2]string{{"", "desktop"}, {"x", ""}, {"x", "-oProxyCommand=true"}, {"x", "a b"}} {
		if add(bad[0], bad[1]) == nil {
			t.Error("added", bad)
		}
	}
	if err := add("x", "desktop"); err == nil {
		t.Error("added without approval")
	}
	open = func(context.Context, string) (net.Conn, error) {
		return nil, &Error{Message: "No route", Permanent: true}
	}
	var e *Error
	if err := add("x", "desktop"); !errors.As(err, &e) || !e.Permanent {
		t.Error(err)
	}
	if len(c.List()) != 0 {
		t.Error("a computer is in the list")
	}

	// A list that cannot be read is not replaced.
	path := filepath.Join(folder, "hosts.json")
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	broken := NewComputers(ComputersConfig{Folder: hostkeys.Vault(folder), Open: a.open, OnChange: func() {}})
	if broken.Start() == nil {
		t.Error("no error")
	}
	if _, err := broken.Add(t.Context(), "x", "desktop", func(string) {}); err == nil {
		t.Error("added")
	}
	if body, _ := os.ReadFile(path); string(body) != "{" {
		t.Errorf("%s", body)
	}
}
