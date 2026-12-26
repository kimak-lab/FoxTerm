package session

import (
	"cmp"
	"crypto/rand"
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

// The text of an agent on another computer is only typed once the user has agreed to send it, or if the
// user has chosen not to be asked. FoxTerm cannot read or clear the input of a CLI, so text that was typed
// before and then declined could be sent with the next prompt, without the user seeing it. What the user
// is shown is always all of the text that is sent.

// MaxDraft is the longest draft that can be sent, in characters.
const MaxDraft = 20_000

// enterTimeout is how long a CLI can take to report that it took a prompt. A later report is about
// another prompt, such as one that a CLI starts by itself.
const enterTimeout = 10 * time.Second

// SendQuestion asks the user whether to send a text of an agent on another computer.
type SendQuestion struct {
	// From is the name of that computer.
	From string `json:"from"`
	// Text is exactly what is typed if the user agrees.
	Text string `json:"text"`
	// Leftover means that the input of the CLI may hold other text, which would be sent as well. The
	// user has to clear it first.
	Leftover bool `json:"leftover"`
}

// Answer is what the user chose in the window.
type Answer struct {
	OK bool `json:"ok"`
	// Shown means that the window shows SendQuestion.Text.
	Shown bool `json:"shown"`
	// Empty means the user has checked that the input of the CLI is empty.
	Empty bool `json:"empty"`
}

// Unsent is why a text was not sent.
type Unsent string

const (
	// Withdrawn means the text was discarded, because the session went on without it or the agent
	// lost its access. Nothing was typed.
	Withdrawn Unsent = "withdrawn"
	// Incomplete means the session changed after the text was typed, so Enter was not pressed.
	Incomplete Unsent = "incomplete"
)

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
		return "", ErrMoved
	}
	if next != "" && !replace && s.draft != "" {
		next = s.draft + "\n" + next
	}
	if err := checkDraft(s.spec.Kind, d.m.infoLocked(s).Status, next); err != nil {
		return "", err
	}
	s.draft, s.unsent = next, ""
	if s.submission == declined {
		s.submission = noSubmission
	}
	return next, nil
}

