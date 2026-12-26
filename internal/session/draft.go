package session

import (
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

// MaxDraft is the longest text that an agent on another computer can send, in characters.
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
	if err := checkInput(s.spec.Kind, d.m.infoLocked(s).Status, next); err != nil {
		return "", err
	}
	switch {
	case next == "/":
		return "", errors.New("Type the whole command. The list of commands is not available from another computer.")
	case !utf8.ValidString(next) || strings.ContainsAny(next, "\u2028\u2029") || DropHidden(next) != next:
		return "", errors.New("The text contains characters that the user could not see.")
	case strings.HasSuffix(next, `\`):
		return "", errors.New("The text ends with a backslash, so Enter would only start a new line.")
	case utf8.RuneCountInString(next) > MaxDraft:
		return "", errors.New("The text would be longer than 20,000 characters. Nothing was added.")
	}
	s.draft, s.unsent = next, ""
	if s.submission == declined {
		s.submission = noSubmission
	}
	return next, nil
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
	ask = ask || s.leftover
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
		m.deliver(s, text)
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
		return errors.New("There may be other text in the terminal, which would be sent as well. Clear it first.")
	}
	text, err := keysFor(s.question.Text, bracketed)
	if err != nil {
		return err
	}
	s.deliveringLocked()
	go m.deliver(s, text)
	return nil
}

// deliveringLocked ends the draft. The caller then calls deliver with it.
func (s *session) deliveringLocked() {
	s.endDraftLocked()
	s.question = nil
	s.submission, s.delivering, s.leftover = submitted, true, false
	s.changedLocked()
}

// deliver types a text and presses Enter. What the user types meanwhile comes after that, so that it
// does not become part of the text.
func (m *Manager) deliver(s *session, text string) {
	s.sending.Lock()
	defer s.sending.Unlock()
	bracketed := s.term.mode(2004)
	// step does the next part, unless the session is no longer waiting for a prompt.
	step := func(fn func()) bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		if s.dead || s.state.status() != Idle {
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
			s.input.push([]byte("\r"))
		})
	}
	if sent {
		time.Sleep(keyDelay) // so that the CLI does not take Enter and the next keys for a paste
	}
	m.update(s, func() {
		switch {
		case !typed:
			s.unsent = Withdrawn
		case !sent:
			s.unsent = Incomplete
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
