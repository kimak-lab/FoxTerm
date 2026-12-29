package host

import (
	"bytes"
	"cmp"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/wire"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/session"
	"foxterm/internal/domain/shared"
	"foxterm/internal/usecase/sessions"
)

// Each session of an AI CLI can have one shared draft, which this computer is the authority of, see
// package shared. The devices and the app window here write in it, and each is told what it has not seen
// yet. It is kept outside of sessions.Manager, so that nothing that agents reach has it, and only in
// memory: it is gone when the session is closed, and when the app quits.

const (
	// maxDrafts limits the memory that drafts take. Each can take about a megabyte.
	maxDrafts = 64
	// draftEvery limits how often a device is told what has changed.
	draftEvery = 50 * time.Millisecond
	// draftRate is how many times a second a device can open or change drafts, and draftBurst how many
	// times at once, after the network has held something up. An editor sends at most 10 a second.
	draftRate  = 20
	draftBurst = 40
	// draftLogAgain is how long a draft that the log says was created is not said to be created again,
	// so that typing and deleting does not fill the log.
	draftLogAgain = 10 * time.Second
	// maxAsked is how many drafts a person can wait to have sent at the same time, and maxAskedDaily how
	// often they can ask in a day.
	maxAsked      = 5
	maxAskedDaily = 50
	// maxWriters limits the names that are kept for the log of one draft.
	maxWriters = 64
)

var (
	errNoDraftSession = &api.Error{Code: api.NotFound, Message: "There is no such session on this computer."}
	errNoDraftKind    = errors.New("Only sessions of an AI CLI have a shared draft.")
	errTooManyDrafts  = errors.New("There are too many shared drafts on this computer. Close a session that has one.")
	errTooManyAsks    = errors.New("You have asked for too many drafts to be sent. Wait until they are sent.")
	errAskNothing     = errors.New("There is no text to send.")
	errAskWaits       = errors.New("A question about sending is open for this session. Ask once it is answered.")
)

// draftError adds the code that an editor reacts to.
func draftError(err error) error {
	switch {
	case errors.Is(err, shared.ErrBehind):
		return &api.Error{Code: api.Behind, Message: err.Error()}
	case errors.Is(err, shared.ErrLong):
		return &api.Error{Code: api.DraftLong, Message: err.Error()}
	case errors.Is(err, shared.ErrChanged):
		return &api.Error{Code: api.DraftChangedSince, Message: err.Error()}
	case errors.Is(err, session.ErrLeftover):
		return &api.Error{Code: api.Leftover, Message: err.Error()}
	}
	return err
}

// drafts has the shared drafts of this computer, for all connections and the app window here. It stays
// when remote access is turned off.
type drafts struct {
	manager *sessions.Manager
	log     func(access.Event)

	mu      sync.Mutex
	drafts  map[string]*sharedDraft // by terminal
	budgets map[string]draftBudget  // by device
	// guests are those who have opened a draft, by who they are. The last connection of each is enough, see check.
	guests map[string]*draftReader
	asked  map[string][]time.Time // by person, when they have asked in the last day
	max    int                    // maxDrafts, but for tests
	// typeIn is sessions.Manager.SendShared, but for tests.
	typeIn func(id string, by session.Seat, text string, empty bool, take func() error) (func() session.Unsent, error)
	// window is the app window here. onWindow is told what it has not seen, once it has opened a draft.
	window   *draftReader
	onWindow func(api.DraftState)
	emitting bool
	closed   bool
	done     chan struct{}

	count   atomic.Int32 // of drafts, to do nothing while there are none
	pruning atomic.Bool
}

type sharedDraft struct {
	draft *shared.Draft
	// The session, with the names that it had when the draft was changed last, for the log.
	projectID, project, terminal string
	subs                         map[*draftReader]*draftSub
	// logged means that the log says that the draft was created, and not that it was deleted since.
	logged   bool
	loggedAt time.Time
	// writers are who has changed the draft since it was sent last, for the log.
	writers []string
	// asks has who waits for it to be sent, without You.
	asks []api.DraftRequest
}

