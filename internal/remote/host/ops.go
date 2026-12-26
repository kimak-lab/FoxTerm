package host

import (
	"encoding/json"
	"errors"

	"foxterm/internal/remote/api"
	"foxterm/internal/remote/wire"
	"foxterm/internal/session"
)

// op is an operation that a device can ask for. Package access decides which devices may.
type op struct {
	// ordered operations run in the order in which they arrive, so they must not take long.
	ordered bool
	// late operations are also done if they arrive late, because they change nothing.
	late bool
	// agent operations have their own limit, and are never waited for.
	agent bool
	// files operations read the files of a project. They have their own limit for each device, and are
	// never waited for, see files.go.
	files bool
	run   func(*conn, api.Request) (any, error)
}

// with decodes the arguments of an operation.
func with[A any](fn func(*conn, A) (any, error)) func(*conn, api.Request) (any, error) {
	return func(c *conn, req api.Request) (any, error) {
		var args A
		if len(req.Args) == 0 {
			req.Args = json.RawMessage("{}")
		}
		if err := wire.Decode(req.Args, &args); err != nil {
			return nil, err
		}
		return fn(c, args)
	}
}

// logged writes an operation that changes something to the log. where returns the IDs of the project
// and the terminal.
func logged[A any](name string, where func(A) (project, terminal string), fn func(*session.Manager, A) (any, error)) func(*conn, api.Request) (any, error) {
	return with(func(c *conn, args A) (any, error) {
		e := c.event(name, "ok")
		// Before it runs, because it may remove what these IDs belong to.
		e.Project, e.Terminal = c.names(where(args))
		result, err := fn(c.server.cfg.Manager, args)
		if err != nil {
			// The error can repeat what the client sent.
			e.Result = "failed"
		}
		c.server.cfg.Access.Log.Add(e)
		return result, err
	})
}

func (c *conn) names(projectID, terminalID string) (project, terminal string) {
	for _, p := range c.server.cfg.Manager.Projects() {
		if p.ID == projectID {
			project = p.Name
		}
		for _, t := range p.Terminals {
			if t.ID == terminalID {
				return p.Name, t.Name
			}
		}
	}
	return project, ""
}

func ofTerminal(a api.OfTerminal) (string, string) { return "", a.Terminal }
func ofProject(a api.ProjectArgs) (string, string) { return a.ProjectID, "" }

