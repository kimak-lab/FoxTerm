package sessions

import (
	"crypto/rand"
	"errors"
	"fmt"
	"time"

	"foxterm/internal/domain/session"
)

// Who has control of a terminal is who may type into it. It only matters between different persons: the
// devices of one person type into the same terminal as they like. Manager.mu guards it, the same lock as
// for writing what is typed, so that nothing slips through while control moves.

// controlIdle is how long someone keeps control without typing.
const controlIdle = 30 * time.Second

// hold is who has control of a terminal, or had it last.
type hold struct {
	by   session.Seat
	had  bool // by is set
	held bool
	// typed is when by last typed, or otherwise showed to be there.
	typed time.Time
	timer *time.Timer
	asked *request
}

type request struct {
	id     string
	by     session.Seat
	viewer string
}

func (s *record) holdingLocked() bool {
	return s.hold.held && time.Since(s.hold.typed) < controlIdle
}

// mayLocked reports whether someone may type into the terminal now.
func (s *record) mayLocked(by session.Seat) bool {
	return !s.holdingLocked() || s.hold.by.Person.ID == by.Person.ID
}

// HeldError says who may type, for whoever may not. A guest of another organization may not see the name.
type HeldError struct {
	By   session.Person
	next string
}

func (e *HeldError) Error() string {
	name := e.By.Name
	if e.By.Owner() {
		name = "The owner"
	}
	return e.Named(name)
}

// Named is the text with another name for who has control.
func (e *HeldError) Named(name string) string {
	return fmt.Sprintf("%s has control of this terminal. %s", name, e.next)
}

// refusedLocked says why someone may not type.
func (s *record) refusedLocked(by session.Seat) error {
	next := "Ask for control first."
	if by.Person.Owner() {
		next = "Take control first."
	}
	return &HeldError{By: s.hold.by.Person, next: next}
}

// agentMayLocked refuses what an agent would type while a person other than the owner has control. An agent
// acts for the owner, but cannot take control over.
func (s *record) agentMayLocked() error {
	if s.mayLocked(session.Seat{}) {
		return nil
	}
	return errors.New("Another person has control of this terminal, so nothing is typed into it. Try again later.")
}

func (s *record) event(kind session.ControlKind, by session.Seat, other *session.Seat) session.ControlEvent {
	return session.ControlEvent{Kind: kind, Terminal: s.id, ProjectID: s.project.id, By: by, Other: other}
}

// claimLocked gives control to someone who types, or takes control. The caller has checked that they
// may.
func (m *Manager) claimLocked(s *record, by session.Seat) (events []session.ControlEvent) {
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
		events = append(events, s.event(session.ControlTakeOver, by, &prev))
	case other:
		events = append(events, s.event(session.ControlTake, by, &prev))
	case !had && !by.Person.Owner():
		events = append(events, s.event(session.ControlTake, by, nil))
	case !holding:
		events = append(events, s.event(session.ControlChanged, by, nil))
	}
	return events
}

// holdLocked records that someone has control from now on.
func (m *Manager) holdLocked(s *record, by session.Seat) {
	// A paste that the one before has not ended would take in what comes next, also the Enter.
	if s.hold.had && s.hold.by.Person.ID != by.Person.ID && s.typed.Pasting() && !s.delivering {
		s.typed.Enter(session.PasteEnd, true)
		s.input.push([]byte(session.PasteEnd))
	}
	s.hold.by, s.hold.had, s.hold.held, s.hold.typed = by, true, true, time.Now()
	if s.hold.timer == nil {
		s.hold.timer = time.AfterFunc(controlIdle, func() { m.expire(s) })
	} else {
		s.hold.timer.Reset(controlIdle)
	}
}

// freeLocked ends the control that someone has.
func (s *record) freeLocked() []session.ControlEvent {
	s.hold.held = false
	s.hold.timer.Stop()
	e := s.event(session.ControlChanged, s.hold.by, nil)
	if asked := s.hold.asked; asked != nil {
		was := s.hold.by
		e = s.event(session.ControlFree, asked.by, &was)
		s.hold.asked = nil
	}
	return []session.ControlEvent{e}
}

// releaseLocked forgets who had control of a terminal that has ended.
func (s *record) releaseLocked() {
	if s.hold.timer != nil {
		s.hold.timer.Stop()
	}
	s.hold = hold{}
}

