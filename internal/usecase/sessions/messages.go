package sessions

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"strings"
	"time"

	"foxterm/internal/domain/session"
)

// Messages between the agents of a project wait here until the session that they are for is ready for a prompt. They are then
// typed like the draft of an agent on another computer, see draft.go: the user is asked first unless they turned that off, sees
// all of the text, and nothing is typed before that.

const (
	// messagePoll is for what does not change the session, such as unlocking FoxTerm.
	messagePoll = time.Second
	// messageTimeout is how long SendMessage waits to tell what became of a message to a session that is ready.
	messageTimeout = 2 * time.Second
)

// sender is either a session or a bot.
type sender struct {
	session *record
	bot     session.BotSender
}

// key is different for each sender.
func (f sender) key() string {
	if f.session == nil {
		return botKey(f.bot.Chat)
	}
	return f.session.id
}

func (f sender) addressLocked() string {
	if f.session == nil {
		return f.bot.Address
	}
	return f.session.addressLocked()
}

func botKey(chat string) string { return session.BotMark + chat }

type message struct {
	id    string
	from  sender
	text  string
	state session.MessageState
	// chain counts the messages that led to this one since the user last sent something, with this one. It is 0 for one of a
	// bot, which has no limit.
	chain int
	// allowed means that the user has allowed this text in the chat with the bot.
	allowed bool
}

func (s *record) addressLocked() string { return s.project.name + "/" + s.spec.Name }

// messengerLocked reports whether the agent in a session can send and get messages. One that was opened from another computer
// cannot: what the user allowed there does not include their other sessions.
func (s *record) messengerLocked() bool {
	return s.spec.Kind.IsAgent() && s.spec.Origin == nil && s.pty != nil && !s.dead
}

func (m *Manager) messenger(id string) (*record, error) {
	if s := m.find(func(s *record) bool { return s.id == id && s.messengerLocked() }); s != nil {
		return s, nil
	}
	return nil, session.ErrNoMessages
}

// Peers lists the sessions that the agent in a session can send messages to.
func (m *Manager) Peers(id string) ([]session.Peer, error) {
	if err := m.Locked(); err != nil {
		return nil, err
	}
	from, err := m.messenger(id)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []session.Peer{}
	for _, s := range m.sessions {
		if s == from || s.project != from.project || !s.messengerLocked() {
			continue
		}
		p := session.Peer{Name: s.addressLocked(), Kind: s.spec.Kind, Status: m.infoLocked(s).Status}
		if last := s.lastFrom[from.id]; last != nil {
			p.Last = last.state
		}
		out = append(out, p)
	}
	return out, nil
}

