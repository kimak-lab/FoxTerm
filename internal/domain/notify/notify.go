package notify

import (
	"cmp"
	"crypto/rand"
	"slices"
	"time"

	"foxterm/internal/domain/locale"
	"foxterm/internal/domain/session"
)

// Kind is what a session tells the user about. The user can turn each of them off.
type Kind string

const (
	NeedsPermission Kind = "permission"
	AsksQuestion    Kind = "question"
	WantsToSend     Kind = "send"
	HasFinished     Kind = "finished"
	HasFailed       Kind = "failed"
)

var phrases = map[Kind]string{
	NeedsPermission: "%s needs your permission",
	AsksQuestion:    "%s asks a question",
	WantsToSend:     "%s wants to send",
	HasFinished:     "%s has finished",
	HasFailed:       "%s has failed",
}

const (
	// An event must stay open this long before the user is told. Many are over by then, such as a
	// permission that was answered right away.
	wait = time.Second
	// Only a turn that takes longer than this is told about when it finishes. The user still watches a
	// short one.
	longTurn = 10 * time.Second
	// More than groupAbove terminals within groupWithin share one notification.
	groupAbove  = 3
	groupWithin = 5 * time.Second
)

// Notification is one notification on the desktop, about one session or about several.
type Notification struct {
	// ID is random, so that it tells the system nothing about a session.
	ID string
	// Count is the number of sessions that it is about.
	Count int
	// Kind and Session are only set if Count is 1.
	Kind    Kind
	Session session.Info
	// Computer is the name of the computer that the session is on, or "" for this one and for several
	// sessions.
	Computer string
}

// Title says what happened, in plain text. A Sender has to keep a system from reading markup in it.
func (n Notification) Title(lang locale.Lang) string {
	if n.Count > 1 {
		return locale.T(lang, "%d sessions need you", n.Count)
	}
	if n.Kind == WantsToSend && n.Session.ByAgent {
		return locale.T(lang, "%s: an agent wants to run a command", n.Session.Address())
	}
	return locale.T(lang, phrases[n.Kind], n.Session.Address())
}

// Body names the AI CLI of the session, and another computer that it is on. It is empty for several
// sessions.
func (n Notification) Body(lang locale.Lang) string {
	var cli string
	switch n.Session.Kind {
	case session.Claude:
		cli = "Claude Code"
	case session.Codex:
		cli = "Codex"
	}
	if cli != "" && n.Computer != "" {
		cli = locale.T(lang, "%s on %s", cli, n.Computer)
	}
	return cli
}

// Sender shows notifications on the desktop. Rules calls it from Update, so it must not block.
type Sender interface {
	// Send shows a notification, or replaces the one with the same ID.
	Send(Notification)
	// Withdraw takes a notification away, if the system can. The ID may be of one that is gone already.
	Withdraw(id string)
}

// Discard is a Sender that shows nothing.
type Discard struct{}

func (Discard) Send(Notification) {}
func (Discard) Withdraw(string)   {}

// State is what Rules decides on.
type State struct {
	// Sessions are all sessions that the user may be told about. A terminal that is not in it is closed.
	Sessions []session.Info
	// Seen reports whether the user can see the terminal.
	Seen func(id string) bool
	// Off has the kinds that the user has turned off.
	Off map[Kind]bool
	// Muted has the IDs of the projects that the user wants to hear nothing of.
	Muted map[string]bool
	// Remote has what else to know of the ones of Sessions that are on other computers, by their ID.
	Remote map[string]Remote
}

// Remote is what State knows of a session on another computer.
type Remote struct {
	// Computer is the name of that computer.
	Computer string
	// Away means that what is known of the session is not from a current connection, so it may be old.
	Away bool
	// Off means that the user wants to hear nothing of the session.
	Off bool
}

// event is what a session needs the user for at one point in time. The zero value is nothing.
type event struct {
	kind Kind
	// turn and confirmID tell two events of one kind apart. turn is only set for an event that a turn has
	// left behind, not for one that waits for an answer.
	turn      int
	confirmID string
}

// eventOf reads the event from a session. A status that is not listed here never has one.
func eventOf(i session.Info) event {
	switch i.Status {
	case session.Permission:
		return event{kind: NeedsPermission}
	case session.Question:
		return event{kind: AsksQuestion}
	case session.Confirm:
		return event{kind: WantsToSend, confirmID: i.ConfirmID}
	case session.Idle, session.Starting, session.Ended:
		t := i.Turn
		switch {
		case t == nil:
		case t.End == session.TurnFailed:
			return event{kind: HasFailed, turn: t.Number}
		// An agent that sent the prompt waits for the turn itself. Without a start, the length is unknown.
		case t.End == session.TurnFinished && !t.ByAgent && !t.Started.IsZero() && t.Ended.Sub(t.Started) > longTurn:
			return event{kind: HasFinished, turn: t.Number}
		}
	}
	return event{}
}

// terminal is what Rules remembers of one terminal.
type terminal struct {
	info  session.Info
	event event
	// computer is the name of the other computer that the terminal is on, or "".
	computer string
	// away means that there has been no connection to that computer since info.
	away bool
	// since is when the wait for event began.
	since time.Time
	// done means that the user was told about event, or need not be.
	done, seen bool
	// knownTurn is the number of the last turn that the user need not be told about anymore.
	knownTurn int
	// own is the ID of the notification about this terminal alone, or "". grouped means that the shared
	// notification is about it. A terminal never has both.
	own     string
	grouped bool
	// sent is when the user was last told about the terminal.
	sent time.Time
}

func (t *terminal) told() bool { return t.own != "" || t.grouped }