// draftReader is a connection, or the app window here.
type draftReader struct {
	who  string // see access.DeviceID, or api.HostWindow, or guestConn.id
	wake chan struct{}
	// mask hides who somebody is, if the reader is a guest who may not know. It is nil for the owner.
	mask func(who string, p api.Person) (string, api.Person)
	// may reports whether a guest may still write in the drafts of a project, also once they are not connected anymore. It
	// is nil for the owner.
	may func(project string) bool
}

func (r *draftReader) names(who string, p api.Person) (string, api.Person) {
	if r.mask == nil {
		return who, p
	}
	return r.mask(who, p)
}

func newDraftReader(who string) *draftReader {
	return &draftReader{who: who, wake: make(chan struct{}, 1)}
}

// draftSub is what a reader has open.
type draftSub struct {
	client string
	person api.Person
	// ready means that the answer to opening is on its way, so what follows can be sent.
	ready   bool
	version int    // the one that the reader has
	others  []byte // the cursors and requests that the reader was told last
}

type draftBudget struct {
	left float64
	at   time.Time
}

func newDrafts(manager *sessions.Manager, log func(access.Event), onWindow func(api.DraftState)) *drafts {
	return &drafts{
		manager: manager, typeIn: manager.SendShared, asked: map[string][]time.Time{}, max: maxDrafts, log: log, onWindow: onWindow, drafts: map[string]*sharedDraft{}, budgets: map[string]draftBudget{}, guests: map[string]*draftReader{},
		window: newDraftReader(api.HostWindow), done: make(chan struct{}),
	}
}

// close stops telling the app window.
func (d *drafts) close() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.closed {
		d.closed = true
		close(d.done)
	}
}

// allow reports whether a device may open or change a draft now.
func (d *drafts) allow(device string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	b, ok := d.budgets[device]
	now := time.Now()
	if !ok {
		b = draftBudget{left: draftBurst}
	} else {
		b.left = min(draftBurst, b.left+now.Sub(b.at).Seconds()*draftRate)
	}
	allowed := b.left >= 1
	if allowed {
		b.left--
	}
	b.at = now
	d.budgets[device] = b
	return allowed
}

// find returns the project of a terminal, and the terminal.
func (d *drafts) find(terminal string) (session.Project, session.Info, bool) {
	for _, p := range d.manager.Projects() {
		for _, t := range p.Terminals {
			if t.ID == terminal {
				return p, t, true
			}
		}
	}
	return session.Project{}, session.Info{}, false
}

// open starts to follow a draft for a reader. may reports whether it may see a project. ready has to be
// called once the result is on its way.
func (d *drafts) open(r *draftReader, person api.Person, a api.DraftOpenArgs, may func(project string) bool) (out api.DraftState, ready func(), err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	p, t, ok := d.find(a.Terminal)
	if !ok || !may(p.ID) {
		return out, nil, errNoDraftSession
	}
	if !t.Kind.IsAgent() {
		return out, nil, errNoDraftKind
	}
	s := d.drafts[t.ID]
	if s == nil {
		if err := d.makeRoomLocked(); err != nil {
			return out, nil, err
		}
		s = &sharedDraft{draft: shared.New(), projectID: p.ID, subs: map[*draftReader]*draftSub{}}
		d.drafts[t.ID] = s
		d.count.Store(int32(len(d.drafts)))
	}
	s.project, s.terminal = p.Name, t.Name
	if r.may != nil {
		d.guests[r.who] = r
	}
	before := ""
	if a.Draft == s.draft.ID {
		before = a.Client
	}
	client := s.draft.Join(r.who, before)
	for other, sub := range s.subs {
		// The same editor on a connection that has not ended yet, such as after another network.
		if other != r && sub.client == client {
			delete(s.subs, other)
		}
	}
	if old := s.subs[r]; old != nil && old.client != client {
		s.draft.Leave(old.client)
	}
	version := s.draft.Version()
	sub := &draftSub{client: client, person: person, version: version}
	s.subs[r] = sub
	out = api.DraftState{Terminal: t.ID, Draft: s.draft.ID, Client: client, Version: version, From: version,
		Updates: []api.DraftUpdate{}, Cursors: s.cursors(r), Asks: s.requests(r)}
	// The updates only if the editor can tell its own ones among them.
	if ups, ok := s.draft.Since(a.Version); ok && client == a.Client {
		out.From, out.Updates = a.Version, apiUpdates(ups)
	} else {
		text := s.draft.Text()
		out.Text = &text
	}
	sub.others = marshal([]any{out.Cursors, out.Asks})
	s.wakeLocked()
	return out, func() {
		d.mu.Lock()
		sub.ready = true
		d.mu.Unlock()
		wake(r.wake)
	}, nil
}

