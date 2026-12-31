package checks

import (
	"errors"
	"io"
	"io/fs"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"foxterm/internal/domain/checks"
	"foxterm/internal/domain/session"
)

type file struct {
	body   []byte
	aside  bool
	broken error
}

func (f *file) Read() ([]byte, error) {
	if f.body == nil {
		return nil, fs.ErrNotExist
	}
	return f.body, nil
}
func (f *file) Write(body []byte) error {
	if f.broken == nil {
		f.body = body
	}
	return f.broken
}
func (f *file) SetAside() (string, error) { f.aside = true; return "aside", nil }

type folders map[string]string // links and where they lead

func (folders) Check(path string) error {
	if strings.Contains(path, "gone") {
		return errors.New("gone")
	}
	return nil
}
func (folders) Gone(string) bool { return false }
func (f folders) Resolve(path string) (string, error) {
	if to, ok := f[path]; ok {
		return to, nil
	}
	return path, nil
}

type process struct {
	folder, command string
	out             io.Writer
	exit            chan int
	once            sync.Once
}

func (p *process) Wait() (int, error) { return <-p.exit, nil }
func (p *process) end(code int)       { p.once.Do(func() { p.exit <- code }) }
func (p *process) Kill()              { p.end(-1) }

type world struct {
	*Service
	file     *file
	projects []session.Project
	started  []*process
	locked   error
	fail     error
}

func (w *world) Start(folder, command string, out io.Writer) (checks.Process, error) {
	if w.fail != nil {
		return nil, w.fail
	}
	p := &process{folder: folder, command: command, out: out, exit: make(chan int, 1)}
	w.started = append(w.started, p)
	return p, nil
}

func (w *world) last() *process { return w.started[len(w.started)-1] }

// result is the one that a session shows.
func (w *world) result(t *testing.T, terminal string) checks.Result {
	t.Helper()
	synctest.Wait()
	for _, r := range w.Overview().Results {
		for _, id := range r.Terminals {
			if id == terminal {
				return r
			}
		}
	}
	return checks.Result{}
}

func (w *world) terminal(id string) *session.Info {
	for _, p := range w.projects {
		for i := range p.Terminals {
			if p.Terminals[i].ID == id {
				return &p.Terminals[i]
			}
		}
	}
	return nil
}

func (w *world) run(t *testing.T, terminal string) *process {
	t.Helper()
	synctest.Wait() // for the last one to end
	if err := w.Run(terminal); err != nil {
		t.Fatal(err)
	}
	return w.last()
}

func agent(id, project, cwd string) session.Info {
	return session.Info{ID: id, ProjectID: project, Kind: session.Claude, Cwd: cwd, Status: session.Idle}
}

// newWorld has a project "shop" with a check. Two of its sessions share a folder, one of them through a link.
func newWorld(t *testing.T) *world {
	t.Helper()
	shell, origin := agent("shell", "shop", "/shop"), agent("origin", "shop", "/shop")
	shell.Kind, origin.Origin = session.Shell, &session.Origin{Device: "x"}
	w := &world{file: &file{}, projects: []session.Project{
		{ID: "shop", Path: "/shop", Terminals: []session.Info{
			agent("a", "shop", "/shop"), agent("b", "shop", "/link"), agent("tree", "shop", "/trees/1"), agent("sub", "shop", "/shop/web"),
			shell, origin,
		}},
		{ID: "other", Path: "/other", Terminals: []session.Info{agent("o", "other", "/other")}},
	}}
	w.Service = New(w.config())
	if err := w.Save("shop", checks.Settings{Command: "npm test", Minutes: 2}); err != nil {
		t.Fatal(err)
	}
	return w
}

func (w *world) config() Config {
	return Config{
		File: w.file, Runner: w, Folders: folders{"/link": "/shop"}, OnChange: func() {},
		Projects: func() []session.Project { return w.projects }, Locked: func() error { return w.locked },
	}
}