// Rules decides when the user is told about a session, and when that is taken back. It keeps no time of
// its own, and only one goroutine may use it.
type Rules struct {
	sender    Sender
	terminals map[string]*terminal
	// group is the ID of the notification that several terminals share, or "".
	group string
}

func NewRules(s Sender) *Rules {
	return &Rules{sender: s, terminals: map[string]*terminal{}}
}

// Update sends, replaces, and withdraws notifications for the state at now. Call it after every change
// of the state. It returns when to call it again even without a change, or the zero time if only a change
// matters.
func (r *Rules) Update(now time.Time, s State) time.Time {
	var due []*terminal
	var next time.Time
	listed := map[string]bool{}
	for _, i := range s.Sessions {
		if !i.Kind.IsAgent() && !i.ByAgent {
			continue
		}
		far, remote := s.Remote[i.ID]
		t := r.terminals[i.ID]
		if far.Away {
			// Nothing is told, and what was told is taken back. It is still remembered, or it would be told
			// again with every new connection. A terminal that was never seen is left until its computer says
			// how it is now.
			if t != nil {
				listed[i.ID], t.away = true, true
				r.retract(t)
			}
			continue
		}
		listed[i.ID] = true
		switch {
		case t == nil:
			t = &terminal{}
			// How long ago a turn on another computer has ended is not known when the terminal is first seen.
			// It can be hours.
			if remote {
				t.knownTurn = turnNumber(i)
			}
			r.terminals[i.ID] = t
		case t.away:
			// The wait starts again. If a turn has ended meanwhile, what was open before it is answered, so
			// an event is a new one.
			if turnNumber(i) != turnNumber(t.info) {
				t.event = event{}
			}
			t.away, t.since = false, now
		}
		r.look(t, now, i, s)
		if t.event == (event{}) || t.done || t.seen {
			continue
		}
		if at := t.since.Add(wait); at.After(now) {
			if next.IsZero() || at.Before(next) {
				next = at
			}
		} else {
			due = append(due, t)
		}
	}
	for id, t := range r.terminals {
		if !listed[id] {
			r.retract(t)
			delete(r.terminals, id)
		}
	}
	r.tell(now, due)
	if r.group != "" && !r.anyGrouped() {
		r.sender.Withdraw(r.group)
		r.group = ""
	}
	return next
}

func turnNumber(i session.Info) int {
	if i.Turn == nil {
		return 0
	}
	return i.Turn.Number
}

// look takes in the current state of one terminal.
func (r *Rules) look(t *terminal, now time.Time, i session.Info, s State) {
	far := s.Remote[i.ID]
	t.info, t.computer = i, far.Computer
	seen := s.Seen != nil && s.Seen(i.ID)
	e := eventOf(i)
	// A turn that the user knows of does not come back, such as after a question to send that followed it.
	if e != t.event && e.turn > 0 && e.turn <= t.knownTurn {
		e = event{}
	}
	if e != t.event {
		t.event, t.since, t.done = e, now, false
	} else if t.seen && !seen {
		t.since = now // the wait also counts from when the user looks away
	}
	t.seen = seen
	// All of a muted project is off.
	off := s.Off[e.kind] || s.Muted[i.ProjectID] || far.Off
	// A new turn replaces the last one. The user also knows how a turn ended when they see the terminal.
	if i.Turn != nil && (seen || i.Status == session.Working || off && e.turn > 0) {
		t.knownTurn = i.Turn.Number
	}
	// An event that waits for an answer is still told about when the user looks away, but a turn that has
	// ended in front of them is not.
	if off || seen && e.turn > 0 {
		t.done = true
	}
	if e == (event{}) || seen || off {
		r.retract(t)
	}
}

// retract takes back what the user was told about one terminal. The shared notification stays as long as
// it is about another one.
func (r *Rules) retract(t *terminal) {
	if t.own != "" {
		r.sender.Withdraw(t.own)
		t.own = ""
	}
	t.grouped = false
}

// tell notifies the user about the events of the terminals in due.
func (r *Rules) tell(now time.Time, due []*terminal) {
	var fresh []*terminal
	for _, t := range due {
		t.done = true
		t.knownTurn = max(t.knownTurn, t.event.turn)
		// The shared notification already covers a terminal in it.
		if !t.grouped {
			t.sent = now
			fresh = append(fresh, t)
		}
	}
	if len(fresh) == 0 {
		return
	}
	join := slices.Clone(fresh)
	for _, t := range r.terminals {
		if t.told() && now.Sub(t.sent) <= groupWithin && !slices.Contains(fresh, t) {
			join = append(join, t)
		}
	}
	if len(join) > groupAbove {
		r.merge(join)
		return
	}
	for _, t := range fresh {
		t.own = cmp.Or(t.own, rand.Text())
		r.sender.Send(Notification{ID: t.own, Count: 1, Kind: t.event.kind, Session: t.info, Computer: t.computer})
	}
}

// merge puts the terminals into the shared notification. Without one yet, it takes the place of the
// oldest of their own notifications.
func (r *Rules) merge(join []*terminal) {
	slices.SortStableFunc(join, func(a, b *terminal) int { return a.sent.Compare(b.sent) })
	for _, t := range join {
		if t.own != "" {
			if r.group == "" {
				r.group = t.own
			} else {
				r.sender.Withdraw(t.own)
			}
			t.own = ""
		}
		t.grouped = true
	}
	r.group = cmp.Or(r.group, rand.Text())
	count := 0
	for _, t := range r.terminals {
		if t.grouped {
			count++
		}
	}
	r.sender.Send(Notification{ID: r.group, Count: count})
}

func (r *Rules) anyGrouped() bool {
	for _, t := range r.terminals {
		if t.grouped {
			return true
		}
	}
	return false
}
