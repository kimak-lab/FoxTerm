package sessions_test

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"foxterm/internal/domain/session"
	"foxterm/internal/fakecli"
	"foxterm/internal/usecase/sessions"
)

// browsers stands in for what gives sessions a browser: it allows the project with the name "allowed".
type browsers struct {
	a      *app
	folder string

	mu sync.Mutex
	// asked has what was asked about, and open counts the servers that have not been closed.
	asked        []session.Info
	open, closed int
	nothing      bool
	problem      error
}

func (b *browsers) server(i session.Info) (*session.MCPServer, error) {
	// The real one reads the projects too, which takes the lock of the manager.
	b.a.Projects()
	b.mu.Lock()
	defer b.mu.Unlock()
	b.asked = append(b.asked, i)
	if i.Project != "allowed" || b.nothing {
		return nil, nil
	}
	if b.problem != nil {
		return nil, b.problem
	}
	b.open++
	var once sync.Once
	return &session.MCPServer{
		Name: "foxterm-browser", Command: "/node", Args: []string{"/tools.js"}, Env: map[string]string{"TMPDIR": "/t"}, Folder: b.folder,
		Tools: []string{"click"},
		Close: func() {
			once.Do(func() {
				b.mu.Lock()
				defer b.mu.Unlock()
				b.open--
				b.closed++
			})
		},
	}, nil
}

func (b *browsers) state() (asked []session.Info, open, closed int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.asked), b.open, b.closed
}

func (b *browsers) awaitClosed(t *testing.T, want int) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		_, open, closed := b.state()
		if open == 0 && closed == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("after the program ended: %d open, %d closed", open, closed)
		}
	}
}

func (b *browsers) set(change func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	change()
}

func browserApp(t *testing.T) (*app, *browsers, session.Project) {
	t.Helper()
	b := &browsers{folder: t.TempDir()}
	a := newApp(t, func(c *sessions.Config) { c.Browser = b.server })
	b.a = a
	p, err := a.CreateProject("allowed", a.cwd)
	if err != nil {
		t.Fatal(err)
	}
	return a, b, p
}

// servers asks the fake CLI what it was given.
func (a *app) servers(i session.Info) (out fakecli.MCPServers) {
	a.t.Helper()
	before := 0
	for _, now := range a.terminals() {
		if now.ID == i.ID && now.Turn != nil {
			before = now.Turn.Number
		}
	}
	a.enter(i, fakecli.MCPQuestion)
	got := a.until(i, "answer", func(i session.Info) bool { return i.Turn != nil && i.Turn.Number > before && i.Status == session.Idle })
	if err := json.Unmarshal([]byte(got.LastMessage), &out); err != nil {
		a.t.Fatal(got.LastMessage, err)
	}
	return out
}

// allowsMessages is the rule that every session of Claude Code has.
const allowsMessages = "mcp__foxterm__send_message"

func given(s fakecli.MCPServers) bool {
	return len(s.Servers) > 0 || len(s.Allow) > 0 && !slices.Equal(s.Allow, []string{allowsMessages}) || len(s.Options) > 0
}

func (a *app) start(o session.StartOptions) session.Info {
	a.t.Helper()
	i, err := a.Start(o)
	if err != nil {
		a.t.Fatal(err)
	}
	a.ready(i)
	return i
}

