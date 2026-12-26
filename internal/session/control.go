package session

import (
	"crypto/rand"
	"errors"
	"fmt"
	"time"
)

// Who has control of a terminal is who may type into it. It only matters between different persons: the
// devices of one person type into the same terminal as they like. Manager.mu guards it, the same lock as
// for writing what is typed, so that nothing slips through while control moves.

// controlIdle is how long someone keeps control without typing.
const controlIdle = 30 * time.Second

// Person is who types. The zero value is the owner of this computer, on any device of theirs.
type Person struct {
	ID, Name string
}

// Owner reports whether this is the owner of this computer, who can always take control.
func (p Person) Owner() bool { return p.ID == "" }

// Seat is where someone types from. The zero value is the app window of this computer.
type Seat struct {
	Person Person
	// Device is the ID of an approved device.
	Device string
	// Connection tells connections apart, so that control is free once the one that it was used from has
	// ended. It is empty for the app window.
	Connection string
}

// ControlKind says what has happened between two persons.
type ControlKind string

const (
	// ControlChanged only says that Controls may return something else.
	ControlChanged ControlKind = ""
	// ControlAsk means that By has asked Other, who has control.
	ControlAsk ControlKind = "ask"
	// ControlGive and ControlKeep are the answers of By to Other, who had asked.
	ControlGive ControlKind = "give"
	ControlKeep ControlKind = "keep"
	// ControlTakeOver means that the owner, By, has taken control from Other.
	ControlTakeOver ControlKind = "take-over"
	// ControlTake means that By has control of a terminal that was free. Other had it last, and is nil if
	// nobody had it.
	ControlTake ControlKind = "take"
	// ControlFree means that By had asked, and that control is free now.
	ControlFree ControlKind = "free"
)

type ControlEvent struct {
	Kind                ControlKind
	Terminal, ProjectID string
	By                  Seat
	Other               *Seat
}

// Control is a terminal that someone has control of.
type Control struct {
	Terminal, ProjectID string
	Holder              Seat
	// Request is the ID of an open request for control, or "". Asker made it.
	Request string
	Asker   Seat
}

// hold is who has control of a terminal, or had it last.
type hold struct {
	by   Seat
	had  bool // by is set
	held bool
	// typed is when by last typed, or otherwise showed to be there.
	typed time.Time
	timer *time.Timer
	asked *request
}

type request struct {
	id     string
	by     Seat
	viewer string
}

func (s *session) holdingLocked() bool {
	return s.hold.held && time.Since(s.hold.typed) < controlIdle
}

// mayLocked reports whether someone may type into the terminal now.
func (s *session) mayLocked(by Seat) bool {
	return !s.holdingLocked() || s.hold.by.Person.ID == by.Person.ID
}

// refusedLocked says why someone may not type.
func (s *session) refusedLocked(by Seat) error {
	name, next := s.hold.by.Person.Name, "Ask for control first."
	if s.hold.by.Person.Owner() {
		name = "The owner"
	}
	if by.Person.Owner() {
		next = "Take control first."
	}
	return fmt.Errorf("%s has control of this terminal. %s", name, next)
}

// agentMayLocked refuses what an agent would type while a person other than the owner has control. An agent
// acts for the owner, but cannot take control over.
func (s *session) agentMayLocked() error {
	if s.mayLocked(Seat{}) {
		return nil
	}
	return errors.New("Another person has control of this terminal, so nothing is typed into it. Try again later.")
}

func (s *session) event(kind ControlKind, by Seat, other *Seat) ControlEvent {
	return ControlEvent{Kind: kind, Terminal: s.id, ProjectID: s.project.id, By: by, Other: other}
}

// claimLocked gives control to someone who types, or takes control. The caller has checked that they
// may.
func (m *Manager) claimLocked(s *session, by Seat) (events []ControlEvent) {
	if s.dead {
		return nil
	}
	if s.hold.held && !s.holdingLocked() {
		events = s.freeLocked() // the timer is late
	}
	prev, had, holding := s.hold.by, s.hold.had, s.hold.held
	other := had && prev.Person.ID != by.Person.ID
	m.holdLocked(s, by)
	switch {
	case other && holding:
		s.hold.asked = nil
		events = append(events, s.event(ControlTakeOver, by, &prev))
	case other:
		events = append(events, s.event(ControlTake, by, &prev))
	case !had && !by.Person.Owner():
		events = append(events, s.event(ControlTake, by, nil))
	case !holding:
		events = append(events, s.event(ControlChanged, by, nil))
	}
	return events
}

// holdLocked records that someone has control from now on.
func (m *Manager) holdLocked(s *session, by Seat) {
	// A paste that the one before has not ended would take in what comes next, also the Enter.
	if s.hold.had && s.hold.by.Person.ID != by.Person.ID && s.typed.pasting && !s.delivering {
		s.typed.enter(pasteEnd, true)
		s.input.push([]byte(pasteEnd))
	}
	s.hold.by, s.hold.had, s.hold.held, s.hold.typed = by, true, true, time.Now()
	if s.hold.timer == nil {
		s.hold.timer = time.AfterFunc(controlIdle, func() { m.expire(s) })
	} else {
		s.hold.timer.Reset(controlIdle)
	}
}

