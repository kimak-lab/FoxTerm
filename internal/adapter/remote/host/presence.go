package host

import (
	"bytes"
	"cmp"
	"io"
	"maps"
	"slices"
	"sync"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/wire"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/session"
)

// This computer is the only source of who is connected, where they are, and who types. Each receiver
// gets the whole list of what it may see, and only here is anything left out. Agents have no operation
// for it, and nothing of it is in the sessions.Manager that they reach.

const (
	// presenceEvery limits how often the list is sent to a device.
	presenceEvery = 100 * time.Millisecond
	// silentAfter hides a device from which nothing arrives. It sends a sign of life every second. Its
	// connection stays, because the network may only be slow.
	silentAfter = 4 * time.Second
	// typingFor is how long after the last key someone is still shown as typing.
	typingFor = 2 * time.Second
	// maxScroll is more lines than a terminal keeps.
	maxScroll = 1 << 20
)

// Window is where the user of this computer is, in its app window.
type Window struct {
	Project  string
	Terminal string
	// Hidden means that the user does not want others to see where they are.
	Hidden bool
	// Open means that the window is on screen. Otherwise nobody is there to be listed.
	Open bool
	// Follow is the ID of the api.Someone whose view the user follows, and Scroll is as in api.PresenceArgs.
	Follow string
	Scroll int
}

// SetWindow records where the user of this computer is.
func (s *Server) SetWindow(w Window) {
	s.mu.Lock()
	changed := s.window != w
	s.window = w
	if changed {
		s.followLocked(api.HostWindow, nil, w.Follow)
	}
	s.mu.Unlock()
	if changed {
		s.presenceChanged()
	}
}

// Typed records that the user of this computer types in a terminal of it.
func (s *Server) Typed(terminal string) { s.typist.typed(terminal, s.presenceChanged) }

// People returns who is here, as the app window of this computer sees it.
func (s *Server) People() []api.Someone { return s.peopleFor(api.HostWindow) }

// following is whose view someone follows.
type following struct {
	target string
	conn   *conn // the connection that has said so, nil for the app window here
}

// followLocked records whose view someone follows, "" for nobody's. It is not recorded if that one follows
// them already, also through others: each view would follow the other round and round. So whoever was first
// goes on. The caller holds s.mu.
func (s *Server) followLocked(who string, c *conn, target string) {
	if target == "" || target == who || followsIn(s.follows, target, who) {
		delete(s.follows, who)
		return
	}
	s.follows[who] = following{target, c}
}

// followsIn reports whether who follows whom, also through others.
func followsIn(follows map[string]following, who, whom string) bool {
	for at, n := follows[who].target, 0; at != "" && n < len(follows); at, n = follows[at].target, n+1 {
		if at == whom {
			return true
		}
	}
	return false
}

// presenceChanged has the list sent again to whom it has changed for. The caller holds no lock.
func (s *Server) presenceChanged() {
	s.mu.Lock()
	for _, c := range s.conns {
		wake(c.people)
	}
	for _, g := range s.guests {
		wake(g.people)
	}
	s.mu.Unlock()
	s.cfg.OnPresence()
}

