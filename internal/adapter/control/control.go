// Package control connects the mcp and hook processes to the app over a Unix socket.
package control

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"slices"
	"time"

	"foxterm/internal/domain/agenttools"
	"foxterm/internal/domain/bot"
	"foxterm/internal/domain/delegate"
	"foxterm/internal/domain/session"
	"foxterm/internal/domain/shown"
	"foxterm/internal/domain/wiki"
	"foxterm/internal/usecase/sessions"
)

// ErrNotRunning means the app is not running.
var ErrNotRunning = errors.New("The FoxTerm app is not running.")

// errOldApp means the running app does not know the requested operation.
var errOldApp = errors.New("The running app is an older version without support for this. Ask the user to update or restart it.")

var errNoWindow = errors.New("This FoxTerm has no window.")

var errNoOrganizations = errors.New("This FoxTerm has no organizations.")

type request struct {
	session.StartOptions
	ID      string        `json:"id,omitempty"`
	NewName string        `json:"newName,omitempty"`
	Text    string        `json:"text,omitempty"`
	Keys    []string      `json:"keys,omitempty"`
	History int           `json:"history,omitempty"`
	Timeout time.Duration `json:"timeout,omitempty"`
	// Maximize is for show-session.
	Maximize bool          `json:"maximize,omitempty"`
	Pids     []int         `json:"pids,omitempty"`
	Event    session.Event `json:"event"`
	Remote   remoteRequest `json:"remote,omitzero"`
	Wiki     wikiRequest   `json:"wiki,omitzero"`
	Caller   Caller        `json:"caller,omitzero"` // for messages
	// Tool is the one that the agent has called, or "" from a version before the user could turn them off.
	Tool agenttools.Name `json:"tool,omitempty"`
	// Organization is the name of the one that a new project belongs to.
	Organization string `json:"organization,omitempty"`
}

// Project is one in the list for agents. Its organization is not in session.Project, which other computers get too.
type Project struct {
	session.Project
	// Organization is the name of the one it belongs to, or "" if the user is not in several, or the app is an older version.
	Organization string `json:"organization,omitempty"`
}

type response struct {
	Info     session.Info    `json:"info"`
	Project  session.Project `json:"project,omitzero"`
	Projects []Project       `json:"projects,omitempty"`
	List     []session.Info  `json:"list,omitempty"`
	// Shells are the ones that agents have opened. Shell is one of them.
	Shells []session.AgentShell `json:"shells,omitempty"`
	Shell  session.AgentShell   `json:"shell,omitzero"`
	Screen string               `json:"screen,omitempty"`
	Child  bool                 `json:"child,omitempty"`
	Bot    bool                 `json:"bot,omitempty"` // it is one of a bot
	Remote remoteResponse       `json:"remote,omitzero"`
	Wiki   wikiResponse         `json:"wiki,omitzero"`
	Peers  []session.Peer       `json:"peers,omitempty"`
	Sent   session.MessageState `json:"sent,omitempty"`
	Error  string               `json:"error,omitempty"`

	Organizations []shown.Organization `json:"organizations,omitempty"`
	// Organization is the one of the project that was created.
	Organization string `json:"organization,omitempty"`
}

// whileLocked are the operations that also work while FoxTerm is locked. Agents get an error from all others, so that not even
// the names of projects leave the app.
var whileLocked = map[string]bool{"hook": true, "in-child": true, "show": true, "stop": true, "shell-stop": true, "wiki-leave": true}

