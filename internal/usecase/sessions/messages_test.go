package sessions

import (
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"foxterm/internal/domain/session"
	"foxterm/internal/infra/pty"
)

// chat has sessions whose input goes nowhere, so that a test sees every byte.
type chat struct {
	*Manager
	t      *testing.T
	locked atomic.Bool
}

func newChat(t *testing.T, skipConfirm bool) *chat {
	t.Helper()
	c := &chat{t: t}
	m, err := NewManager(Config{Ports: ports, Options: session.Options{SkipConfirm: skipConfirm}, Locked: func() error {
		if c.locked.Load() {
			return errors.New("locked")
		}
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	c.Manager = m
	t.Cleanup(func() { m.mu.Lock(); m.closed = true; m.mu.Unlock() })
	shop := &project{id: "shop", name: "shop"}
	c.add(shop, "a", session.Claude)
	c.add(shop, "b", session.Codex)
	c.add(shop, "sh", session.Shell)
	c.add(shop, "far", session.Claude).spec.Origin = &session.Origin{Device: "id", Name: "laptop"}
	c.add(&project{id: "blog", name: "blog"}, "c", session.Claude)
	return c
}

func (c *chat) add(p *project, name string, kind session.Kind) *record {
	s := &record{
		id: name, project: p, state: session.NewState(kind, ""), pty: &pty.PTY{}, spec: spec{Kind: kind, Name: name},
		term: testTerminal(20, 5), input: newQueue(), changed: make(chan struct{}),
	}
	if kind != session.Shell {
		s.state = *play(session.Event{Name: "SessionStart"})
	}
	s.term.write([]byte("\x1b[?2004h"))
	c.mu.Lock()
	c.sessions = append(c.sessions, s)
	c.mu.Unlock()
	return s
}

func (c *chat) at(id string) *record {
	c.t.Helper()
	s, err := c.byID(id)
	if err != nil {
		c.t.Fatal(err)
	}
	return s
}

func (c *chat) send(from, to, text string, want session.MessageState) {
	c.t.Helper()
	if got, err := c.SendMessage(c.t.Context(), from, to, text); err != nil || got != want {
		c.t.Fatalf("%s to %s: %q %v, not %q", from, to, got, err, want)
	}
}

func (c *chat) until(what string, done func() bool) {
	c.t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !done(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			c.t.Fatal("never: " + what)
		}
	}
}

// typed returns what was typed into a session since the last call.
func (c *chat) typed(id string) string {
	q := c.at(id).input
	q.mu.Lock()
	defer q.mu.Unlock()
	out := string(q.buf)
	q.buf = nil
	return out
}

func (c *chat) status(id string) session.Info { return c.info(c.at(id)) }

// turn plays the start or the end of a turn.
func (c *chat) turn(id string, status session.Status) {
	s := c.at(id)
	c.update(s, func() {
		if status == session.Working {
			s.takenLocked()
			s.state.Apply(session.Claude, session.Event{Name: "UserPromptSubmit", SessionID: "x"})
		} else {
			s.state.Apply(session.Claude, session.Event{Name: "Stop"})
		}
		s.reactedLocked()
	})
}

func (c *chat) delivered(id, from, text string) {
	c.t.Helper()
	got := ""
	c.until(text+" is delivered", func() bool { got += c.typed(id); return strings.HasSuffix(got, "\r") })
	if want := pasted(session.MessageText(from, text)); got != want {
		c.t.Fatalf("typed %q, not %q", got, want)
	}
}

func TestMessageIsDelivered(t *testing.T) {
	t.Parallel()
	c := newChat(t, true)
	c.send("a", "shop/b", "look", session.MessageDelivered)
	c.delivered("b", "shop/a", "look")
	c.turn("b", session.Working)

	// The answer comes while the first one is still busy, and waits.
	c.turn("a", session.Working)
	c.send("b", "shop/a", "done", session.MessageWaiting)
	c.send("b", "shop/a", "more", session.MessageWaiting)
	if got, i := c.typed("a"), c.status("a"); got != "" || i.Messages != 2 {
		t.Fatalf("%q %+v", got, i)
	}
	c.turn("a", session.Idle)
	c.delivered("a", "shop/b", "done")
	c.turn("a", session.Working)
	if got := c.typed("a"); got != "" {
		t.Fatalf("both at once: %q", got)
	}
	c.turn("a", session.Idle)
	c.delivered("a", "shop/b", "more")

	c.until("the state", func() bool {
		p, err := c.Peers("b")
		return err == nil && len(p) == 1 && p[0].Name == "shop/a" && p[0].Last == session.MessageDelivered
	})
}

func TestMessageOnlyReachesTheProject(t *testing.T) {
	t.Parallel()
	c := newChat(t, true)
	c.add(c.at("a").project, "ended", session.Claude).dead = true
	for _, to := range []string{"shop/a", "shop/sh", "shop/far", "blog/c", "shop/ended", "b", "shop/none"} {
		if _, err := c.SendMessage(t.Context(), "a", to, "x"); err == nil || err.Error() != session.ErrNoPeer(to).Error() {
			t.Errorf("%s: %v", to, err)
		}
	}
	for _, from := range []string{"sh", "far", "ended", "none"} {
		if _, err := c.SendMessage(t.Context(), from, "shop/b", "x"); !errors.Is(err, session.ErrNoMessages) {
			t.Errorf("%s: %v", from, err)
		}
		if _, err := c.Peers(from); !errors.Is(err, session.ErrNoMessages) {
			t.Errorf("%s: %v", from, err)
		}
	}
	if p, err := c.Peers("a"); err != nil || len(p) != 1 || p[0].Name != "shop/b" {
		t.Errorf("%+v %v", p, err)
	}
	if got := c.typed("b"); got != "" {
		t.Errorf("typed %q", got)
	}
}

func TestMessageAsksTheUser(t *testing.T) {
	t.Parallel()
	c := newChat(t, false)
	c.send("a", "shop/b", "one", session.MessageAsking)
	i := c.status("b")
	if i.Status != session.Confirm || i.Question == nil || !i.Question.Agent || i.Question.Long || i.Question.From != "shop/a" || i.Question.Text != session.MessageText("shop/a", "one") {
		t.Fatalf("%+v", i)
	}
	if err := c.Answer("b", i.ConfirmID, session.Answer{OK: false}); err != nil {
		t.Fatal(err)
	}
	if p, _ := c.Peers("a"); p[0].Last != session.MessageDeclined || c.status("b").Messages != 0 {
		t.Fatalf("%+v", p)
	}

	c.send("a", "shop/b", "two", session.MessageAsking)
	// The user sends something else first. The question comes back after that.
	c.turn("b", session.Working)
	if i := c.status("b"); i.Question != nil || i.Messages != 1 {
		t.Fatalf("%+v", i)
	}
	if got := c.typed("b"); got != "" {
		t.Fatalf("typed %q before the user agreed", got)
	}
	c.turn("b", session.Idle)
	c.until("asked again", func() bool { return c.status("b").Question != nil })
	i = c.status("b")
	if err := c.Answer("b", i.ConfirmID, session.Answer{OK: true}); err == nil {
		t.Error("sent by a window that does not show the text")
	}
	if err := c.Answer("b", i.ConfirmID, session.Answer{OK: true, Shown: true}); err != nil {
		t.Fatal(err)
	}
	c.delivered("b", "shop/a", "two")
}

// What the user has typed would be sent as well.
func TestMessageAsksWithOtherText(t *testing.T) {
	t.Parallel()
	c := newChat(t, true)
	if err := c.Input("b", "my own", ""); err != nil {
		t.Fatal(err)
	}
	c.send("a", "shop/b", "x", session.MessageAsking)
	if i := c.status("b"); !i.Question.Leftover {
		t.Errorf("%+v", i.Question)
	}
	if got := c.typed("b"); got != "my own" {
		t.Errorf("typed %q", got)
	}
}

func TestMessageChain(t *testing.T) {
	t.Parallel()
	c := newChat(t, true)
	names := []string{"a", "b"}
	pass := func(n int, want session.MessageState) {
		t.Helper()
		c.send(names[n%2], "shop/"+names[(n+1)%2], "x", want)
	}
	for n := range session.MaxMessageChain {
		pass(n, session.MessageDelivered)
		c.turn(names[(n+1)%2], session.Working)
		c.turn(names[(n+1)%2], session.Idle)
	}
	// The next one is from a to b, and the user decides about it although they turned that off.
	c.typed("a")
	c.typed("b")
	pass(0, session.MessageAsking)
	i := c.status("b")
	if !i.Question.Long {
		t.Fatalf("%+v", i.Question)
	}
	if err := c.Answer("b", i.ConfirmID, session.Answer{OK: true, Shown: true}); err != nil {
		t.Fatal(err)
	}
	c.delivered("b", "shop/a", "x")
	c.turn("b", session.Working)
	c.turn("b", session.Idle)
	pass(1, session.MessageDelivered)
	if n := c.at("a").chain; n != 2 {
		t.Errorf("chain is %d", n)
	}
	c.turn("a", session.Working)
	c.turn("a", session.Idle)
	// A prompt of the user starts over.
	if err := c.Input("a", "go on\r", ""); err != nil {
		t.Fatal(err)
	}
	if n := c.at("a").chain; n != 0 {
		t.Errorf("chain is %d", n)
	}
}

func TestMessagesWait(t *testing.T) {
	t.Parallel()
	c := newChat(t, true)
	c.turn("b", session.Working)
	for range session.MaxMessages {
		c.send("a", "shop/b", "x", session.MessageWaiting)
	}
	if _, err := c.SendMessage(t.Context(), "a", "shop/b", "x"); !errors.Is(err, session.ErrManyWait) {
		t.Error(err)
	}
	list, err := c.Messages("b")
	if err != nil || len(list) != session.MaxMessages || list[0].From != "shop/a" || list[0].Text != "x" {
		t.Fatalf("%+v %v", list, err)
	}
	if err := c.CancelMessage("b", list[3].ID); err != nil {
		t.Fatal(err)
	}
	if c.CancelMessage("b", list[3].ID) == nil {
		t.Error("removed twice")
	}
	left, _ := c.Messages("b")
	if len(left) != session.MaxMessages-1 || slices.ContainsFunc(left, func(m session.Message) bool { return m.ID == list[3].ID }) {
		t.Errorf("%+v", left)
	}
	// Nothing is delivered while FoxTerm is locked, or while another person types there.
	c.locked.Store(true)
	time.Sleep(100 * time.Millisecond) // the change above has woken the delivery, which may have looked at the lock before
	c.turn("b", session.Idle)
	time.Sleep(50 * time.Millisecond)
	c.mu.Lock()
	c.holdLocked(c.at0("b"), session.Seat{Person: session.Person{ID: "rani", Name: "Rani"}})
	c.mu.Unlock()
	c.locked.Store(false)
	time.Sleep(messagePoll + 200*time.Millisecond)
	if got := c.typed("b"); got != "" {
		t.Fatalf("typed %q", got)
	}

	c.turn("a", session.Working)
	c.send("b", "shop/a", "x", session.MessageWaiting)
	s := c.at("a")
	c.update(s, func() { s.dead = true })
	c.until("dropped", func() bool { return c.status("a").Messages == 0 })
}

// at0 is at for a caller that holds the lock.
func (c *chat) at0(id string) *record {
	return c.sessions[slices.IndexFunc(c.sessions, func(s *record) bool { return s.id == id })]
}
