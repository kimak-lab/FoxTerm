// Package control connects the mcp and hook processes to the app over a Unix socket.
package control

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"foxterm/internal/session"
)

// ErrNotRunning means the app is not running.
var ErrNotRunning = errors.New("The FoxTerm app is not running.")

// errOldApp means the running app does not know the requested operation.
var errOldApp = errors.New("The running app is an older version without support for this. Ask the user to update or restart it.")

// StorePath returns the location of the project list, separate for each instance.
func StorePath() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, instance(), "projects.json"), nil
}

const socketName = "control.sock"

func instance() string {
	return cmp.Or(os.Getenv("FOXTERM_SOCKET"), "foxterm")
}

// SocketPath returns the location of the socket, in a folder only its owner can open.
func SocketPath() (string, error) {
	dir, err := socketFolder()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return filepath.Join(dir, socketName), nil
}

// FindSockets returns the locations of the socket and of the one for other computers, without
// creating anything. The app only opens the second one while remote access is on.
func FindSockets() (control, remote string, err error) {
	dir, err := socketFolder()
	return filepath.Join(dir, socketName), filepath.Join(dir, "remote.sock"), err
}

func socketFolder() (string, error) {
	base := cmp.Or(os.Getenv("XDG_RUNTIME_DIR"), runtimeDir())
	if base == "" {
		cache, err := os.UserCacheDir()
		if err != nil {
			return "", err
		}
		base = cache
	}
	return filepath.Join(base, instance()), nil
}

// Listen takes the single-instance lock and then opens the socket. ok is false if
// another instance already holds the lock.
func Listen(path string) (l net.Listener, ok bool, err error) {
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false, err
	}
	if ok, err := tryLock(lock); !ok {
		lock.Close()
		return nil, false, err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		lock.Close()
		return nil, false, err
	}
	l, err = net.Listen("unix", path)
	if err != nil {
		lock.Close()
		return nil, false, err
	}
	return &lockedListener{l, lock}, true, nil
}

// lockedListener holds the single-instance lock while the socket is open.
type lockedListener struct {
	net.Listener
	lock *os.File
}

func (l *lockedListener) Close() error {
	return errors.Join(l.Listener.Close(), l.lock.Close())
}

type request struct {
	session.StartOptions
	ID      string        `json:"id,omitempty"`
	NewName string        `json:"newName,omitempty"`
	Text    string        `json:"text,omitempty"`
	Keys    []string      `json:"keys,omitempty"`
	History int           `json:"history,omitempty"`
	Timeout time.Duration `json:"timeout,omitempty"`
	Pids    []int         `json:"pids,omitempty"`
	Event   session.Event `json:"event"`
}

type response struct {
	Info     session.Info      `json:"info"`
	Project  session.Project   `json:"project,omitzero"`
	Projects []session.Project `json:"projects,omitempty"`
	List     []session.Info    `json:"list,omitempty"`
	Screen   string            `json:"screen,omitempty"`
	Child    bool              `json:"child,omitempty"`
	Error    string            `json:"error,omitempty"`
}

// Serve handles requests until the listener is closed. show is called when the app is opened again.
func Serve(l net.Listener, m *session.Manager, show func()) error {
	mux := http.NewServeMux()
	handle := func(op string, fn func(context.Context, request, *response) error) {
		mux.HandleFunc("POST /"+op, func(w http.ResponseWriter, r *http.Request) {
			var in request
			var out response
			err := json.NewDecoder(r.Body).Decode(&in)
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
	handle("create-project", func(_ context.Context, in request, out *response) (err error) {
		out.Project, err = m.CreateProject(in.Name, in.Cwd)
		return err
	})
	handle("list-projects", func(_ context.Context, _ request, out *response) error {
		out.Projects = m.Projects()
		return nil
	})
	handle("update-project", func(_ context.Context, in request, out *response) (err error) {
		out.Project, err = m.UpdateProject(in.Name, in.NewName, in.Cwd)
		return err
	})
	handle("delete-project", func(_ context.Context, in request, _ *response) error {
		return m.DeleteProject(in.Name)
	})
	handle("start", func(ctx context.Context, in request, out *response) (err error) {
		// Clients from before Codex was supported send no kind.
		if in.Kind = cmp.Or(in.Kind, session.Claude); !in.Kind.IsAgent() {
			return errors.New("Only the user may open this type of terminal, in the app window.")
		}
		if in.PermissionMode == session.AutoMode || in.PermissionMode == session.DefaultMode {
			return fmt.Errorf("Only the user may choose the %s permission mode, in the app window.", in.PermissionMode)
		}
		// Applied after the check above: the settings may choose auto or default, an agent may not.
		i, err := m.Start(m.WithPreset(in.StartOptions))
		if err != nil {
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
	handle("list", func(_ context.Context, _ request, out *response) error {
		out.List = m.List()
		return nil
	})
	handle("stop", func(_ context.Context, in request, out *response) (err error) {
		out.Info, err = m.Stop(in.Name)
		return err
	})
	handle("hook", func(_ context.Context, in request, _ *response) error {
		return m.Hook(in.ID, in.Event)
	})
	handle("in-child", func(_ context.Context, in request, out *response) error {
		out.Child = m.HasAgent(in.Pids)
		return nil
	})
	handle("show", func(context.Context, request, *response) error {
		show()
		return nil
	})
	return http.Serve(l, mux)
}

// Client calls the running app.
type Client struct {
	http http.Client
}

func NewClient(path string) *Client {
	return &Client{http.Client{Transport: &http.Transport{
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

// CreateProject registers a folder as a project. An empty name is derived from the folder name.
func (c *Client) CreateProject(ctx context.Context, name, path string) (session.Project, error) {
	r, err := c.call(ctx, "create-project", request{StartOptions: session.StartOptions{Name: name, Cwd: path}})
	return r.Project, err
}

func (c *Client) Projects(ctx context.Context) ([]session.Project, error) {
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

func (c *Client) Start(ctx context.Context, o session.StartOptions) (session.Info, error) {
	r, err := c.call(ctx, "start", request{StartOptions: o})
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

func (c *Client) List(ctx context.Context) ([]session.Info, error) {
	r, err := c.call(ctx, "list", request{})
	return r.List, err
}

func (c *Client) Stop(ctx context.Context, name string) (session.Info, error) {
	r, err := c.call(ctx, "stop", named(name))
	return r.Info, err
}

func (c *Client) Hook(ctx context.Context, id string, e session.Event) error {
	_, err := c.call(ctx, "hook", request{ID: id, Event: e})
	return err
}

// InChild reports whether one of the processes is a session of the app. It is false if the app is not
// running or too old to tell.
func (c *Client) InChild(ctx context.Context, pids []int) bool {
	r, err := c.call(ctx, "in-child", request{Pids: pids})
	return err == nil && r.Child
}

func (c *Client) Show(ctx context.Context) error {
	_, err := c.call(ctx, "show", request{})
	return err
}
