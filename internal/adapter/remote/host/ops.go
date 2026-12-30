package host

import (
	"encoding/json"
	"errors"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/wire"
	"foxterm/internal/domain/session"
	"foxterm/internal/usecase/sessions"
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
func logged[A any](name string, where func(A) (project, terminal string), fn func(*sessions.Manager, A) (any, error)) func(*conn, api.Request) (any, error) {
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
	// Stale reports count too: a client only sends one when something changes.
	api.Presence: {ordered: true, late: true, run: with((*conn).presence)},

	// In order, so that changes are applied as they were typed, and nothing that follows a connection
	// that is cut off is done.
	api.DraftOpen:  {ordered: true, late: true, run: (*conn).draftOpen},
	api.DraftPush:  {ordered: true, run: (*conn).draftPush},
	api.DraftClose: {ordered: true, late: true, run: with((*conn).draftClose)},
	// Not late: the sender has seen what there was then.
	api.DraftSend: {ordered: true, run: (*conn).draftSend},
	api.DraftAsk:  {ordered: true, run: (*conn).draftAsk},

	// The screen, only on a connection for it. Opening it takes a while. Input is in order, and what arrives
	// much too late is refused.
	api.ScreenOpen:    {run: with((*conn).screenOpen)},
	api.ScreenClose:   {ordered: true, late: true, run: with((*conn).screenClose)},
	api.ScreenAck:     {ordered: true, late: true, run: with((*conn).screenAck)},
	api.ScreenPointer: {ordered: true, late: true, run: with((*conn).screenPointer)},
	api.ScreenControl: {ordered: true, run: with((*conn).screenControl)},
	api.ScreenInput:   {ordered: true, run: with((*conn).screenInput)},
	// The clipboard goes in one order with the input. What arrives late is still what was copied last.
	api.ScreenClipOffer:  {ordered: true, late: true, run: with((*conn).clipOffer)},
	api.ScreenClipOpen:   {ordered: true, late: true, run: (*conn).clipOpen},
	api.ScreenClipRefuse: {ordered: true, late: true, run: with((*conn).clipRefuse)},
	api.ScreenClipWindow: {ordered: true, late: true, run: with((*conn).portWindow)},
	api.ScreenClipClose:  {ordered: true, late: true, run: with((*conn).portClose)},

	// The counts come as an event, so that older ones cannot arrive after newer ones. The others save a
	// file, so they run side by side with what is typed.
	api.CommentCounts:  {ordered: true, late: true, run: with((*conn).commentCounts)},
	api.CommentList:    {late: true, run: with((*conn).commentList)},
	api.CommentAdd:     {run: with((*conn).commentAdd)},
	api.CommentResolve: {run: with((*conn).commentResolve)},
	api.CommentDelete:  {run: with((*conn).commentDelete)},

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
		// Refused while another person has control. Otherwise whoever types has it, and decides on the size.
		// Looking at a terminal or clicking it is not typing.
		if err := c.server.cfg.Manager.InputFrom(w.terminal, w.seat, w.viewer.ID(), a.Data, a.ConfirmID); err != nil {
			return nil, err
		}
		// The host tells who types from what arrives, so no client can make it up.
		if c.presenceKnown && session.Typed(a.Data) {
			c.typist.typed(w.terminal, c.server.presenceChanged)
		}
		return struct{}{}, nil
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
	api.ControlAsk: {ordered: true, run: with(func(c *conn, a api.OfWatch) (any, error) {
		w := c.watched(a.Watch)
		if w == nil {
			return nil, errNotWatched
		}
		return struct{}{}, c.server.cfg.Manager.AskControl(w.terminal, w.viewer.ID())
	})},
	api.ControlAnswer: {ordered: true, run: with(func(c *conn, a api.ControlAnswerArgs) (any, error) {
		w := c.watched(a.Watch)
		if w == nil {
			return nil, errNotWatched
		}
		return struct{}{}, c.server.cfg.Manager.AnswerControl(w.terminal, w.seat, a.Request, a.Give)
	})},
	// Answering is typing, so it is refused while another person has control.
	"confirm": {ordered: true, run: func(c *conn, req api.Request) (any, error) {
		return logged("confirm",
			func(a api.ConfirmArgs) (string, string) { return "", a.Terminal },
			func(m *sessions.Manager, a api.ConfirmArgs) (any, error) {
				return struct{}{}, m.AnswerFrom(a.Terminal, c.seat(), a.ConfirmID, session.Answer{OK: a.OK, Shown: a.Shown, Empty: a.Empty})
			})(c, req)
	}},

	"start": {run: logged("start",
		func(a api.StartArgs) (string, string) { return a.ProjectID, "" },
		func(m *sessions.Manager, a api.StartArgs) (any, error) {
			if a.ProjectID == "" {
				return nil, errors.New("Choose a project.")
			}
			return m.Start(session.StartOptions{ProjectID: a.ProjectID, Kind: a.Kind, Name: a.Name, Model: a.Model, PermissionMode: a.PermissionMode})
		})},
	"open": {run: logged("open", ofTerminal, func(m *sessions.Manager, a api.OfTerminal) (any, error) {
		return m.Open(a.Terminal)
	})},
	"remove": {run: logged("remove", ofTerminal, func(m *sessions.Manager, a api.OfTerminal) (any, error) {
		return struct{}{}, m.Remove(a.Terminal)
	})},

	"create-project": {run: logged("create-project", ofProject, func(m *sessions.Manager, a api.ProjectArgs) (any, error) {
		return m.CreateProject(a.Name, a.Path)
	})},
	"rename-project": {run: logged("rename-project", ofProject, func(m *sessions.Manager, a api.ProjectArgs) (any, error) {
		return m.RenameProject(a.ProjectID, a.Name)
	})},
	"change-folder": {run: logged("change-folder", ofProject, func(m *sessions.Manager, a api.ProjectArgs) (any, error) {
		return m.ChangeProjectFolder(a.ProjectID, a.Path)
	})},
	"move-project": {run: logged("move-project",
		func(a api.MoveArgs) (string, string) { return a.ProjectID, "" },
		func(m *sessions.Manager, a api.MoveArgs) (any, error) {
			return struct{}{}, m.MoveProject(a.ProjectID, a.Before, a.Pinned)
		})},
	"remove-project": {run: logged("remove-project", ofProject, func(m *sessions.Manager, a api.ProjectArgs) (any, error) {
		return struct{}{}, m.RemoveProject(a.ProjectID)
	})},

	api.Nearby: {late: true, run: with((*conn).nearby)},

	"models": {late: true, run: with(func(c *conn, a api.ModelsArgs) (any, error) {
		return c.server.cfg.Manager.Models(c.ctx, a.Kind)
	})},
	"defaults":    {late: true, run: with(func(c *conn, _ struct{}) (any, error) { return c.server.cfg.Defaults(), nil })},
	"list-folder": {late: true, run: with(func(c *conn, a api.FolderArgs) (any, error) { return c.server.cfg.Files.Folders(a.Path, a.Child) })},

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

	// One of these can start a program, so nothing is done late. In order, as for ports.
	api.EditorCheck:  {run: with(func(*conn, struct{}) (any, error) { return struct{}{}, nil })},
	api.EditorOn:     {ordered: true, run: with((*conn).editorOn)},
	api.EditorOpen:   {ordered: true, run: (*conn).editorOpen},
	api.EditorWindow: {ordered: true, late: true, run: with((*conn).portWindow)},
	api.EditorClose:  {ordered: true, late: true, run: with((*conn).portClose)},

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
	viewer, err := c.server.cfg.Manager.Watch(a.Terminal, sessions.WatchOptions{History: history, Seat: c.seat()})
	if err != nil {
		return nil, err
	}
	w := &watch{terminal: a.Terminal, viewer: viewer, seat: c.seat()}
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