// push takes changes of an editor. by is the entry of the log about who it is.
func (d *drafts) push(r *draftReader, a api.DraftPushArgs, by access.Event, may func(project string) bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	p, t, ok := d.find(a.Terminal)
	if !ok || !may(p.ID) {
		return errNoDraftSession
	}
	s := d.drafts[t.ID]
	if s == nil || s.draft.ID != a.Draft {
		return shared.ErrBehind
	}
	if owner, ok := s.draft.Owner(a.Client); ok && owner != r.who {
		return shared.ErrInvalid
	}
	// Without having it open, the editor would not learn what has become of its changes.
	if sub := s.subs[r]; sub == nil || sub.client != a.Client {
		return shared.ErrBehind
	}
	var cursor *shared.Cursor
	if a.Cursor != nil {
		cursor = &shared.Cursor{Anchor: a.Cursor.Anchor, Head: a.Cursor.Head}
	}
	if err := s.draft.Push(r.who, a.Client, a.Version, a.Changes, cursor); err != nil {
		return err
	}
	s.project, s.terminal = p.Name, t.Name
	if name := writer(by); len(a.Changes) > 0 && len(s.writers) < maxWriters && !slices.Contains(s.writers, name) {
		s.writers = append(s.writers, name)
	}
	if s.draft.Empty() {
		d.answeredLocked(t.ID, s)
	}
	d.noteLocked(s, by)
	s.wakeLocked()
	return nil
}

// writer is how the log names who has changed a draft, or sent it.
func writer(by access.Event) string {
	if by.Device == "" {
		return by.Person
	}
	return by.Person + " (" + by.Device + ")"
}

// answeredLocked forgets who waited for a draft to be sent.
func (d *drafts) answeredLocked(terminal string, s *sharedDraft) {
	if len(s.asks) > 0 {
		s.asks = nil
		d.manager.SharedAsked(terminal, false)
	}
}

// send types a draft into its terminal, if it is still what the sender saw, see api.DraftSendArgs. seat is
// who sends it, and by the entry of the log about that. Without an error, finish has to be called, which
// does the typing and takes a moment.
func (d *drafts) send(r *draftReader, seat session.Seat, by access.Event, a api.DraftSendArgs, may func(project string) bool) (finish func() error, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	p, t, ok := d.find(a.Terminal)
	if !ok || !may(p.ID) {
		return nil, errNoDraftSession
	}
	s := d.drafts[t.ID]
	// Who sends has it open, so has seen it.
	if s == nil || s.draft.ID != a.Draft || s.subs[r] == nil {
		return nil, shared.ErrChanged
	}
	s.project, s.terminal = p.Name, t.Name
	// In one step with the checks: a change that arrives now waits for the lock, and stays in the draft.
	var text string
	typing, err := d.typeIn(t.ID, seat, a.Text, a.Empty, func() (err error) {
		text, err = s.draft.Take(a.Version, a.Text)
		return err
	})
	if err != nil {
		return nil, err
	}
	writers := s.writers
	s.writers = nil
	d.answeredLocked(t.ID, s)
	s.wakeLocked()
	by.Event, by.Project, by.ProjectID, by.Terminal, by.Writers = "draft-send", p.Name, p.ID, t.Name, writers
	return func() error {
		unsent := typing()
		d.mu.Lock()
		defer d.mu.Unlock()
		var err error
		switch unsent {
		case session.Withdrawn:
			err = errors.New("The session went on before the text could be typed, so nothing was sent. The text is in the draft again.")
		case session.Incomplete:
			err = errors.New("The session changed after the text was typed, so Enter was not pressed. The text is in the terminal, and in the draft again.")
		}
		if err == nil {
			s.logged = s.logged && !s.draft.Empty()
		} else {
			by.Result = "not sent: " + string(unsent)
			if d.drafts[t.ID] == s {
				s.draft.Restore(text)
				for _, name := range writers {
					if !slices.Contains(s.writers, name) {
						s.writers = append(s.writers, name)
					}
				}
				s.wakeLocked()
			}
		}
		d.log(by)
		return err
	}, nil
}