// freeLocked ends the control that someone has.
func (s *session) freeLocked() []ControlEvent {
	s.hold.held = false
	s.hold.timer.Stop()
	e := s.event(ControlChanged, s.hold.by, nil)
	if asked := s.hold.asked; asked != nil {
		was := s.hold.by
		e = s.event(ControlFree, asked.by, &was)
		s.hold.asked = nil
	}
	return []ControlEvent{e}
}

// releaseLocked forgets who had control of a terminal that has ended.
func (s *session) releaseLocked() {
	if s.hold.timer != nil {
		s.hold.timer.Stop()
	}
	s.hold = hold{}
}

func (m *Manager) expire(s *session) {
	m.mu.Lock()
	var events []ControlEvent
	switch {
	case !s.hold.held:
	case s.holdingLocked(): // they have typed just now
		s.hold.timer.Reset(controlIdle - time.Since(s.hold.typed))
	default:
		events = s.freeLocked()
	}
	m.mu.Unlock()
	m.tell(events)
}

// tell passes events on. The caller does not hold Manager.mu.
func (m *Manager) tell(events []ControlEvent) {
	if m.cfg.OnControl == nil {
		return
	}
	for _, e := range events {
		m.cfg.OnControl(e)
	}
}

// Controls returns the terminals that someone has control of.
func (m *Manager) Controls() []Control {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Control
	for _, s := range m.sessions {
		if s.dead || !s.holdingLocked() {
			continue
		}
		c := Control{Terminal: s.id, ProjectID: s.project.id, Holder: s.hold.by}
		if asked := s.hold.asked; asked != nil {
			c.Request, c.Asker = asked.id, asked.by
		}
		out = append(out, c)
	}
	return out
}

// Disconnected frees the terminals that someone has control of from a connection that has ended, and
// drops what they have asked from it.
func (m *Manager) Disconnected(connection string) {
	if connection == "" {
		return
	}
	m.mu.Lock()
	var events []ControlEvent
	for _, s := range m.sessions {
		if s.hold.asked != nil && s.hold.asked.by.Connection == connection {
			s.hold.asked = nil
			events = append(events, s.event(ControlChanged, s.hold.by, nil))
		}
		if s.hold.held && s.hold.by.Connection == connection {
			events = append(events, s.freeLocked()...)
		}
	}
	m.mu.Unlock()
	m.tell(events)
}

// AskControl asks who has control of a terminal to give it to a viewer. They answer with AnswerControl.
func (m *Manager) AskControl(id, viewer string) error {
	s, err := m.running(id)
	if err != nil {
		return err
	}
	_, by, err := s.term.control(viewer)
	if err != nil {
		return err
	}
	m.mu.Lock()
	var events []ControlEvent
	switch {
	case s.dead || !s.holdingLocked():
		err = errors.New("Nobody has control of this terminal. You can type.")
	case s.hold.by.Person.ID == by.Person.ID:
		err = errors.New("You have control of this terminal already.")
	case s.hold.asked == nil:
		s.hold.asked = &request{id: rand.Text(), by: by, viewer: viewer}
		holder := s.hold.by
		events = []ControlEvent{s.event(ControlAsk, by, &holder)}
	case s.hold.asked.by.Person.ID != by.Person.ID:
		err = errors.New("Someone else has asked for control already.")
	}
	m.mu.Unlock()
	m.tell(events)
	return err
}

// AnswerControl gives control to who has asked for it, or keeps it. request is the one that the user
// saw, so that the answer cannot go to someone who has asked since.
func (m *Manager) AnswerControl(id string, by Seat, request string, give bool) error {
	s, err := m.running(id)
	if err != nil {
		return err
	}
	// A resize that has started must not end after control has changed.
	s.resizing.Lock()
	defer s.resizing.Unlock()
	m.mu.Lock()
	var events []ControlEvent
	resized := false
	switch asked := s.hold.asked; {
	case s.dead || !s.holdingLocked() || s.hold.by.Person.ID != by.Person.ID:
		err = errors.New("You do not have control of this terminal anymore.")
	case asked == nil || asked.id != request:
		err = errors.New("The request for control is no longer there.")
	case give:
		s.hold.asked = nil
		m.holdLocked(s, asked.by)
		// The size goes with it, to the app window if the other one does not show the terminal anymore.
		size, _, gone := s.term.control(asked.viewer)
		if gone != nil {
			size = ""
		}
		resized = s.term.setController(size)
		events = []ControlEvent{s.event(ControlGive, by, &asked.by)}
	default:
		s.hold.asked = nil
		m.holdLocked(s, by)
		events = []ControlEvent{s.event(ControlKeep, by, &asked.by)}
	}
	m.mu.Unlock()
	if resized {
		m.cfg.OnChange()
	}
	m.tell(events)
	return err
}