// Serve handles requests until the listener is closed. bots finds the ones of this computer, or is nil. tools says which ones the user lets agents use, and nil stands for
// the defaults. remote reaches the other computers of the user,
// or is nil, and so can window, for the organizations, and pages, for their wikis. show is called when the app is opened again.
func Serve(l net.Listener, m *sessions.Manager, bots bot.Agents, remote delegate.Computers, window shown.Window, pages wiki.Agents, tools func(agenttools.Name) bool, show func()) error {
	if tools == nil {
		tools = agenttools.Choices(nil).On
	}
	if bots == nil {
		bots = noBots{}
	}
	mux := http.NewServeMux()
	handle := func(op string, fn func(context.Context, request, *response) error) {
		if !noTool[op] && !always[op] && len(toolsOf[op]) == 0 {
			panic("no tool uses " + op)
		}
		mux.HandleFunc("POST /"+op, func(w http.ResponseWriter, r *http.Request) {
			var in request
			var out response
			err := json.NewDecoder(r.Body).Decode(&in)
			if err == nil && !whileLocked[op] {
				err = m.Locked()
			}
			if err == nil {
				err = checkTool(tools, op, in.Tool)
			}
			if err == nil {
				err = fn(r.Context(), in, &out)
			}
			if err != nil {
				out = response{Error: err.Error()}
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(out)
		})
	}
	// shells reports whether agents may use the shells that they have opened. Without any tool for that, they do not hear of them.
	shells := func() bool { return slices.ContainsFunc(agenttools.InGroup(agenttools.Shells), tools) }
	created := &newProjects{m: m, window: window}
	// The operations with an organization have a name of their own, so that an older app, which would ignore it, refuses them.
	placed := func(op string, fn func(context.Context, request, *response) error) {
		handle(op, fn)
		handle(op+placedOp, fn)
	}
	placed("create-project", func(_ context.Context, in request, out *response) (err error) {
		out.Project, out.Organization, err = created.create(in.Name, in.Cwd, in.Organization)
		return err
	})
	handle("list-projects", func(_ context.Context, _ request, out *response) error {
		for _, p := range m.Projects() {
			one := Project{Project: p}
			if window != nil {
				one.Organization = window.OrganizationOf(p.ID)
			}
			out.Projects = append(out.Projects, one)
		}
		return nil
	})
	handle("update-project", func(_ context.Context, in request, out *response) (err error) {
		out.Project, err = m.UpdateProject(in.Name, in.NewName, in.Cwd)
		return err
	})
	handle("delete-project", func(_ context.Context, in request, _ *response) error {
		return m.DeleteProject(in.Name)
	})
	handle("list-organizations", func(_ context.Context, _ request, out *response) (err error) {
		if window == nil {
			return errNoOrganizations
		}
		out.Organizations, err = window.Organizations()
		return err
	})
	handle("switch-organization", func(_ context.Context, in request, out *response) error {
		if window == nil {
			return errNoOrganizations
		}
		o, err := window.ShowOrganization(in.Name)
		out.Organizations = []shown.Organization{o}
		return err
	})
	placed("start", func(ctx context.Context, in request, out *response) (err error) {
		undo, err := created.before(in.Cwd, in.Organization)
		if err != nil {
			return err
		}
		i, err := m.StartAgent(in.StartOptions)
		if err != nil {
			undo()
			return err
		}
		out.Info, err = m.WaitReady(ctx, i.Address())
		return err
	})
	handle("resume", func(ctx context.Context, in request, out *response) (err error) {
		if _, err = m.Resume(in.Name); err != nil {
			return err
		}
		out.Info, err = m.WaitReady(ctx, in.Name)
		return err
	})
	handle("rename", func(_ context.Context, in request, out *response) (err error) {
		out.Info, err = m.Rename(in.Name, in.NewName)
		return err
	})
	handle("type", func(_ context.Context, in request, out *response) (err error) {
		out.Info, err = m.Type(in.Name, in.Text)
		return err
	})
	handle("submit", func(ctx context.Context, in request, out *response) (err error) {
		out.Info, err = m.Submit(ctx, in.Name)
		return err
	})
	// An operation of its own, so that an older app, which would not look for other text, refuses it.
	handle("prompt", func(ctx context.Context, in request, out *response) (err error) {
		out.Info, err = m.Prompt(ctx, in.Name, in.Text)
		return err
	})
	// Clients from before the user had to confirm typed and submitted in one step.
	handle("send", func(context.Context, request, *response) error {
		return errors.New("This MCP server is older than the running app. Ask the user to reconnect it.")
	})
	handle("key", func(_ context.Context, in request, out *response) (err error) {
		out.Info, err = m.Key(in.Name, in.Keys)
		return err
	})
	handle("wait", func(ctx context.Context, in request, out *response) (err error) {
		out.Info, err = m.Wait(ctx, in.Name, in.Timeout)
		return err
	})
	handle("screen", func(_ context.Context, in request, out *response) (err error) {
		out.Screen, err = m.Screen(in.Name, in.History)
		return err
	})
	handle("list", func(_ context.Context, in request, out *response) error {
		// Earlier versions also use it to find out whether the app runs, so it must not fail.
		if in.Tool == "" && !tools(agenttools.List) {
			return nil
		}
		out.List = m.List()
		if shells() {
			out.Shells = m.AgentShells()
		}
		return nil
	})
	handle("stop", func(_ context.Context, in request, out *response) (err error) {
		out.Info, err = m.Stop(in.Name)
		return err
	})
	// show opens the window for another process of the app, so this has another name than its tool.
	handle("show-session", func(_ context.Context, in request, out *response) (err error) {
		if window == nil {
			return errNoWindow
		}
		out.Info, err = m.Session(in.Name)
		if err != nil && shells() {
			if s, missing := m.AgentShell(in.Name); missing == nil {
				out.Info, err = s.Info, nil
			}
		}
		if err == nil {
			window.ShowTerminal(out.Info.ProjectID, out.Info.Name, in.Maximize)
		}
		return err
	})
	placed("shell-start", func(ctx context.Context, in request, out *response) (err error) {
		undo, err := created.before(in.Cwd, in.Organization)
		if err != nil {
			return err
		}
		if out.Shell, err = m.StartShell(ctx, in.Name, in.Cwd); err != nil {
			undo()
		}
		return err
	})
	handle("shell-run", func(ctx context.Context, in request, out *response) (err error) {
		out.Shell, err = m.RunInShell(ctx, in.Name, in.Text, in.Timeout)
		return err
	})
	handle("shell-wait", func(ctx context.Context, in request, out *response) (err error) {
		out.Shell, err = m.WaitShell(ctx, in.Name, in.Timeout)
		return err
	})
	handle("shell-screen", func(_ context.Context, in request, out *response) (err error) {
		if out.Shell, err = m.AgentShell(in.Name); err == nil {
			out.Screen, err = m.ShellScreen(in.Name, in.History)
		}
		return err
	})
	handle("shell-stop", func(_ context.Context, in request, out *response) (err error) {
		out.Info, err = m.StopShell(in.Name)
		return err
	})
	handle("hook", func(_ context.Context, in request, _ *response) error {
		return m.Hook(in.ID, in.Event)
	})
	handle("in-child", func(_ context.Context, in request, out *response) error {
		_, out.Bot = bots.AgentOf(in.Pids)
		out.Child = out.Bot || m.HasAgent(in.Pids)
		return nil
	})
	handle("show", func(context.Context, request, *response) error {
		show()
		return nil
	})
	serveWiki(handle, m, bots, pages)
	serveMessages(handle, m, bots)
	if remote != nil {
		serveRemote(handle, remote)
	}
	return http.Serve(l, mux)
}

type noBots struct{}

func (noBots) AgentOf([]int) (bot.Agent, bool) { return bot.Agent{}, false }
func (noBots) Allowed(_, _, _ string) bool     { return false }
func (noBots) ChatAt(string) string            { return "" }
func (noBots) Hear(_, _, _ string) error       { return errors.New("There are no bots.") }

// Client calls the running app.
type Client struct {
	http http.Client
	who  func() Caller // see As
}

func NewClient(path string) *Client {
	return &Client{http: http.Client{Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			conn, err := new(net.Dialer).DialContext(ctx, "unix", path)
			if err != nil {
				// Windows does not say that the socket does not exist.
				if _, missing := os.Lstat(path); errors.Is(missing, os.ErrNotExist) {
					err = missing
				}
			}
			return conn, err
		},
	}}}
}