// ask records that someone waits for a draft to be sent. added is false if they did already.
func (d *drafts) ask(r *draftReader, person api.Person, by access.Event, a api.DraftAskArgs, may func(project string) bool) (project string, added bool, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	p, t, ok := d.find(a.Terminal)
	if !ok || !may(p.ID) {
		return "", false, errNoDraftSession
	}
	s := d.drafts[t.ID]
	if s == nil || s.draft.ID != a.Draft || s.subs[r] == nil {
		return "", false, shared.ErrBehind
	}
	asks := func(s *sharedDraft) bool {
		return slices.ContainsFunc(s.asks, func(q api.DraftRequest) bool { return q.Person.ID == person.ID })
	}
	switch {
	case s.draft.Empty():
		return "", false, errAskNothing
	case asks(s):
		return p.ID, false, nil
	// One text at a time waits to be sent, and that of an agent is there.
	case t.Status == session.Confirm:
		return "", false, errAskWaits
	}
	pending := 0
	for _, other := range d.drafts {
		if asks(other) {
			pending++
		}
	}
	day := slices.DeleteFunc(d.asked[person.ID], func(at time.Time) bool { return time.Since(at) >= 24*time.Hour })
	if pending >= maxAsked || len(day) >= maxAskedDaily {
		d.asked[person.ID] = day
		return "", false, errTooManyAsks
	}
	d.asked[person.ID] = append(day, time.Now())
	s.asks = append(s.asks, api.DraftRequest{Who: r.who, Person: person})
	s.project, s.terminal = p.Name, t.Name
	d.manager.SharedAsked(t.ID, true)
	by.Event, by.Project, by.ProjectID, by.Terminal = "draft-ask", p.Name, p.ID, t.Name
	d.log(by)
	s.wakeLocked()
	return p.ID, true, nil
}

// requests returns who waits for the draft to be sent, for one reader.
func (s *sharedDraft) requests(receiver *draftReader) []api.DraftRequest {
	out := slices.Clone(s.asks)
	for i := range out {
		out[i].You = out[i].Who == receiver.who
		out[i].Who, out[i].Person = receiver.names(out[i].Who, out[i].Person)
	}
	return out
}

// noteLocked writes to the log that a draft was created or deleted. What is in it is never logged.
func (d *drafts) noteLocked(s *sharedDraft, by access.Event) {
	switch {
	case !s.logged && !s.draft.Empty() && time.Since(s.loggedAt) >= draftLogAgain:
		s.logged, s.loggedAt, by.Event = true, time.Now(), "draft-create"
	case s.logged && s.draft.Empty():
		s.logged, by.Event = false, "draft-delete"
	default:
		return
	}
	by.Project, by.Terminal = s.project, s.terminal
	d.log(by)
}

// leave stops following a draft.
func (d *drafts) leave(r *draftReader, terminal string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if s := d.drafts[terminal]; s != nil {
		s.leaveLocked(r)
	}
}

// drop stops following all drafts, because a connection has ended.
func (d *drafts) drop(r *draftReader) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, s := range d.drafts {
		s.leaveLocked(r)
	}
}

// check ends what guests have in the drafts of projects that they may not write in anymore, also of those who have left:
// nobody waits for them, and they do not see what was in a draft meanwhile if they may write there again. only is one of the
// guests, or "" for all.
func (d *drafts) check(only string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for who, r := range d.guests {
		if (only == "" || only == who) && d.checkLocked(r) == 0 {
			delete(d.guests, who)
		}
	}
}