var ops = map[string]op{
	// The list comes as an event, so that an older one cannot arrive after a newer one.
	"projects": {late: true, run: with(func(c *conn, _ struct{}) (any, error) {
		c.mu.Lock()
		c.subscribed = true
		c.mu.Unlock()
		c.markChanged()
		return struct{}{}, nil
	})},

	"watch": {ordered: true, late: true, run: with((*conn).watch)},
	"unwatch": {ordered: true, late: true, run: with(func(c *conn, a api.OfWatch) (any, error) {
		if w := c.watched(a.Watch); w != nil {
			c.unwatch(a.Watch, w)
		}
		return struct{}{}, nil
	})},
	"input": {ordered: true, run: with(func(c *conn, a api.InputArgs) (any, error) {
		w := c.watched(a.Watch)
		if w == nil {
			return nil, errNotWatched
		}
		// Whoever types decides on the size.
		if err := c.server.cfg.Manager.TakeControl(w.terminal, w.viewer.ID()); err != nil {
			return nil, err
		}
		return struct{}{}, c.server.cfg.Manager.Input(w.terminal, a.Data, a.ConfirmID)
	})},
	"resize": {ordered: true, run: with(func(c *conn, a api.SizeArgs) (any, error) {
		w := c.watched(a.Watch)
		if w == nil {
			return nil, errNotWatched
		}
		return c.server.cfg.Manager.Resize(w.terminal, w.viewer.ID(), a.Cols, a.Rows)
	})},
	"take-control": {ordered: true, run: with(func(c *conn, a api.OfWatch) (any, error) {
		w := c.watched(a.Watch)
		if w == nil {
			return nil, errNotWatched
		}
		return struct{}{}, c.server.cfg.Manager.TakeControl(w.terminal, w.viewer.ID())
	})},
	"confirm": {ordered: true, run: logged("confirm",
		func(a api.ConfirmArgs) (string, string) { return "", a.Terminal },
		func(m *session.Manager, a api.ConfirmArgs) (any, error) {
			return struct{}{}, m.Answer(a.Terminal, a.ConfirmID, session.Answer{OK: a.OK, Shown: a.Shown, Empty: a.Empty})
		})},

	"start": {run: logged("start",
		func(a api.StartArgs) (string, string) { return a.ProjectID, "" },
		func(m *session.Manager, a api.StartArgs) (any, error) {
			if a.ProjectID == "" {
				return nil, errors.New("Choose a project.")
			}
			return m.Start(session.StartOptions{ProjectID: a.ProjectID, Kind: a.Kind, Name: a.Name, Model: a.Model, PermissionMode: a.PermissionMode})
		})},
	"open": {run: logged("open", ofTerminal, func(m *session.Manager, a api.OfTerminal) (any, error) {
		return m.Open(a.Terminal)
	})},
	"remove": {run: logged("remove", ofTerminal, func(m *session.Manager, a api.OfTerminal) (any, error) {
		return struct{}{}, m.Remove(a.Terminal)
	})},

	"create-project": {run: logged("create-project", ofProject, func(m *session.Manager, a api.ProjectArgs) (any, error) {
		return m.CreateProject(a.Name, a.Path)
	})},
	"rename-project": {run: logged("rename-project", ofProject, func(m *session.Manager, a api.ProjectArgs) (any, error) {
		return m.RenameProject(a.ProjectID, a.Name)
	})},
	"change-folder": {run: logged("change-folder", ofProject, func(m *session.Manager, a api.ProjectArgs) (any, error) {
		return m.ChangeProjectFolder(a.ProjectID, a.Path)
	})},
	"move-project": {run: logged("move-project",
		func(a api.MoveArgs) (string, string) { return a.ProjectID, "" },
		func(m *session.Manager, a api.MoveArgs) (any, error) {
			return struct{}{}, m.MoveProject(a.ProjectID, a.Before, a.Pinned)
		})},
	"remove-project": {run: logged("remove-project", ofProject, func(m *session.Manager, a api.ProjectArgs) (any, error) {
		return struct{}{}, m.RemoveProject(a.ProjectID)
	})},

	"models": {late: true, run: with(func(c *conn, a api.ModelsArgs) (any, error) {
		return c.server.cfg.Manager.Models(c.ctx, a.Kind)
	})},
	"defaults":    {late: true, run: with(func(c *conn, _ struct{}) (any, error) { return c.server.cfg.Defaults(), nil })},
	"list-folder": {late: true, run: with(func(_ *conn, a api.FolderArgs) (any, error) { return listFolder(a) })},

	api.FilesList:  {files: true, late: true, run: with((*conn).filesList)},
	api.FilesRead:  {files: true, late: true, run: with((*conn).filesRead)},
	api.FilesMore:  {files: true, late: true, run: with((*conn).filesMore)},
	api.FilesExist: {files: true, late: true, run: with((*conn).filesExist)},

	// In order, because streams are numbered in the order in which they are opened. None of them waits:
	// port-open connects and answers by itself.
	api.PortOn:     {ordered: true, run: with((*conn).portOn)},
	api.PortOff:    {ordered: true, late: true, run: with((*conn).portOff)},
	api.PortOpen:   {ordered: true, run: (*conn).portOpen},
	api.PortWindow: {ordered: true, late: true, run: with((*conn).portWindow)},
	api.PortClose:  {ordered: true, late: true, run: with((*conn).portClose)},

	"agent-list":   {agent: true, late: true, run: byAgent((*conn).agentList)},
	"agent-start":  {agent: true, run: byAgent((*conn).agentStart)},
	"agent-draft":  {agent: true, run: byAgent((*conn).agentDraft)},
	"agent-submit": {agent: true, run: byAgent((*conn).agentSubmit)},
	"agent-wait":   {agent: true, late: true, run: byAgent((*conn).agentWait)},
	"agent-read":   {agent: true, late: true, run: byAgent((*conn).agentRead)},
	"agent-stop":   {agent: true, run: byAgent((*conn).agentStop)},
}

var errNotWatched = errors.New("The terminal is no longer shown here.")

// errAnswerLater is returned by an operation that answers by itself.
var errAnswerLater = errors.New("answered later")

func (c *conn) watched(number uint32) *watch {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.watches[number]
}

func (c *conn) watch(a api.WatchArgs) (any, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.watches[a.Watch] != nil {
		return nil, errors.New("This number is in use.")
	}
	if len(c.watches) >= maxWatches {
		return nil, errors.New("Too many terminals are shown at the same time.")
	}
	viewer, err := c.server.cfg.Manager.Watch(a.Terminal, session.WatchOptions{History: history})
	if err != nil {
		return nil, err
	}
	w := &watch{terminal: a.Terminal, viewer: viewer}
	c.watches[a.Watch] = w
	c.server.work.Go(func() { c.logWatch("watch", w) })
	c.server.work.Go(func() { c.follow(a.Watch, w) })
	return api.WatchResult{Viewer: viewer.ID()}, nil
}

func (c *conn) logWatch(name string, w *watch) {
	e := c.event(name, "ok")
	e.Project, e.Terminal = c.names("", w.terminal)
	c.server.cfg.Access.Log.Add(e)
}

func (c *conn) unwatch(number uint32, w *watch) {
	c.mu.Lock()
	if c.watches[number] != w {
		c.mu.Unlock()
		return
	}
	delete(c.watches, number)
	c.mu.Unlock()
	w.viewer.Close()
	c.logWatch("unwatch", w)
}
