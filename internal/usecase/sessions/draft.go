package sessions

import (
	"cmp"
	"crypto/rand"
	"errors"
	"strings"
	"time"

	"foxterm/internal/domain/session"
)

// The text of an agent on another computer is only typed once the user has agreed to send it, or if the
// user has chosen not to be asked. FoxTerm cannot read or clear the input of a CLI, so text that was typed
// before and then declined could be sent with the next prompt, without the user seeing it. What the user
// is shown is always all of the text that is sent.

// enterTimeout is how long a CLI can take to report that it took a prompt. A later report is about
// another prompt, such as one that a CLI starts by itself.
const enterTimeout = 10 * time.Second

// Draft is the text that was not sent yet.
func (d *Delegated) Draft() string {
	d.m.mu.Lock()
	defer d.m.mu.Unlock()
	return d.s.draft
}

// Write adds text to the draft on a new line, or replaces the draft, and returns all of it. If that is
// refused, the draft stays as it is.
func (d *Delegated) Write(text string, replace bool) (string, error) {
	d.m.mu.Lock()
	defer d.m.mu.Unlock()
	all, err := d.writeLocked(text, replace)
	noted := &d.s.written
	if err != nil {
		noted = &d.s.refused
	}
	d.first, *noted = !*noted, true
	return all, err
}

// First reports whether the last Write was the first one with its result, accepted or refused, since the
// session last had a draft that was sent, declined, or discarded. An agent cannot cause that alone, so
// this limits how much it can write to a log.
func (d *Delegated) First() bool { return d.first }

func (d *Delegated) writeLocked(text string, replace bool) (string, error) {
	s, next := d.s, strings.TrimSpace(text)
	if s.movedLocked() {
		return "", session.ErrMoved
	}
	if next != "" && !replace && s.draft != "" {
		next = s.draft + "\n" + next
	}
	if err := session.CheckDraft(s.spec.Kind, d.m.infoLocked(s).Status, next); err != nil {
		return "", err
	}
	s.draft, s.unsent = next, ""
	if s.submission == declined {
		s.submission = noSubmission
	}
	return next, nil
}

// SendShared types the text of a shared draft into a session and presses Enter, for someone who has seen
// exactly this text. It goes through the same checks as the draft of an agent. Nothing is typed while the
// session waits for an answer, or while another person has control of the terminal.
//
// take takes the text out of the draft, and fails if the draft is something else by now. It is only called
// once nothing else stands in the way, with the lock of the Manager, so it must not use the Manager. empty
// means that the sender has checked that the input of the CLI is empty.
//
// Without an error, the caller has to call deliver, which does the typing and returns why the text was not
// sent after all, or "".
func (m *Manager) SendShared(id string, by session.Seat, text string, empty bool, take func() error) (deliver func() session.Unsent, err error) {
	if err := m.Locked(); err != nil {
		return nil, err
	}
	s, err := m.running(id)
	if err != nil {
		return nil, err
	}
	// Not waited for: an agent can hold it for long, and the caller holds a lock of its own.
	if !s.sending.TryLock() {
		return nil, errors.New("Something is being typed into the terminal. Try again in a moment.")
	}
	// What an agent is typing is there first, so the input is then known to hold it.
	defer s.sending.Unlock()
	bracketed := s.term.mode(2004)
	next, keys := strings.TrimSpace(text), ""
	m.mu.Lock()
	status := m.infoLocked(s).Status
	switch {
	case !s.spec.Kind.IsAgent():
		err = errors.New("Only sessions of an AI CLI have a shared draft.")
	case !s.mayLocked(by):
		err = s.refusedLocked(by)
	case next == "":
		err = errors.New("There is no text to send.")
	default:
		err = session.CheckPersonSends(status)
	}
	if err == nil {
		err = session.CheckDraft(s.spec.Kind, status, next)
	}
	if err == nil && s.leftover && !empty {
		err = session.ErrLeftover
	}
	if err == nil {
		keys, err = session.KeysFor(next, bracketed)
	}
	if err == nil {
		err = take()
	}
	var events []session.ControlEvent
	if err == nil {
		// Sending is typing.
		events = m.claimLocked(s, by)
		s.typingLocked()
	}
	m.mu.Unlock()
	if err != nil {
		return nil, err
	}
	// The others are told in deliver, so that this calls nothing while the caller holds its lock.
	return func() (unsent session.Unsent) {
		m.tell(events)
		m.changed()
		m.deliver(s, keys, &by, func(u session.Unsent) { unsent = u })
		return unsent
	}, nil
}