// checkLocked returns in how many drafts the guest may still write.
func (d *drafts) checkLocked(g *draftReader) (left int) {
	for terminal, s := range d.drafts {
		if g.may(s.projectID) {
			left++
			continue
		}
		for r := range s.subs {
			if r.who == g.who {
				s.leaveLocked(r)
			}
		}
		s.draft.Forget(g.who)
		before := len(s.asks)
		s.asks = slices.DeleteFunc(s.asks, func(q api.DraftRequest) bool { return q.Who == g.who })
		if len(s.asks) < before {
			if len(s.asks) == 0 {
				d.manager.SharedAsked(terminal, false)
			}
			s.wakeLocked()
		}
	}
	return left
}

func (s *sharedDraft) leaveLocked(r *draftReader) {
	if sub := s.subs[r]; sub != nil {
		delete(s.subs, r)
		s.draft.Leave(sub.client)
		s.wakeLocked()
	}
}

func (s *sharedDraft) wakeLocked() {
	for r := range s.subs {
		wake(r.wake)
	}
}

// cursors returns where the others are, for one reader.
func (s *sharedDraft) cursors(except *draftReader) []api.DraftCursor {
	at := s.draft.Cursors()
	out := []api.DraftCursor{}
	for r, sub := range s.subs {
		if c, ok := at[sub.client]; ok && r != except {
			who, person := except.names(r.who, sub.person)
			out = append(out, api.DraftCursor{Client: sub.client, Who: who, Person: person,
				DraftSelection: api.DraftSelection{Anchor: c.Anchor, Head: c.Head}})
		}
	}
	slices.SortFunc(out, func(a, b api.DraftCursor) int { return cmp.Compare(a.Client, b.Client) })
	return out
}

func apiUpdates(list []shared.Update) []api.DraftUpdate {
	out := make([]api.DraftUpdate, len(list))
	for i, u := range list {
		out[i] = api.DraftUpdate{Client: u.Client, Changes: u.Changes}
	}
	return out
}

// collect returns what a reader has not seen of the drafts that it has open, and takes it as seen.
func (d *drafts) collect(r *draftReader, may func(project string) bool) (out []api.DraftState) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for terminal, s := range d.drafts {
		sub := s.subs[r]
		if sub == nil || !sub.ready || !may(s.projectID) {
			continue
		}
		cursors, asks := s.cursors(r), s.requests(r)
		body, version := marshal([]any{cursors, asks}), s.draft.Version()
		if sub.version == version && bytes.Equal(body, sub.others) {
			continue
		}
		one := api.DraftState{Terminal: terminal, Draft: s.draft.ID, Version: version, From: sub.version,
			Updates: []api.DraftUpdate{}, Cursors: cursors, Asks: asks}
		if ups, ok := s.draft.Since(sub.version); ok {
			one.Updates = apiUpdates(ups)
		} else {
			text := s.draft.Text()
			one.From, one.Text = version, &text
		}
		sub.version, sub.others = version, body
		out = append(out, one)
	}
	return out
}

// makeRoomLocked makes sure that one more draft can be kept.
func (d *drafts) makeRoomLocked() error {
	if len(d.drafts) < d.max {
		return nil
	}
	d.pruneLocked()
	if len(d.drafts) < d.max {
		return nil
	}
	// One that nobody has open, and that has no text.
	for terminal, s := range d.drafts {
		if len(s.subs) == 0 && s.draft.Empty() {
			d.removeLocked(terminal, s)
			return nil
		}
	}
	return errTooManyDrafts
}

// changed forgets the drafts of sessions that are gone. It does not wait, because the manager can call
// it from anywhere.
func (d *drafts) changed() {
	if d.count.Load() == 0 || d.pruning.Swap(true) {
		return
	}
	go func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.pruning.Store(false) // before the list is read, so that no change is missed
		d.pruneLocked()
	}()
}

func (d *drafts) pruneLocked() {
	there := map[string]bool{}
	for _, p := range d.manager.Projects() {
		for _, t := range p.Terminals {
			there[t.ID] = true
		}
	}
	for terminal, s := range d.drafts {
		if !there[terminal] {
			d.removeLocked(terminal, s)
		}
	}
}

func (d *drafts) removeLocked(terminal string, s *sharedDraft) {
	if s.logged {
		d.log(access.Event{Event: "draft-delete", Result: "ok: session closed", Project: s.project, Terminal: s.terminal})
	}
	delete(d.drafts, terminal)
	d.count.Store(int32(len(d.drafts)))
}

