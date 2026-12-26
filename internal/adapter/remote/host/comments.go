package host

import (
	"bytes"
	"errors"
	"sync"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/wire"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/shared"
	"foxterm/internal/usecase/comments"
	"foxterm/internal/usecase/sessions"
)

// The comments on the sessions of this computer are kept here, see package shared: the devices and the app
// window here read and write them through this file, which is where access is checked and anything is left
// out. They are kept outside of sessions.Manager, so that nothing that agents reach has them. Nothing of a
// comment is typed into a terminal, or written to the log.

const (
	// commentsEvery limits how often a device is told the counts.
	commentsEvery = 100 * time.Millisecond
	// commentRate is how many times a second a device can change comments, and commentBurst how many times
	// at once. commentReadRate and commentReadBurst are the same for reading them.
	commentRate      = 1
	commentBurst     = 20
	commentReadRate  = 10
	commentReadBurst = 40
)

var (
	errNoCommentSession = &api.Error{Code: api.NotFound, Message: "There is no such session on this computer."}
	errCommentsBusy     = &api.Error{Code: api.Busy, Message: "Too many requests for comments. Wait a moment."}
)

// commentKeeper has the comments of this computer for all connections and the app window here. It stays when
// remote access is turned off.
type commentKeeper struct {
	manager *sessions.Manager
	store   *comments.Store
	log     func(access.Event)

	mu            sync.Mutex
	writes, reads map[string]commentBudget // by device
}

type commentBudget struct {
	left float64
	at   time.Time
}

func newComments(manager *sessions.Manager, store *comments.Store, log func(access.Event)) *commentKeeper {
	return &commentKeeper{manager: manager, store: store, log: log, writes: map[string]commentBudget{}, reads: map[string]commentBudget{}}
}

// allow reports whether a device may ask for something now, with one of the two maps.
func (m *commentKeeper) allow(budgets map[string]commentBudget, device string, rate, burst float64) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := budgets[device]
	now := time.Now()
	if !ok {
		b.left = burst
	} else {
		b.left = min(burst, b.left+now.Sub(b.at).Seconds()*rate)
	}
	allowed := b.left >= 1
	if allowed {
		b.left--
	}
	b.at = now
	budgets[device] = b
	return allowed
}

// commentUser is who reads or writes: a device, or the app window here.
type commentUser struct {
	author shared.Author
	owner  bool
	// event is the start of the log entry about what they do.
	event access.Event
	may   func(project string) bool
}

// at returns where the comments of a terminal are, for package shared, and puts the names into e. It
// answers the same for a project that the user may not see as for a terminal that does not exist.
func (m *commentKeeper) at(terminal string, u commentUser, e *access.Event) shared.Where {
	return func() (shared.CommentKey, error) {
		for _, p := range m.manager.Projects() {
			for _, t := range p.Terminals {
				if t.ID == terminal && u.may(p.ID) {
					e.Project, e.Terminal = p.Name, t.Name
					return shared.CommentKey{Project: p.ID, Terminal: t.Name}, nil
				}
			}
		}
		return shared.CommentKey{}, errNoCommentSession
	}
}

// commentError adds the code that the client reacts to.
func commentError(err error) error {
	switch {
	case errors.Is(err, shared.ErrNoComment):
		return &api.Error{Code: api.NotFound, Message: err.Error()}
	case errors.Is(err, shared.ErrNotYours):
		return &api.Error{Code: api.NoRight, Message: err.Error()}
	}
	return err
}

func (m *commentKeeper) list(terminal string, u commentUser) (api.CommentThreads, error) {
	var e access.Event
	threads, err := m.store.List(m.at(terminal, u, &e))
	out := api.CommentThreads{Threads: []api.CommentThread{}}
	if err != nil {
		return out, commentError(err)
	}
	who := func(a shared.Author) api.CommentWriter {
		return api.CommentWriter{Person: api.Person{ID: a.Person, Name: a.Name}, Device: a.DeviceName, You: a.Device == u.author.Device && a.Person == u.author.Person}
	}
	for _, t := range threads {
		one := api.CommentThread{ID: t.ID, Quote: t.Quote, Resolved: t.Resolved, Comments: []api.Comment{}}
		if t.ResolvedBy != nil {
			by := who(*t.ResolvedBy)
			one.ResolvedBy = &by
		}
		for _, c := range t.Comments {
			one.Comments = append(one.Comments, api.Comment{ID: c.ID, Author: who(c.Author), At: c.At.UnixMilli(), Text: c.Text,
				Deleted: c.Deleted, MayDelete: !c.Deleted && (u.owner || c.Author.Person == u.author.Person)})
		}
		out.Threads = append(out.Threads, one)
	}
	return out, nil
}

func (m *commentKeeper) add(a api.CommentAddArgs, u commentUser) error {
	e := u.event
	if err := m.store.Add(m.at(a.Terminal, u, &e), a.Thread, a.Quote, a.Text, u.author); err != nil {
		return commentError(err)
	}
	e.Event = "comment-add"
	if a.Thread != "" {
		e.Event = "comment-reply"
	}
	m.log(e)
	return nil
}

func (m *commentKeeper) resolve(a api.CommentResolveArgs, u commentUser) error {
	e := u.event
	changed, err := m.store.Resolve(m.at(a.Terminal, u, &e), a.Thread, a.Resolved, u.author)
	if err != nil {
		return commentError(err)
	}
	if changed {
		e.Event = "comment-reopen"
		if a.Resolved {
			e.Event = "comment-resolve"
		}
		m.log(e)
	}
	return nil
}