func (c *Client) call(ctx context.Context, op string, in request) (response, error) {
	in.Tool = toolFrom(ctx)
	body, err := json.Marshal(in)
	if err != nil {
		return response{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://app/"+op, bytes.NewReader(body))
	if err != nil {
		return response{}, err
	}
	res, err := c.http.Do(req)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, errRefused) {
		return response{}, ErrNotRunning
	} else if err != nil {
		return response{}, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return response{}, errOldApp
	}
	var out response
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		return response{}, fmt.Errorf("cannot read the app's response: %w", err)
	}
	if out.Error != "" {
		return response{}, errors.New(out.Error)
	}
	return out, nil
}

// placedOp ends the names of the operations that say which organization a new project belongs to.
const placedOp = "-in"

func (c *Client) callPlaced(ctx context.Context, op string, in request) (response, error) {
	if in.Organization != "" {
		op += placedOp
	}
	return c.call(ctx, op, in)
}

// CreateProject registers a folder as a project of an organization, and also returns the name of that. An empty name is
// derived from the folder name.
func (c *Client) CreateProject(ctx context.Context, name, path, organization string) (session.Project, string, error) {
	r, err := c.callPlaced(ctx, "create-project", request{StartOptions: session.StartOptions{Name: name, Cwd: path}, Organization: organization})
	return r.Project, r.Organization, err
}