// The app window here is like a device of the owner that may see everything.

func everyProject(string) bool { return true }

func (d *drafts) openWindow(a api.DraftOpenArgs) (api.DraftState, error) {
	out, ready, err := d.open(d.window, api.Person{ID: api.OwnerID}, a, everyProject)
	if err != nil {
		return out, draftError(err)
	}
	d.mu.Lock()
	if !d.emitting && !d.closed && d.onWindow != nil {
		d.emitting = true
		go d.emit()
	}
	d.mu.Unlock()
	ready()
	return out, nil
}

func (d *drafts) pushWindow(a api.DraftPushArgs) error {
	return draftError(d.push(d.window, a, access.Event{Result: "ok", Person: string(access.Owner)}, everyProject))
}

// sendWindow is send for the app window, which is like a device of the owner.
func (d *drafts) sendWindow(a api.DraftSendArgs) error {
	finish, err := d.send(d.window, session.Seat{}, access.Event{Result: "ok", Person: string(access.Owner)}, a, everyProject)
	if err != nil {
		return draftError(err)
	}
	return finish()
}

// emit tells the app window what has changed, in order.
func (d *drafts) emit() {
	for {
		select {
		case <-d.window.wake:
		case <-d.done:
			return
		}
		for _, one := range d.collect(d.window, everyProject) {
			d.onWindow(one)
		}
		select {
		case <-time.After(draftEvery):
		case <-d.done:
			return
		}
	}
}

// The operations of a device.

// by starts the entry of the log about what a device does with a draft.
func (c *conn) by() access.Event {
	e := c.event("", "ok")
	if p := c.server.identify(c.device); !p.Owner() {
		e.Person = access.CleanName(p.Name)
	}
	return e
}

// cutOff ends a connection that sends what a client that follows the protocol never sends.
func (c *conn) cutOff(op, why string) (any, error) {
	c.server.cfg.Access.Log.Add(c.event("request "+op, "disconnected: "+why))
	c.close()
	return nil, errAnswerLater
}

// drafter is who works with drafts over a connection: a device of the owner, or a guest.
type drafter struct {
	*pipe
	reader *draftReader
	person api.Person
	seat   session.Seat
	by     access.Event
	// may reports whether the operation is allowed in a project.
	may    func(project string) bool
	cutOff func(op, why string) (any, error)
}

func (c *conn) drafter(string) drafter {
	return drafter{&c.pipe, c.drafts, apiPerson(c.server.identify(c.device)), c.seat(), c.by(), c.maySee, c.cutOff}
}

func (c *conn) draftOpen(req api.Request) (any, error) {
	return c.server.draftOpen(c.drafter(req.Op), req)
}
func (c *conn) draftPush(req api.Request) (any, error) {
	return c.server.draftPush(c.drafter(req.Op), req)
}
func (c *conn) draftSend(req api.Request) (any, error) {
	return c.server.draftSend(c.drafter(req.Op), req)
}
func (c *conn) draftAsk(req api.Request) (any, error) {
	return c.server.draftAsk(c.drafter(req.Op), req)
}

func (s *Server) draftOpen(d drafter, req api.Request) (any, error) {
	if d.ctx.Err() != nil {
		return nil, errAnswerLater
	}
	if !s.drafts.allow(d.reader.who) {
		return d.cutOff(req.Op, "too many")
	}
	var a api.DraftOpenArgs
	if err := wire.Decode(req.Args, &a); err != nil {
		return nil, err
	}
	out, ready, err := s.drafts.open(d.reader, d.person, a, d.may)
	if err != nil {
		return nil, draftError(err)
	}
	// Here, so that the answer is before any event about what happens next.
	d.answer(req.ID, out, nil)
	ready()
	return nil, errAnswerLater
}

func (s *Server) draftPush(d drafter, req api.Request) (any, error) {
	// What had arrived already when the connection was cut off is not done either.
	if d.ctx.Err() != nil {
		return nil, errAnswerLater
	}
	if !s.drafts.allow(d.reader.who) {
		return d.cutOff(req.Op, "too many")
	}
	var a api.DraftPushArgs
	if wire.Decode(req.Args, &a) != nil {
		return d.cutOff(req.Op, "invalid change")
	}
	err := s.drafts.push(d.reader, a, d.by, d.may)
	if errors.Is(err, shared.ErrInvalid) {
		return d.cutOff(req.Op, "invalid change")
	}
	return struct{}{}, draftError(err)
}