func (m *Manager) expire(s *record) {
	m.mu.Lock()
	var events []session.ControlEvent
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
func (m *Manager) tell(events []session.ControlEvent) {
	if m.cfg.OnControl == nil {
		return
	}
	for _, e := range events {
		m.cfg.OnControl(e)
	}
}

// Controls returns the terminals that someone has control of.
func (m *Manager) Controls() []session.Control {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []session.Control
	for _, s := range m.sessions {
		if s.dead || !s.holdingLocked() {
			continue
		}
		c := session.Control{Terminal: s.id, ProjectID: s.project.id, Holder: s.hold.by}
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
	var events []session.ControlEvent
	for _, s := range m.sessions {
		if s.hold.asked != nil && s.hold.asked.by.Connection == connection {
			s.hold.asked = nil
			events = append(events, s.event(session.ControlChanged, s.hold.by, nil))
		}
		if s.hold.held && s.hold.by.Connection == connection {
			events = append(events, s.freeLocked()...)
		}
	}
	m.mu.Unlock()
	m.tell(events)
}

// Limit is for a connection that may only type in some projects from now on. Elsewhere, it has no control anymore, does not
// wait for it, and does not decide on the size, and what it has typed and what has waited here until now is not typed.
func (m *Manager) Limit(connection string, projects map[string]bool) {
	if connection == "" {
		return
	}
	m.mu.Lock()
	var events []session.ControlEvent
	resized := false
	for _, s := range m.sessions {
		if s.dead || s.term == nil || projects[s.project.id] { // a saved one has no screen
			continue
		}
		if s.hold.asked != nil && s.hold.asked.by.Connection == connection {
			s.hold.asked = nil
			events = append(events, s.event(session.ControlChanged, s.hold.by, nil))
		}
		if s.hold.had && s.hold.by.Connection == connection {
			s.held = nil
			if s.hold.held {
				events = append(events, s.freeLocked()...)
			}
		}
		if s.term.controlledFrom(connection) {
			resized = s.term.setController("") || resized
		}
	}
	m.mu.Unlock()
	if resized {
		m.cfg.OnChange()
	}
	m.tell(events)
}

// AskControl asks who has control of a terminal to give it to a viewer. They answer with AnswerControl.
func (m *Manager) AskControl(id, viewer string) error {
	if err := m.Locked(); err != nil {
		return err
	}
	s, err := m.running(id)
	if err != nil {
		return err
	}
	_, by, err := s.term.control(viewer)
	if err != nil {
		return err
	}
	m.mu.Lock()
	var events []session.ControlEvent
	switch {
	case s.dead || !s.holdingLocked():
		err = errors.New("Nobody has control of this terminal. You can type.")
	case s.hold.by.Person.ID == by.Person.ID:
		err = errors.New("You have control of this terminal already.")
	case s.hold.asked == nil:
		s.hold.asked = &request{id: rand.Text(), by: by, viewer: viewer}
		holder := s.hold.by
		events = []session.ControlEvent{s.event(session.ControlAsk, by, &holder)}
	case s.hold.asked.by.Person.ID != by.Person.ID:
		err = errors.New("Someone else has asked for control already.")
	}
	m.mu.Unlock()
	m.tell(events)
	return err
}

// AnswerControl gives control to who has asked for it, or keeps it. request is the one that the user
// saw, so that the answer cannot go to someone who has asked since.
func (m *Manager) AnswerControl(id string, by session.Seat, request string, give bool) error {
	if err := m.Locked(); err != nil {
		return err
	}
	s, err := m.running(id)
	if err != nil {
		return err
	}
	// A resize that has started must not end after control has changed.
	s.resizing.Lock()
	defer s.resizing.Unlock()
	m.mu.Lock()
	var events []session.ControlEvent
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
		events = []session.ControlEvent{s.event(session.ControlGive, by, &asked.by)}
	default:
		s.hold.asked = nil
		m.holdLocked(s, by)
		events = []session.ControlEvent{s.event(session.ControlKeep, by, &asked.by)}
	}
	m.mu.Unlock()
	if resized {
		m.cfg.OnChange()
	}
	m.tell(events)
	return err
}