// SharedAsked records that someone waits for the shared draft of a session to be sent, or not anymore. Only
// one text can wait at a time, so an agent on another computer cannot ask about its own one meanwhile.
func (m *Manager) SharedAsked(id string, waiting bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.sessions {
		if s.id == id {
			s.sharedAsked = waiting
		}
	}
}

// Ask asks the user whether to send the draft, and returns right away. Unlike Submit, it always asks.
func (d *Delegated) Ask() (session.Info, error) {
	i, _, err := d.submit(true)
	return i, err
}

// Send sends the draft without asking, because the user has chosen that for the other computer. If the
// input of the CLI may hold other text, it asks like Ask, and asked is true. Otherwise, it returns once
// everything is typed, or Info.Unsent says why it was not.
func (d *Delegated) Send() (i session.Info, asked bool, err error) { return d.submit(false) }

func (d *Delegated) submit(ask bool) (i session.Info, asked bool, err error) {
	m, s := d.m, d.s
	// Text that is being typed for an agent on this computer has to be there first.
	s.sending.Lock()
	bracketed := s.term != nil && s.term.mode(2004)
	m.mu.Lock()
	err = session.CheckSubmit(m.infoLocked(s).Status)
	if s.movedLocked() {
		err = session.ErrMoved
	}
	if err == nil && s.draft == "" {
		err = errors.New("There is no text to send.")
	}
	if err == nil && s.sharedAsked {
		err = errors.New("The shared draft of this session is waiting to be sent. Try again once it was sent or cleared.")
	}
	ask = ask || s.leftover
	if err == nil && !ask {
		err = s.agentMayLocked()
	}
	text := ""
	if err == nil && !ask {
		text, err = session.KeysFor(s.draft, bracketed)
	}
	switch {
	case err != nil:
	case ask:
		s.submission, s.confirmID, s.unsent = asking, rand.Text(), ""
		s.question = &session.SendQuestion{From: s.spec.Origin.Name, Text: s.draft}
		s.changedLocked()
	default:
		s.unsent = ""
		s.deliveringLocked()
	}
	i = m.infoLocked(s)
	m.mu.Unlock()
	s.sending.Unlock()
	if err != nil {
		return session.Info{}, false, err
	}
	m.changed()
	if !ask {
		m.deliverDraft(s, text)
		i = m.info(s)
	}
	return i, ask, nil
}

// Withdraw discards the drafts of all sessions that match, with the questions about them. match must
// not use the Manager. A text that the user has already agreed to is still sent.
func (m *Manager) Withdraw(match func(session.Info) bool) {
	m.mu.Lock()
	withdrawn := m.withdrawLocked(func(s *record) bool { return match(m.infoLocked(s)) })
	m.mu.Unlock()
	if withdrawn {
		m.changed()
	}
}

func (m *Manager) withdrawLocked(match func(*record) bool) (withdrawn bool) {
	for _, s := range m.sessions {
		if s.draft != "" && match(s) {
			s.discardLocked()
			s.changedLocked()
			withdrawn = true
		}
	}
	return withdrawn
}

// leaveFolderLocked is called when a project gets another folder. What the user has allowed agents on
// other computers was for the old one, so they lose the sessions that they opened there.
func (m *Manager) leaveFolderLocked(p *project) {
	m.withdrawLocked(func(s *record) bool { return s.project == p })
	for _, s := range m.sessions {
		if s.project == p && s.spec.Origin != nil && !s.spec.Origin.Moved {
			from := *s.spec.Origin // the old one is in use without the lock
			from.Moved = true
			s.spec.Origin = &from
			s.changedLocked()
		}
	}
}

// endDraftLocked empties the draft. The next text starts another one.
func (s *record) endDraftLocked() { s.draft, s.written, s.refused = "", false, false }

func (s *record) discardLocked() {
	if s.question != nil {
		s.question, s.submission = nil, noSubmission
	}
	if s.asked != nil { // it is asked about again later
		s.asked.state, s.asked = session.MessageWaiting, nil
	}
	if s.draft != "" {
		s.endDraftLocked()
		s.unsent = session.Withdrawn
	}
}

// deliverLocked starts typing the draft, now that the user has agreed.
func (m *Manager) deliverLocked(s *record, a session.Answer, bracketed bool) error {
	switch {
	case !a.Shown:
		return errors.New("This version of FoxTerm cannot show the text that would be sent. Update it on this computer.")
	case s.leftover && !a.Empty:
		return session.ErrLeftover
	}
	text, err := session.KeysFor(s.question.Text, bracketed)
	if err != nil {
		return err
	}
	if msg := s.asked; msg != nil {
		msg.chain = 1 // the user has seen it
		s.takeMessageLocked(msg)
		go m.deliverMessage(s, msg, text)
		return nil
	}
	s.deliveringLocked()
	go m.deliverDraft(s, text)
	return nil
}