func TestResults(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		p := w.run(t, "a")
		if p.folder != "/shop" || p.command != "npm test" {
			t.Errorf("runs %q in %q", p.command, p.folder)
		}
		if r := w.result(t, "a"); r.State != checks.Running || r.Stale || !r.Ended.IsZero() {
			t.Errorf("%+v", r)
		}
		if w.Run("a") == nil || w.Run("b") == nil {
			t.Error("two checks run in one folder")
		}
		_, _ = io.WriteString(p.out, "\x1b[32mgood\x1b[0m\n")
		p.end(0)
		// The session in the same folder shares the result, the others have none.
		if a, b := w.result(t, "a"), w.result(t, "b"); a.State != checks.Passed || b.State != checks.Passed || len(a.Terminals) != 2 {
			t.Errorf("%+v, %+v", a, b)
		}
		for _, id := range []string{"tree", "sub", "shell", "origin", "o"} {
			if r := w.result(t, id); r.State != "" {
				t.Errorf("%s: %+v", id, r)
			}
		}
		if out, err := w.Output("b"); err != nil || out.Text != "good\n" || out.Cut {
			t.Errorf("%+v, %v", out, err)
		}
		if p := w.run(t, "tree"); p.folder != "/trees/1" {
			t.Errorf("a session in a worktree is checked in %q", p.folder)
		}
		w.last().end(3)
		if r := w.result(t, "tree"); r.State != checks.Failed || r.Code != 3 {
			t.Errorf("%+v", r)
		}
	})
}

func TestStopped(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.run(t, "a")
		if err := w.Cancel("b"); err != nil {
			t.Fatal(err)
		}
		if r := w.result(t, "a"); r.State != checks.Canceled {
			t.Errorf("%+v", r)
		}
		w.run(t, "a")
		time.Sleep(119 * time.Second)
		if r := w.result(t, "a"); r.State != checks.Running {
			t.Errorf("before the time is up: %+v", r)
		}
		time.Sleep(2 * time.Second)
		if r := w.result(t, "a"); r.State != checks.TimedOut {
			t.Errorf("%+v", r)
		}
		w.run(t, "a")
		w.Close()
		if r := w.result(t, "a"); r.State != checks.Canceled || w.Run("a") == nil {
			t.Errorf("after closing: %+v", r)
		}
	})
}

func TestStale(t *testing.T) {
	for name, change := range map[string]func(w *world){
		"a turn has begun":           func(w *world) { w.terminal("a").Status = session.Working },
		"it asks":                    func(w *world) { w.terminal("b").Status = session.Permission },
		"a short turn was missed":    func(w *world) { w.terminal("a").Turn = &session.Turn{Number: 1} },
		"in a folder inside":         func(w *world) { w.terminal("sub").Status = session.Working },
		"by an agent from elsewhere": func(w *world) { w.terminal("origin").Status = session.Working },
	} {
		synctest.Test(t, func(t *testing.T) {
			w := newWorld(t)
			w.run(t, "a").end(0)
			w.SessionsChanged()
			if w.result(t, "a").Stale {
				t.Fatalf("%s: stale before", name)
			}
			change(w)
			w.SessionsChanged()
			w.terminal("a").Status = session.Idle
			w.SessionsChanged()
			if r := w.result(t, "a"); !r.Stale || r.State != checks.Passed {
				t.Errorf("%s: %+v", name, r)
			}
		})
	}
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.terminal("a").Turn = &session.Turn{Number: 4}
		w.run(t, "a").end(0)
		for _, id := range []string{"tree", "o", "shell"} {
			w.terminal(id).Status = session.Working
		}
		w.SessionsChanged()
		if w.result(t, "a").Stale {
			t.Error("work elsewhere counts")
		}
		// While an agent works, the files are not finished.
		w.run(t, "tree").end(0)
		if !w.result(t, "tree").Stale {
			t.Error("a check during a turn counts for its end")
		}
	})
}