// Only a session that is allowed is told of the browser, when it opens, and it is taken back when its
// program ends.
func TestBrowserOfASession(t *testing.T) {
	for _, kind := range []session.Kind{session.Claude, session.Codex} {
		t.Run(string(kind), func(t *testing.T) {
			t.Parallel()
			a, b, p := browserApp(t)
			i := a.start(session.StartOptions{ProjectID: p.ID, Kind: kind})
			got := a.servers(i)
			if kind == session.Claude {
				if s := got.Servers["foxterm-browser"]; len(got.Servers) != 1 || s.Command != "/node" || s.Env["TMPDIR"] != "/t" ||
					!slices.Equal(got.Allow, []string{allowsMessages, "mcp__foxterm-browser__click"}) || got.Strict {
					t.Errorf("%+v", got)
				}
			} else if len(got.Options) != 4 || got.Options[3] != `mcp_servers.foxterm-browser.default_tools_approval_mode="approve"` {
				t.Errorf("%q", got.Options)
			}
			asked, open, _ := b.state()
			want := session.Info{ID: i.ID, ProjectID: p.ID, Project: "allowed", Kind: kind, Name: string(kind), Cwd: a.cwd}
			if len(asked) != 1 || open != 1 || asked[0].ID != want.ID || asked[0].ProjectID != want.ProjectID || asked[0].Kind != kind ||
				asked[0].Name != want.Name || asked[0].Cwd != want.Cwd || asked[0].Origin != nil {
				t.Errorf("asked %+v, %d open", asked, open)
			}

			// Another project is not allowed.
			other, err := a.CreateProject("other", t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if got := a.servers(a.start(session.StartOptions{ProjectID: other.ID, Kind: kind})); given(got) {
				t.Errorf("another project: %+v", got)
			}
			// Also a shell in the allowed project is not asked about, nor is a session that opens its own
			// project.
			before, _, _ := b.state()
			a.start(session.StartOptions{ProjectID: p.ID, Kind: session.Shell})
			if got := a.servers(a.start(session.StartOptions{Cwd: t.TempDir(), Kind: kind})); given(got) {
				t.Errorf("a new project: %+v", got)
			}
			if now, _, _ := b.state(); len(now) != len(before) {
				t.Errorf("asked about %+v", now[len(before):])
			}

			// The end of the program takes the browser back, and reopening gives a new one.
			a.enter(i, "/exit")
			// Claude Code says that the session has ended before its program does.
			b.awaitClosed(t, 1)
			i, err = a.Open(i.ID)
			if err != nil {
				t.Fatal(err)
			}
			a.ready(i)
			if got := a.servers(i); !given(got) {
				t.Errorf("continued conversation: %+v", got)
			}
			if asked, open, _ := b.state(); open != 1 || asked[len(asked)-1].ID != i.ID {
				t.Errorf("%d open, asked %+v", open, asked)
			}
			// So does closing the terminal.
			if err := a.Remove(i.ID); err != nil {
				t.Fatal(err)
			}
			if _, open, closed := b.state(); open != 0 || closed != 2 {
				t.Errorf("after closing: %d open, %d closed", open, closed)
			}
		})
	}
}

// A session that an agent on another computer opened never gets the browser, also in an allowed project.
func TestBrowserNotForOtherComputers(t *testing.T) {
	t.Parallel()
	a, b, p := browserApp(t)
	i, err := a.StartDelegated(session.Origin{Device: "d", Name: "laptop"}, session.StartOptions{ProjectID: p.ID, Cwd: a.cwd})
	if err != nil {
		t.Fatal(err)
	}
	a.ready(i)
	if got := a.servers(i); given(got) {
		t.Errorf("%+v", got)
	}
	// Also not when the user opens it again.
	a.enter(i, "/exit")
	a.until(i, "exit", hasEnded)
	if i, err = a.Open(i.ID); err != nil {
		t.Fatal(err)
	}
	a.ready(i)
	if got := a.servers(i); given(got) {
		t.Errorf("opened again: %+v", got)
	}
	if asked, open, _ := b.state(); len(asked) != 0 || open != 0 {
		t.Errorf("asked %+v, %d open", asked, open)
	}
}

// What the user allows changes nothing for a program that runs, and a problem does not keep a session
// from opening.
func TestBrowserOfARunningSession(t *testing.T) {
	t.Parallel()
	a, b, p := browserApp(t)
	b.set(func() { b.nothing = true })
	i := a.start(session.StartOptions{ProjectID: p.ID})
	b.set(func() { b.nothing = false })
	if got := a.servers(i); given(got) {
		t.Errorf("a running session: %+v", got)
	}
	if asked, _, _ := b.state(); len(asked) != 1 {
		t.Errorf("asked %d times", len(asked))
	}

	b.set(func() { b.problem = errors.New("Node.js was not found.") })
	broken := a.start(session.StartOptions{ProjectID: p.ID})
	if got := a.servers(broken); given(got) {
		t.Errorf("with a problem: %+v", got)
	}
	a.until(broken, "problem", func(i session.Info) bool { return i.BrowserError == "Node.js was not found." })
	a.until(i, "no problem", func(i session.Info) bool { return i.BrowserError == "" })
}

// A browser that was prepared for a terminal that does not open is closed.
func TestBrowserOfATerminalThatFails(t *testing.T) {
	t.Parallel()
	a, b, p := browserApp(t)
	a.Configure(session.Options{Claude: t.TempDir() + "/missing"})
	if _, err := a.Start(session.StartOptions{ProjectID: p.ID}); err == nil || !strings.Contains(err.Error(), "Cannot run") {
		t.Fatal(err)
	}
	if asked, open, closed := b.state(); len(asked) != 1 || open != 0 || closed != 1 {
		t.Errorf("asked %d times, %d open, %d closed", len(asked), open, closed)
	}
}