func (m *commentKeeper) delete(a api.CommentDeleteArgs, u commentUser) error {
	e := u.event
	if err := m.store.Delete(m.at(a.Terminal, u, &e), a.Thread, a.Comment, u.author, u.owner); err != nil {
		return commentError(err)
	}
	e.Event = "comment-delete"
	m.log(e)
	return nil
}

// counts returns the terminals that have comments, of the projects that may can see.
func (m *commentKeeper) counts(may func(project string) bool) api.CommentCountList {
	out := api.CommentCountList{Terminals: []api.CommentCount{}}
	for _, p := range m.manager.Projects() {
		if !may(p.ID) {
			continue
		}
		for _, t := range p.Terminals {
			if open, version := m.store.Count(shared.CommentKey{Project: p.ID, Terminal: t.Name}); version != 0 {
				out.Terminals = append(out.Terminals, api.CommentCount{Terminal: t.ID, Open: open, Version: version})
			}
		}
	}
	return out
}

// The app window here is like a device of the owner that may see everything.

func (m *commentKeeper) window() commentUser {
	return commentUser{author: shared.Author{Person: api.OwnerID}, owner: true,
		event: access.Event{Result: "ok", Person: string(access.Owner)}, may: everyProject}
}

// commentsChanged has the counts sent again to whom they have changed for. The caller holds no lock.
func (s *Server) commentsChanged() {
	s.mu.Lock()
	for _, c := range s.conns {
		wake(c.comments.wake)
	}
	s.mu.Unlock()
}

// The operations of a device.

// commentsFeed is what a connection keeps to tell the device the counts.
type commentsFeed struct {
	wake   chan struct{}
	asked  bool   // the client has asked for them; protected by conn.mu
	queued bool   // they wait to be written; protected by conn.mu
	sent   []byte // the last ones, only for the goroutine that writes
}

func (c *conn) commentUser() commentUser {
	person := c.server.identify(c.device)
	u := commentUser{author: shared.Author{Person: apiPerson(person).ID, Name: apiPerson(person).Name, Device: c.device},
		owner: person.Owner(), event: c.by(), may: c.maySee}
	if d, ok := c.server.cfg.Access.Device(c.device); ok {
		u.author.DeviceName = access.CleanName(d.Name)
	}
	return u
}

func (c *conn) commentCounts(struct{}) (any, error) {
	c.mu.Lock()
	c.comments.asked = true
	c.mu.Unlock()
	wake(c.comments.wake)
	return struct{}{}, nil
}

func (c *conn) commentList(a api.OfTerminal) (any, error) {
	m := c.server.comments
	if !m.allow(m.reads, c.device, commentReadRate, commentReadBurst) {
		return nil, errCommentsBusy
	}
	return m.list(a.Terminal, c.commentUser())
}

// commentChange is for the operations that change comments.
func commentChange[A any](c *conn, a A, change func(*commentKeeper, A, commentUser) error) (any, error) {
	m := c.server.comments
	if c.ctx.Err() != nil {
		return nil, errAnswerLater
	}
	if !m.allow(m.writes, c.device, commentRate, commentBurst) {
		return nil, errCommentsBusy
	}
	err := change(m, a, c.commentUser())
	// A client checks the length before it sends.
	if errors.Is(err, shared.ErrCommentSize) {
		return c.cutOff(api.CommentAdd, "too long")
	}
	if err != nil {
		return nil, err
	}
	c.server.commentsChanged()
	c.server.cfg.OnComments()
	return struct{}{}, nil
}

func (c *conn) commentAdd(a api.CommentAddArgs) (any, error) {
	return commentChange(c, a, (*commentKeeper).add)
}

func (c *conn) commentResolve(a api.CommentResolveArgs) (any, error) {
	return commentChange(c, a, (*commentKeeper).resolve)
}

func (c *conn) commentDelete(a api.CommentDeleteArgs) (any, error) {
	return commentChange(c, a, (*commentKeeper).delete)
}

// sendComments sends the counts after every change, once the client has asked for them. At most one message
// is on its way to the writer, and it has what is true when it is written.
func (c *conn) sendComments() {
	for {
		select {
		case <-c.comments.wake:
		case <-c.done:
			return
		}
		c.mu.Lock()
		send := c.comments.asked && !c.comments.queued
		c.comments.queued = c.comments.queued || send
		c.mu.Unlock()
		if !send {
			continue
		}
		if !c.send(c.first, c.writeComments) {
			return
		}
		select {
		case <-time.After(commentsEvery):
		case <-c.done:
			return
		}
	}
}

// writeComments is only called by the goroutine that writes.
func (c *conn) writeComments(w *wire.Writer) error {
	c.mu.Lock()
	c.comments.queued = false
	c.mu.Unlock()
	if c.server.cfg.Access.Can(c.device, api.CommentCounts) != nil {
		return nil
	}
	data := marshal(c.server.comments.counts(c.maySee))
	if bytes.Equal(data, c.comments.sent) || len(data) > wire.MaxToClient/2 {
		return nil
	}
	c.comments.sent = data
	return w.JSON(api.Message{Event: api.CommentsChanged, Data: data})
}