func TestRefused(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		for _, id := range []string{"o", "shell", "origin", "none"} {
			if w.Run(id) == nil {
				t.Errorf("%s was checked", id)
			}
		}
		if err := w.Run("o"); !errors.Is(err, checks.ErrNoCheck) {
			t.Error(err)
		}
		w.run(t, "a").end(0)
		synctest.Wait()
		w.fail = errors.New("no shell")
		if err := w.Run("a"); !errors.Is(err, w.fail) || w.result(t, "a").State != checks.Passed {
			t.Errorf("%v", err)
		}
		w.fail = nil
		w.terminal("tree").Cwd = "/gone"
		if w.Run("tree") == nil {
			t.Error("runs in a folder that is gone")
		}
		p := w.run(t, "a")
		w.locked = errors.New("locked")
		if _, err := w.Output("a"); !errors.Is(err, w.locked) || !errors.Is(w.Run("tree"), w.locked) || !errors.Is(w.Save("shop", checks.Settings{}), w.locked) {
			t.Error("works while FoxTerm is locked")
		}
		p.end(0) // what runs goes on
		if r := w.result(t, "a"); r.State != checks.Passed {
			t.Errorf("%+v", r)
		}
		if len(w.started) != 2 {
			t.Errorf("started %d", len(w.started))
		}
	})
}

func TestSettings(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		if w.Save("none", checks.Settings{Command: "x"}) == nil || w.Save("shop", checks.Settings{Command: "a\nb"}) == nil {
			t.Error("saved")
		}
		again := New(w.config())
		if got := again.Overview().Projects; len(got) != 1 || got["shop"] != (checks.Settings{Command: "npm test", Minutes: 2}) {
			t.Errorf("read %+v", got)
		}
		w.run(t, "a").end(0)
		if err := w.Save("shop", checks.Settings{Command: "npm test", Minutes: 9}); err != nil || w.result(t, "a").State != checks.Passed {
			t.Errorf("the result is gone after another time: %v", err)
		}
		w.run(t, "a")
		if err := w.Save("shop", checks.Settings{Command: "make"}); err != nil || w.result(t, "a").State != "" {
			t.Errorf("a result of another command stays: %v", err)
		}
		w.file.broken = errors.New("full")
		if err := w.Save("shop", checks.Settings{}); !errors.Is(err, w.file.broken) || w.Overview().Projects["shop"].Command != "make" {
			t.Error("forgot a check that could not be removed")
		}
		w.file.broken = nil
		w.run(t, "a").end(0)
		w.ProjectRemoved("shop")
		if o := w.Overview(); len(o.Projects) != 0 || len(o.Results) != 0 || strings.Contains(string(w.file.body), "make") {
			t.Errorf("%+v, %s", o, w.file.body)
		}
	})
	w := &world{file: &file{body: []byte("{")}}
	if s := New(w.config()); !w.file.aside || len(s.Overview().Projects) != 0 {
		t.Error("a corrupt file is not kept")
	}
	var none *Service
	none.SessionsChanged()
	none.ProjectRemoved("x")
}

// Nobody would see the result, or could cancel it.
func TestSessionClosed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.run(t, "a")
		w.projects[0].Terminals = w.projects[0].Terminals[1:]
		w.SessionsChanged()
		if r := w.result(t, "b"); r.State != checks.Running {
			t.Errorf("another session is still there: %+v", r)
		}
		w.projects[0].Terminals = w.projects[0].Terminals[1:]
		w.SessionsChanged()
		synctest.Wait()
		w.mu.Lock()
		defer w.mu.Unlock()
		if len(w.runs) != 0 {
			t.Error("the check goes on")
		}
	})
}

func TestTail(t *testing.T) {
	var out tail
	for range 5 {
		_, _ = out.Write([]byte(strings.Repeat("x", checks.MaxOutput/2)))
	}
	_, _ = out.Write([]byte("end"))
	if body, cut := out.read(); !cut || len(body) != checks.MaxOutput || !strings.HasSuffix(string(body), "xend") {
		t.Errorf("%d, %t", len(body), cut)
	}
}