// BotPeers lists the sessions that a bot can send messages to, which are the ones of all projects.
func (m *Manager) BotPeers(b session.BotSender) ([]session.Peer, error) {
	if err := m.Locked(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []session.Peer{}
	for _, s := range m.sessions {
		if !s.messengerLocked() {
			continue
		}
		p := session.Peer{Name: s.addressLocked(), Kind: s.spec.Kind, Status: m.infoLocked(s).Status}
		if last := s.lastFrom[botKey(b.Chat)]; last != nil {
			p.Last = last.state
		}
		out = append(out, p)
	}
	return out, nil
}

// BotsOf lists the bots that have written to a session, which its agent can answer.
func (m *Manager) BotsOf(id string) ([]session.Peer, error) {
	if err := m.Locked(); err != nil {
		return nil, err
	}
	s, err := m.messenger(id)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []session.Peer{}
	for _, msg := range s.lastFrom {
		if msg.from.session == nil {
			out = append(out, session.Peer{Name: msg.from.bot.Address})
		}
	}
	slices.SortFunc(out, func(a, b session.Peer) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// Answering returns the session with this ID if its agent may write to a bot, which has to have written to it before.
func (m *Manager) Answering(id string, b session.BotSender) (session.Info, error) {
	if err := m.Locked(); err != nil {
		return session.Info{}, err
	}
	s, err := m.messenger(id)
	if err != nil {
		return session.Info{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if s.lastFrom[botKey(b.Chat)] == nil {
		return session.Info{}, session.ErrNoBot(b.Address)
	}
	return m.infoLocked(s), nil
}

// SendFromBot is SendMessage for a bot, which can write to the sessions of all projects. allowed means that the user has
// allowed this text for this session in the chat, so that they are not asked again.
func (m *Manager) SendFromBot(ctx context.Context, b session.BotSender, to, text string, allowed bool) (session.MessageState, error) {
	if err := m.Locked(); err != nil {
		return "", err
	}
	s := m.find(func(s *record) bool { return s.messengerLocked() && s.addressLocked() == to })
	if s == nil {
		return "", session.ErrNoSession(to)
	}
	return m.leave(ctx, s, to, &message{from: sender{bot: b}, text: text, allowed: allowed})
}

// SendMessage sends a text from the agent in a session to the one in another session of the same project. It does not wait for
// an answer, or until a session that is busy takes it.
func (m *Manager) SendMessage(ctx context.Context, id, to, text string) (session.MessageState, error) {
	if err := m.Locked(); err != nil {
		return "", err
	}
	from, err := m.messenger(id)
	if err != nil {
		return "", err
	}
	s := m.find(func(s *record) bool {
		return s != from && s.project == from.project && s.messengerLocked() && s.addressLocked() == to
	})
	if s == nil {
		return "", session.ErrNoPeer(to)
	}
	return m.leave(ctx, s, to, &message{from: sender{session: from}, text: text})
}

// leave puts a message into the inbox of a session.
func (m *Manager) leave(ctx context.Context, s *record, to string, msg *message) (session.MessageState, error) {
	m.mu.Lock()
	err := session.CheckMessage(s.spec.Kind, msg.from.addressLocked(), msg.text)
	switch {
	case err != nil:
	case s.dead:
		err = session.ErrNoPeer(to)
	case len(s.inbox) >= session.MaxMessages:
		err = session.ErrManyWait
	}
	if err != nil {
		m.mu.Unlock()
		return "", err
	}
	msg.id, msg.state = rand.Text(), session.MessageWaiting
	if from := msg.from.session; from != nil {
		msg.chain = from.chain + 1
	}
	s.inbox = append(s.inbox, msg)
	if s.lastFrom == nil {
		s.lastFrom = map[string]*message{}
	}
	s.lastFrom[msg.from.key()] = msg
	ready := m.infoLocked(s).Status == session.Idle
	m.pumpLocked(s)
	m.mu.Unlock()
	m.changed()

	state := func() session.MessageState {
		m.mu.Lock()
		defer m.mu.Unlock()
		return msg.state
	}
	if ready {
		m.until(ctx, s, messageTimeout, func(session.Info) bool { return state() != session.MessageWaiting })
	}
	return state(), nil
}

// Messages returns the ones that wait for a session. Only the user gets them.
func (m *Manager) Messages(id string) ([]session.Message, error) {
	if err := m.Locked(); err != nil {
		return nil, err
	}
	s, err := m.running(id)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []session.Message{}
	for _, msg := range s.inbox {
		out = append(out, session.Message{ID: msg.id, From: msg.from.addressLocked(), Text: msg.text})
	}
	return out, nil
}

// CancelMessage removes a message that waits for a session.
func (m *Manager) CancelMessage(id, which string) error {
	if err := m.Locked(); err != nil {
		return err
	}
	s, err := m.running(id)
	if err != nil {
		return err
	}
	m.mu.Lock()
	dropped := s.dropMessagesLocked(func(x *message) bool { return x.id == which })
	m.mu.Unlock()
	if !dropped {
		return errors.New("The message is not waiting anymore.")
	}
	m.changed()
	return nil
}

func (s *record) dropMessagesLocked(match func(*message) bool) bool {
	n := len(s.inbox)
	s.inbox = slices.DeleteFunc(s.inbox, func(msg *message) bool {
		if !match(msg) {
			return false
		}
		if s.asked == msg {
			s.question, s.submission, s.asked = nil, noSubmission, nil
		}
		msg.state, msg.text = session.MessageDropped, ""
		return true
	})
	if len(s.inbox) == n {
		return false
	}
	s.changedLocked()
	return true
}

// pumpLocked makes sure that something delivers the messages of a session.
func (m *Manager) pumpLocked(s *record) {
	if !s.pumping {
		s.pumping = true
		go m.pump(s)
	}
}

func (m *Manager) pump(s *record) {
	tick := time.NewTicker(messagePoll)
	defer tick.Stop()
	for {
		m.mu.Lock()
		over := s.dead || m.closed
		if over {
			s.dropMessagesLocked(func(*message) bool { return true })
		}
		if len(s.inbox) == 0 {
			s.pumping = false
			m.mu.Unlock()
			if over {
				m.changed()
			}
			return
		}
		changed := s.changed
		m.mu.Unlock()
		m.nextMessage(s)
		select {
		case <-changed:
		case <-tick.C:
		}
	}
}

// nextMessage delivers the first message, or asks the user about it, if the session is ready for that.
func (m *Manager) nextMessage(s *record) {
	if m.Locked() != nil || !s.sending.TryLock() {
		return
	}
	bracketed, skip := s.term.mode(2004), m.skipConfirm(s)
	m.mu.Lock()
	// Without bracketed paste, each line would be submitted. The CLIs turn it on when they are ready.
	if len(s.inbox) == 0 || s.dead || s.delivering || s.sharedAsked || !bracketed || m.infoLocked(s).Status != session.Idle || s.agentMayLocked() != nil {
		m.mu.Unlock()
		s.sending.Unlock()
		return
	}
	msg := s.inbox[0]
	from := msg.from.addressLocked()
	text := session.MessageText(from, msg.text)
	long := msg.chain > session.MaxMessageChain
	keys, err := session.KeysFor(text, bracketed)
	ask := !skip && !msg.allowed || s.leftover || long || err != nil
	if ask {
		s.submission, s.confirmID, s.asked = asking, rand.Text(), msg
		s.question = &session.SendQuestion{From: from, Text: text, Agent: true, Long: long}
		msg.state = session.MessageAsking
		s.changedLocked()
	} else {
		s.takeMessageLocked(msg)
	}
	m.mu.Unlock()
	s.sending.Unlock()
	m.changed()
	if !ask {
		m.deliverMessage(s, msg, keys)
	}
}

// takeMessageLocked starts the delivery of a message. The caller then calls deliverMessage.
func (s *record) takeMessageLocked(msg *message) {
	s.inbox, s.asked = slices.DeleteFunc(s.inbox, func(x *message) bool { return x == msg }), nil
	s.chain = msg.chain // before the CLI can answer
	s.typingLocked()
}

func (m *Manager) deliverMessage(s *record, msg *message, keys string) {
	m.deliver(s, keys, nil, func(u session.Unsent) {
		if u != "" { // the session went on without it, so it waits again
			msg.state = session.MessageWaiting
			s.inbox = slices.Insert(s.inbox, 0, msg)
			m.pumpLocked(s)
			return
		}
		msg.state, msg.text = session.MessageDelivered, ""
	})
}

// declineMessageLocked removes the message that the user was asked about.
func (s *record) declineMessageLocked() {
	if msg := s.asked; msg != nil {
		s.inbox, s.asked = slices.DeleteFunc(s.inbox, func(x *message) bool { return x == msg }), nil
		msg.state, msg.text = session.MessageDeclined, ""
	}
}

// sentByUserLocked notes that the user sends a prompt.
func (s *record) sentByUserLocked() {
	s.state.Sent(false)
	s.chain = 0
}