// checkDraft decides whether a text that was not typed at the keyboard may be typed into a session and
// submitted: the draft of an agent on another computer, and a shared draft. The text has to be trimmed.
func checkDraft(k Kind, status Status, text string) error {
	if err := checkInput(k, status, text); err != nil {
		return err
	}
	switch {
	case text == "/":
		return errors.New("Type the whole command. A draft cannot choose from the list of commands.")
	case !utf8.ValidString(text) || strings.ContainsAny(text, "\u2028\u2029") || DropHidden(text) != text:
		return errors.New("The text contains characters that the user could not see.")
	case strings.HasSuffix(text, `\`):
		return errors.New("The text ends with a backslash, so Enter would only start a new line.")
	case utf8.RuneCountInString(text) > MaxDraft:
		return errors.New("The text would be longer than 20,000 characters.")
	}
	return nil
}

// ErrLeftover means that the input of the CLI may hold text that FoxTerm cannot see, which would be sent
// as well.
var ErrLeftover = errors.New("There may be other text in the terminal, which would be sent as well. Clear it first.")

// checkPersonSends says why a person cannot send a text now, in words for someone at the terminal.
func checkPersonSends(status Status) error {
	switch status {
	case Permission:
		return errors.New("The session is waiting for a permission decision. Answer it in the terminal first.")
	case Question:
		return errors.New("The session is showing a question. Answer it in the terminal first.")
	case Confirm:
		return errors.New("A question about sending is open for this session. Answer it first.")
	case Working:
		return errors.New("The session is still working. Send once it is done.")
	case Starting:
		return errors.New("The session is not ready. It may be waiting for an answer in the terminal.")
	case Ended, Saved:
		return errors.New("The session is not running.")
	}
	return nil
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
func (m *Manager) SendShared(id string, by Seat, text string, empty bool, take func() error) (deliver func() Unsent, err error) {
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
		err = checkPersonSends(status)
	}
	if err == nil {
		err = checkDraft(s.spec.Kind, status, next)
	}
	if err == nil && s.leftover && !empty {
		err = ErrLeftover
	}
	if err == nil {
		keys, err = keysFor(next, bracketed)
	}
	if err == nil {
		err = take()
	}
	var events []ControlEvent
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
	return func() (unsent Unsent) {
		m.tell(events)
		m.changed()
		m.deliver(s, keys, &by, func(u Unsent) { unsent = u })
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
func (d *Delegated) Ask() (Info, error) {
	i, _, err := d.submit(true)
	return i, err
}

// Send sends the draft without asking, because the user has chosen that for the other computer. If the
// input of the CLI may hold other text, it asks like Ask, and asked is true. Otherwise, it returns once
// everything is typed, or Info.Unsent says why it was not.
func (d *Delegated) Send() (i Info, asked bool, err error) { return d.submit(false) }

func (d *Delegated) submit(ask bool) (i Info, asked bool, err error) {
	m, s := d.m, d.s
	// Text that is being typed for an agent on this computer has to be there first.
	s.sending.Lock()
	bracketed := s.term != nil && s.term.mode(2004)
	m.mu.Lock()
	err = checkSubmit(m.infoLocked(s).Status)
	if s.movedLocked() {
		err = ErrMoved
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
		text, err = keysFor(s.draft, bracketed)
	}
	switch {
	case err != nil:
	case ask:
		s.submission, s.confirmID, s.unsent = asking, rand.Text(), ""
		s.question = &SendQuestion{From: s.spec.Origin.Name, Text: s.draft}
		s.changedLocked()
	default:
		s.unsent = ""
		s.deliveringLocked()
	}
	i = m.infoLocked(s)
	m.mu.Unlock()
	s.sending.Unlock()
	if err != nil {
		return Info{}, false, err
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
func (m *Manager) Withdraw(match func(Info) bool) {
	m.mu.Lock()
	withdrawn := m.withdrawLocked(func(s *session) bool { return match(m.infoLocked(s)) })
	m.mu.Unlock()
	if withdrawn {
		m.changed()
	}
}

func (m *Manager) withdrawLocked(match func(*session) bool) (withdrawn bool) {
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
	m.withdrawLocked(func(s *session) bool { return s.project == p })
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
func (s *session) endDraftLocked() { s.draft, s.written, s.refused = "", false, false }

func (s *session) discardLocked() {
	if s.question != nil {
		s.question, s.submission = nil, noSubmission
	}
	if s.draft != "" {
		s.endDraftLocked()
		s.unsent = Withdrawn
	}
}

// keysFor returns what has to be typed for a text, without Enter.
func keysFor(text string, bracketed bool) (string, error) {
	if bracketed {
		return pasteStart + text + pasteEnd, nil
	}
	if strings.ContainsAny(text, "\n\t") {
		return "", errors.New("The session does not accept text with several lines right now, because each line could be submitted.")
	}
	return text, nil
}

// deliverLocked starts typing the draft, now that the user has agreed.
func (m *Manager) deliverLocked(s *session, a Answer, bracketed bool) error {
	switch {
	case !a.Shown:
		return errors.New("This version of FoxTerm cannot show the text that would be sent. Update it on this computer.")
	case s.leftover && !a.Empty:
		return ErrLeftover
	}
	text, err := keysFor(s.question.Text, bracketed)
	if err != nil {
		return err
	}
	s.deliveringLocked()
	go m.deliverDraft(s, text)
	return nil
}

// deliveringLocked ends the draft. The caller then calls deliverDraft with it.
func (s *session) deliveringLocked() {
	s.endDraftLocked()
	s.typingLocked()
}

// typingLocked starts a delivery, during which what the user types waits. The caller then calls deliver.
func (s *session) typingLocked() {
	s.question = nil
	s.submission, s.delivering, s.leftover = submitted, true, false
	s.changedLocked()
}

// deliverDraft delivers the draft of an agent, which is told if it was not sent.
func (m *Manager) deliverDraft(s *session, text string) {
	m.deliver(s, text, nil, func(u Unsent) { s.unsent = cmp.Or(u, s.unsent) })
}

// deliver types a text and presses Enter. What the user types meanwhile comes after that, so that it
// does not become part of the text. by is the person who sends it, or nil for an agent. done is called
// with why it was not sent, or "", with the lock of the Manager.
func (m *Manager) deliver(s *session, text string, by *Seat, done func(Unsent)) {
	s.sending.Lock()
	defer s.sending.Unlock()
	bracketed := s.term.mode(2004)
	// step does the next part, unless the session is no longer waiting for a prompt.
	step := func(fn func()) bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		// Someone else can have taken control since the person chose to send.
		if s.dead || s.state.status() != Idle || by != nil && !s.mayLocked(*by) {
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
				s.state.sentByAgent = false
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
			done(Withdrawn)
		case !sent:
			done(Incomplete)
		default:
			done("")
		}
		if !sent {
			s.submission = noSubmission
		}
		s.delivering = false
		if len(s.held) > 0 {
			held := s.asEnterLocked(string(s.held))
			s.noteLocked(held)
			s.typed.enter(held, bracketed)
			s.input.push(s.held)
			s.held = nil
		}
	})
}

// noteLocked notes input that does not come from a draft. It reports whether an open question has
// changed: the user has to check the input again.
func (s *session) noteLocked(data string) bool {
	keys := typedKeys(data)
	if !s.spec.Kind.IsAgent() || keys == "" {
		return false
	}
	if s.leavesTextLocked(keys) {
		s.leftover, s.typedAfter = true, true
	}
	if text := strings.TrimRight(keys, "\r"); text != "" {
		s.backslashes = s.backslashes || strings.Contains(text, `\`)
		text = strings.NewReplacer(pasteStart, "", pasteEnd, "").Replace(text)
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

// inDialogLocked reports whether a dialog of the CLI is open that takes the keys. While it starts for the
// first time, that can be the one that asks to trust the folder.
func (s *session) inDialogLocked() bool {
	status := s.state.status()
	return status == Question || status == Permission || status == Starting && !s.state.ready
}

// leavesTextLocked is leavesText for what is on the screen now. A dialog of Claude Code can count as
// open for a while after it was answered. The keys after the answer are then not for the dialog.
func (s *session) leavesTextLocked(keys string) bool {
	// Between turns, a dialog of a background agent may be open or not, so keys can go to the input.
	if !s.inDialogLocked() || s.state.phase == Idle {
		return leavesText(keys, false)
	}
	if s.spec.Kind != Claude || s.state.status() != Permission || !dialogKeys.MatchString(keys) {
		return leavesText(keys, true)
	}
	for keys != "" && s.state.unanswered > 0 {
		key := dialogKey.FindString(keys)
		keys = keys[len(key):]
		switch {
		case !answerKey.MatchString(key):
			s.state.moved = true
		case s.state.moved || !strings.Contains("\r1yYnN", key):
			// Such as "Yes, and do not ask again", which can answer all of them.
			s.state.unanswered, s.state.moved = 0, false
		default:
			s.state.unanswered--
		}
	}
	return leavesText(keys, false)
}

// enterLocked notes that data, which noteLocked has seen, presses Enter.
func (s *session) enterLocked(data string) {
	if s.inDialogLocked() {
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
func (s *session) takenLocked() {
	if !s.entered.IsZero() && time.Since(s.entered) < enterTimeout {
		s.leftover = s.typedAfter
	}
	s.entered = time.Time{}
}