func (c *Client) Projects(ctx context.Context) ([]Project, error) {
	r, err := c.call(ctx, "list-projects", request{})
	return r.Projects, err
}

// UpdateProject changes the name, the folder, or both. An empty value is left as it is.
func (c *Client) UpdateProject(ctx context.Context, name, newName, path string) (session.Project, error) {
	r, err := c.call(ctx, "update-project", request{StartOptions: session.StartOptions{Name: name, Cwd: path}, NewName: newName})
	return r.Project, err
}

// DeleteProject removes a project that has no terminals. Its folder is not touched.
func (c *Client) DeleteProject(ctx context.Context, name string) error {
	_, err := c.call(ctx, "delete-project", named(name))
	return err
}

func (c *Client) Organizations(ctx context.Context) ([]shown.Organization, error) {
	r, err := c.call(ctx, "list-organizations", request{})
	return r.Organizations, err
}

// ShowOrganization makes the window show the organization with this name.
func (c *Client) ShowOrganization(ctx context.Context, name string) (shown.Organization, error) {
	r, err := c.call(ctx, "switch-organization", named(name))
	if err != nil || len(r.Organizations) != 1 {
		return shown.Organization{}, err
	}
	return r.Organizations[0], nil
}

// Start opens a session. organization is for the project if there is none for the folder yet, and can be empty otherwise.
func (c *Client) Start(ctx context.Context, o session.StartOptions, organization string) (session.Info, error) {
	r, err := c.callPlaced(ctx, "start", request{StartOptions: o, Organization: organization})
	return r.Info, err
}

func named(name string) request { return request{StartOptions: session.StartOptions{Name: name}} }

func (c *Client) Resume(ctx context.Context, name string) (session.Info, error) {
	r, err := c.call(ctx, "resume", named(name))
	return r.Info, err
}

// Rename changes the terminal part of a session's full name.
func (c *Client) Rename(ctx context.Context, name, newName string) (session.Info, error) {
	in := named(name)
	in.NewName = newName
	r, err := c.call(ctx, "rename", in)
	return r.Info, err
}

// Type types text without submitting it.
func (c *Client) Type(ctx context.Context, name, text string) (session.Info, error) {
	in := named(name)
	in.Text = text
	r, err := c.call(ctx, "type", in)
	return r.Info, err
}