func (s *Server) draftSend(d drafter, req api.Request) (any, error) {
	if d.ctx.Err() != nil {
		return nil, errAnswerLater
	}
	if !s.drafts.allow(d.reader.who) {
		return d.cutOff(req.Op, "too many")
	}
	var a api.DraftSendArgs
	if err := wire.Decode(req.Args, &a); err != nil {
		return nil, err
	}
	finish, err := s.drafts.send(d.reader, d.seat, d.by, a, d.may)
	if err != nil {
		return nil, draftError(err)
	}
	// Typing takes a moment, which must not hold up what follows. It is done also if the connection ends.
	s.work.Go(func() { d.answer(req.ID, struct{}{}, draftError(finish())) })
	return nil, errAnswerLater
}

func (s *Server) draftAsk(d drafter, req api.Request) (any, error) {
	if d.ctx.Err() != nil {
		return nil, errAnswerLater
	}
	if !s.drafts.allow(d.reader.who) {
		return d.cutOff(req.Op, "too many")
	}
	var a api.DraftAskArgs
	if err := wire.Decode(req.Args, &a); err != nil {
		return nil, err
	}
	project, added, err := s.drafts.ask(d.reader, d.person, d.by, a, d.may)
	if added {
		s.sendAsked(a.Terminal, project, d.person, d.reader.who)
	}
	return struct{}{}, draftError(err)
}

// sendAsked tells those who may send that someone waits for a draft to be sent, also if they do not have
// it open: every other device, and the app window here unless it asked.
func (s *Server) sendAsked(terminal, project string, by api.Person, from string) {
	news := api.News{Terminal: terminal, Kind: api.NewsSendAsked, By: by}
	if from != api.HostWindow && s.cfg.OnNews != nil {
		s.cfg.OnNews(news)
	}
	message := api.Message{Event: api.ControlNews, Data: marshal(news)}
	s.mu.Lock()
	conns := slices.Clone(s.conns)
	s.mu.Unlock()
	for _, g := range s.allGuests() {
		if !g.screenOnly && g.id != from && g.may(api.DraftSend)(project) {
			g.tellNews(news)
		}
	}
	for _, c := range conns {
		if !c.controlKnown || c.device == from || s.cfg.Access.Can(c.device, api.DraftSend) != nil || !s.sees(c.device, project) {
			continue
		}
		// Not waited for: this can be the goroutine that reads another connection. It ends with c.
		go c.send(c.first, func(w *wire.Writer) error { return w.JSON(message) })
	}
}

func (c *conn) draftClose(a api.OfTerminal) (any, error) {
	c.server.drafts.leave(c.drafts, a.Terminal)
	return struct{}{}, nil
}

func (c *conn) maySee(project string) bool { return c.server.sees(c.device, project) }

// sendDrafts tells the device what has changed in the drafts that it has open. At most one message is on
// its way to the writer, and it has what is true when it is written.
func (c *conn) sendDrafts() {
	for {
		select {
		case <-c.drafts.wake:
		case <-c.done:
			return
		}
		c.mu.Lock()
		send := !c.draftsQueued
		c.draftsQueued = true
		c.mu.Unlock()
		if !send {
			continue
		}
		if !c.send(c.first, c.writeDrafts) {
			return
		}
		select {
		case <-time.After(draftEvery):
		case <-c.done:
			return
		}
	}
}

// writeDrafts is only called by the goroutine that writes.
func (c *conn) writeDrafts(w *wire.Writer) error {
	c.mu.Lock()
	c.draftsQueued = false
	c.mu.Unlock()
	if c.server.cfg.Access.Can(c.device, api.DraftOpen) != nil {
		return nil
	}
	for _, one := range c.server.drafts.collect(c.drafts, c.maySee) {
		if err := w.JSON(api.Message{Event: api.DraftChanged, Data: marshal(one)}); err != nil {
			return err
		}
	}
	return nil
}