// deliveringLocked ends the draft. The caller then calls deliverDraft with it.
func (s *record) deliveringLocked() {
	s.endDraftLocked()
	s.typingLocked()
}

// typingLocked starts a delivery, during which what the user types waits. The caller then calls deliver.
func (s *record) typingLocked() {
	s.question = nil
	s.submission, s.delivering, s.leftover = submitted, true, false
	s.changedLocked()
}

// deliverDraft delivers the draft of an agent, which is told if it was not sent.
func (m *Manager) deliverDraft(s *record, text string) {
	m.deliver(s, text, nil, func(u session.Unsent) { s.unsent = cmp.Or(u, s.unsent) })
}

// deliver types a text and presses Enter. What the user types meanwhile comes after that, so that it
// does not become part of the text. by is the person who sends it, or nil for an agent. done is called
// with why it was not sent, or "", with the lock of the Manager.
func (m *Manager) deliver(s *record, text string, by *session.Seat, done func(session.Unsent)) {
	s.sending.Lock()
	defer s.sending.Unlock()
	bracketed := s.term.mode(2004)
	// step does the next part, unless the session is no longer waiting for a prompt.
	step := func(fn func()) bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		// Someone else can have taken control since the person chose to send.
		if s.dead || s.state.Status() != session.Idle || by != nil && !s.mayLocked(*by) {
			return false
		}
		fn()
		return true
	}
	typed := step(func() {
		s.leftover, s.typedAfter, s.backslash, s.backslashes = true, true, false, false // until the CLI takes it
		s.input.push([]byte(text))
	})
	sent := false
	if typed {
		time.Sleep(pasteDelay)
		sent = step(func() {
			m.submittedLocked(s)
			if by != nil {
				s.sentByUserLocked()
			}
			s.input.push([]byte("\r"))
		})
	}
	if sent {
		time.Sleep(keyDelay) // so that the CLI does not take Enter and the next keys for a paste
	}
	m.update(s, func() {
		switch {
		case !typed:
			done(session.Withdrawn)
		case !sent:
			done(session.Incomplete)
		default:
			done("")
		}
		if !sent {
			s.submission = noSubmission
		}
		s.typeHeldLocked(bracketed)
	})
}

// typeHeldLocked ends a delivery, and types what the user has typed meanwhile.
func (s *record) typeHeldLocked(bracketed bool) {
	s.delivering = false
	if len(s.held) > 0 {
		held := s.typed.AsEnter(s.spec.Kind, s.state.InDialog(), string(s.held))
		s.noteLocked(held)
		s.typed.Enter(held, bracketed)
		s.input.push(s.held)
		s.held = nil
	}
}

// noteLocked notes input that does not come from a draft. It reports whether an open question has
// changed: the user has to check the input again.
func (s *record) noteLocked(data string) bool {
	keys := session.TypedKeys(data)
	if !s.spec.Kind.IsAgent() || keys == "" {
		return false
	}
	if s.state.LeavesText(s.spec.Kind, keys) {
		s.leftover, s.typedAfter = true, true
	}
	if text := strings.TrimRight(keys, "\r"); text != "" {
		s.backslashes = s.backslashes || strings.Contains(text, `\`)
		text = strings.NewReplacer(session.PasteStart, "", session.PasteEnd, "").Replace(text)
		s.backslash = strings.HasSuffix(text, `\`)
		// After Backspace or a cursor key, it can be any that was typed.
		if strings.ContainsFunc(text, func(r rune) bool { return r < 0x20 && r != '\n' && r != '\t' || r == 0x7f }) {
			s.backslash = s.backslashes
		}
	}
	if s.question == nil {
		return false
	}
	s.confirmID = rand.Text()
	s.changedLocked()
	return true
}

// enterLocked notes that data, which noteLocked has seen, presses Enter.
func (s *record) enterLocked(data string) {
	if s.state.InDialog() {
		return
	}
	if s.backslash {
		s.backslash = false
		return // Claude Code starts a new line, and the text stays
	}
	s.backslashes = false
	s.entered = time.Now()
	s.typedAfter = !strings.HasSuffix(data, "\r")
}

// takenLocked notes that the CLI took a prompt, so its input is empty except for what was typed since.
func (s *record) takenLocked() {
	if !s.entered.IsZero() && time.Since(s.entered) < enterTimeout {
		s.leftover = s.typedAfter
	}
	s.entered = time.Time{}
}