// Submit asks the user to confirm pressing Enter.
func (c *Client) Submit(ctx context.Context, name string) (session.Info, error) {
	r, err := c.call(ctx, "submit", named(name))
	return r.Info, err
}

// Prompt types text and then asks the user to confirm pressing Enter.
func (c *Client) Prompt(ctx context.Context, name, text string) (session.Info, error) {
	in := named(name)
	in.Text = text
	r, err := c.call(ctx, "prompt", in)
	return r.Info, err
}

func (c *Client) Key(ctx context.Context, name string, keys []string) (session.Info, error) {
	in := named(name)
	in.Keys = keys
	r, err := c.call(ctx, "key", in)
	return r.Info, err
}

func (c *Client) Wait(ctx context.Context, name string, timeout time.Duration) (session.Info, error) {
	in := named(name)
	in.Timeout = timeout
	r, err := c.call(ctx, "wait", in)
	return r.Info, err
}

func (c *Client) Screen(ctx context.Context, name string, history int) (string, error) {
	in := named(name)
	in.History = history
	r, err := c.call(ctx, "screen", in)
	return r.Screen, err
}

// List returns the sessions, and the shells that agents have opened if the user lets agents use them.
func (c *Client) List(ctx context.Context) ([]session.Info, []session.AgentShell, error) {
	r, err := c.call(ctx, "list", request{})
	return r.List, r.Shells, err
}

// StartShell opens a shell, with an organization as in Start.
func (c *Client) StartShell(ctx context.Context, name, cwd, organization string) (session.AgentShell, error) {
	in := named(name)
	in.Cwd, in.Organization = cwd, organization
	r, err := c.callPlaced(ctx, "shell-start", in)
	return r.Shell, err
}

// RunInShell asks the user to run a command, and waits until it is done.
func (c *Client) RunInShell(ctx context.Context, name, command string, timeout time.Duration) (session.AgentShell, error) {
	in := named(name)
	in.Text, in.Timeout = command, timeout
	r, err := c.call(ctx, "shell-run", in)
	return r.Shell, err
}

func (c *Client) WaitShell(ctx context.Context, name string, timeout time.Duration) (session.AgentShell, error) {
	in := named(name)
	in.Timeout = timeout
	r, err := c.call(ctx, "shell-wait", in)
	return r.Shell, err
}

func (c *Client) ShellScreen(ctx context.Context, name string, history int) (session.AgentShell, string, error) {
	in := named(name)
	in.History = history
	r, err := c.call(ctx, "shell-screen", in)
	return r.Shell, r.Screen, err
}

func (c *Client) StopShell(ctx context.Context, name string) error {
	_, err := c.call(ctx, "shell-stop", named(name))
	return err
}

func (c *Client) Stop(ctx context.Context, name string) (session.Info, error) {
	r, err := c.call(ctx, "stop", named(name))
	return r.Info, err
}

// ShowSession makes the window show a session, unless the user is busy there and has to agree first.
func (c *Client) ShowSession(ctx context.Context, name string, maximize bool) (session.Info, error) {
	in := named(name)
	in.Maximize = maximize
	r, err := c.call(ctx, "show-session", in)
	return r.Info, err
}

func (c *Client) Hook(ctx context.Context, id string, e session.Event) error {
	_, err := c.call(ctx, "hook", request{ID: id, Event: e})
	return err
}

// InChild reports whether one of the processes is a session of the app, and Inside also whether it is a bot. Both are false if
// the app is not running or too old to tell.
func (c *Client) InChild(ctx context.Context, pids []int) bool {
	child, _ := c.Inside(ctx, pids)
	return child
}

func (c *Client) Inside(ctx context.Context, pids []int) (child, bot bool) {
	r, err := c.call(ctx, "in-child", request{Pids: pids})
	return err == nil && r.Child, err == nil && r.Bot
}

func (c *Client) Show(ctx context.Context) error {
	_, err := c.call(ctx, "show", request{})
	return err
}