func wake(c chan<- struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// sees reports whether a device may see a project. It decides what a device learns about others. Until
// there are guests, every device of an owner sees everything, and so does the app window here.
func (s *Server) sees(device, project string) bool {
	if device == api.HostWindow {
		return true
	}
	return s.cfg.Access.Can(device, "projects") == nil && (s.sight == nil || s.sight(device, project))
}

// someone is a person before anything is left out.
type someone struct {
	api.Someone
	hidden bool
	said   bool // the device has said where its user is
	// followable means that the app there shows its user who follows them.
	followable bool
	guest      *guestConn // nil for the owner
}

// sees reports whether this one may see a project.
func (p someone) sees(s *Server, project session.Project) bool {
	if p.guest != nil {
		return p.guest.allows("presence", project)
	}
	return s.sees(p.ID, project.ID)
}

// everyone returns one entry for the app window here, and one for each device that is connected. A
// device can have more than one connection, such as an old one that has not ended yet after another
// network.
func (s *Server) everyone() ([]someone, map[string]following) {
	s.mu.Lock()
	window, conns, follows := s.window, slices.Clone(s.conns), maps.Clone(s.follows)
	s.mu.Unlock()
	list := []someone{}
	at := map[string]int{}
	for _, c := range conns {
		d, approved := s.cfg.Access.Device(c.device)
		if !approved || c.portsOnly || c.screenOnly || c.editorOnly || s.cfg.Access.Can(c.device, "projects") != nil || c.quiet.isSilent() {
			continue
		}
		p := someone{Someone: api.Someone{ID: d.ID, Person: apiPerson(s.identify(c.device)), Device: access.CleanName(d.Name)}}
		c.mu.Lock()
		p.Project, p.Terminal, p.Scroll, p.hidden, p.said = c.place.Project, c.place.Terminal, c.place.Scroll, c.place.Hide, c.asked
		c.mu.Unlock()
		p.followable = c.followKnown
		p.Typing = c.typist.now()
		i, ok := at[d.ID]
		if !ok {
			at[d.ID] = len(list)
			list = append(list, p)
			continue
		}
		// The newer connection says where the user is, once it has said anything.
		old := list[i]
		if !p.said {
			p.Project, p.Terminal, p.Scroll, p.hidden, p.said, p.followable = old.Project, old.Terminal, old.Scroll, old.hidden, old.said, old.followable
		}
		p.Typing = cmp.Or(p.Typing, old.Typing)
		list[i] = p
	}
	for _, g := range s.allGuests() {
		if g.screenOnly || g.quiet.isSilent() {
			continue
		}
		if p := g.someone(); at[p.ID] == 0 {
			list = append(list, p)
			at[p.ID] = len(list)
		} else if p.said {
			list[at[p.ID]-1] = p
		}
	}
	// In the same order every time, whenever they connected.
	slices.SortFunc(list, func(a, b someone) int { return cmp.Or(cmp.Compare(a.Device, b.Device), cmp.Compare(a.ID, b.ID)) })
	if window.Open {
		// Not the name of this computer: the others have their own name for it, and need no other.
		list = slices.Insert(list, 0, someone{
			Someone: api.Someone{ID: api.HostWindow, Person: apiPerson(session.Person{}), Device: "This computer",
				Project: window.Project, Terminal: window.Terminal, Scroll: window.Scroll, Typing: s.typist.now()},
			hidden: window.Hidden, followable: true,
		})
	}
	return list, follows
}

// peopleFor returns what a device, or the app window here, learns about who is there. A project that it
// may not see is left out, and with it that someone is there. Someone who has no project in common with
// it is not listed at all.
func (s *Server) peopleFor(receiver string) []api.Someone { return s.peopleOf(receiver, nil) }

// peopleOf is peopleFor, also for a guest.
func (s *Server) peopleOf(receiver string, guest *guestConn) []api.Someone {
	me := someone{Someone: api.Someone{ID: receiver}, guest: guest}
	list, follows := s.everyone()
	projects := s.cfg.Manager.Projects()
	out := []api.Someone{}
	for _, p := range list {
		// Guests of two organizations do not learn about each other.
		if guest != nil && p.guest != nil && !guest.sameOrg(p.guest) {
			continue
		}
		both := func(project session.Project) bool { return me.sees(s, project) && p.sees(s, project) }
		if p.ID != receiver && !slices.ContainsFunc(projects, both) {
			continue
		}
		one := p.Someone
		one.You = p.ID == receiver
		// Only what exists here is passed on, never what a device has sent.
		one.Project, one.Terminal, one.Typing, one.Scroll = "", "", "", 0
		if guest != nil {
			one.Device = "" // which computers the owner has is not shared
		}
		if p.ID != receiver && guest == nil {
			one.CanFollow = p.followable && !followsIn(follows, p.ID, receiver)
			one.Follows = follows[p.ID].target == receiver
		}
		if !p.hidden {
			for _, q := range projects {
				if !both(q) {
					continue
				}
				has := func(id string) bool {
					return slices.ContainsFunc(q.Terminals, func(t session.Info) bool { return t.ID == id })
				}
				if q.ID == p.Project {
					one.Project = q.ID
					if has(p.Terminal) {
						one.Terminal = p.Terminal
						// Only for who follows: the others have no use for it, and get no new list when it changes.
						if follows[receiver].target == p.ID {
							one.Scroll = p.Scroll
						}
					}
				}
				if has(p.Typing) {
					one.Typing = p.Typing
				}
			}
		}
		if guest != nil && p.guest == nil && p.ID != api.HostWindow && one.Project == "" && one.Typing == "" {
			continue // otherwise a guest could count the other computers of the owner, and see when each is on
		}
		out = append(out, one)
	}
	return out
}

// presence takes the report of where the user of a device is. The first one also asks for the list.
func (c *conn) presence(a api.PresenceArgs) (any, error) {
	if !c.presenceKnown {
		return struct{}{}, nil
	}
	if a.Hide {
		a.Project, a.Terminal, a.Scroll = "", "", 0
	}
	if !c.followKnown {
		a.Follow, a.Scroll = "", 0
	}
	a.Scroll = min(max(a.Scroll, 0), maxScroll)
	c.mu.Lock()
	changed := !c.asked || c.place != a
	c.asked, c.place = true, a
	c.mu.Unlock()
	if changed {
		c.server.mu.Lock()
		c.server.followLocked(c.device, c, a.Follow)
		c.server.mu.Unlock()
		c.server.presenceChanged()
	}
	return struct{}{}, nil
}

// sendPeople sends the list of people after every change, once the client has asked for it. At most one
// is on its way to the writer, and it has what is true when it is written.
func (c *conn) sendPeople() {
	for {
		select {
		case <-c.people:
		case <-c.done:
			return
		}
		c.mu.Lock()
		send := c.asked && !c.queued
		c.queued = c.queued || send
		c.mu.Unlock()
		if !send {
			continue
		}
		if !c.send(c.first, c.writePeople) {
			return
		}
		select {
		case <-time.After(presenceEvery):
		case <-c.done:
			return
		}
	}
}

// writePeople is only called by the goroutine that writes.
func (c *conn) writePeople(w *wire.Writer) error {
	c.mu.Lock()
	c.queued = false
	c.mu.Unlock()
	if c.server.cfg.Access.Can(c.device, "presence") != nil {
		return nil
	}
	data := marshal(api.People{People: c.server.peopleFor(c.device)})
	if bytes.Equal(data, c.sent) || len(data) > wire.MaxToClient/2 {
		return nil
	}
	c.sent = data
	return w.JSON(api.Message{Event: api.PeopleChanged, Data: data})
}

// typist keeps in which terminal someone types, for a while after the last key.
type typist struct {
	mu       sync.Mutex
	terminal string
	last     time.Time
	timer    *time.Timer
}

// typed records a key. changed is only called when someone starts or stops, not for every key.
func (t *typist) typed(terminal string, changed func()) {
	t.mu.Lock()
	started := t.terminal != terminal
	t.terminal, t.last = terminal, time.Now()
	if t.timer == nil {
		t.timer = time.AfterFunc(typingFor, func() { t.expire(changed) })
	} else {
		t.timer.Reset(typingFor)
	}
	t.mu.Unlock()
	if started {
		changed()
	}
}

func (t *typist) expire(changed func()) {
	t.mu.Lock()
	over := t.terminal != "" && time.Since(t.last) >= typingFor
	if over {
		t.terminal = ""
	}
	t.mu.Unlock()
	if over {
		changed()
	}
}

func (t *typist) now() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.terminal
}

// quiet notices that nothing arrives from a device while the host waits for it. Time in which the host
// is busy with something else does not count.
type quiet struct {
	r       io.Reader
	changed func()

	mu      sync.Mutex
	waiting bool
	since   time.Time
	silent  bool
	timer   *time.Timer
}

func (q *quiet) Read(p []byte) (int, error) {
	q.mu.Lock()
	q.waiting, q.since = true, time.Now()
	if q.timer == nil {
		q.timer = time.AfterFunc(silentAfter, q.expire)
	} else {
		q.timer.Reset(silentAfter)
	}
	q.mu.Unlock()
	n, err := q.r.Read(p)
	q.mu.Lock()
	q.waiting = false
	q.timer.Stop()
	back := n > 0 && q.silent
	if back {
		q.silent = false
	}
	q.mu.Unlock()
	if back {
		q.changed()
	}
	return n, err
}

func (q *quiet) expire() {
	q.mu.Lock()
	gone := q.waiting && !q.silent && time.Since(q.since) >= silentAfter
	q.silent = q.silent || gone
	q.mu.Unlock()
	if gone {
		q.changed()
	}
}

func (q *quiet) isSilent() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.silent
}
