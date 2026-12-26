package sessions

import (
	"testing"

	"foxterm/internal/domain/session"
	"foxterm/internal/infra/pty"
)

// Pasted lines are text for the program, so they must not answer the question of an agent.
func TestPasteDoesNotConfirm(t *testing.T) {
	m, err := NewManager(Config{Ports: ports})
	if err != nil {
		t.Fatal(err)
	}
	s := &record{
		id: "a", project: &project{}, state: *play(session.Event{Name: "SessionStart"}), pty: &pty.PTY{},
		term: testTerminal(20, 5), input: newQueue(), changed: make(chan struct{}), submission: asking, confirmID: "question",
	}
	m.sessions = append(m.sessions, s)
	s.term.write([]byte("\x1b[?2004h"))

	const paste = "\x1b[200~one\rtwo\x1b[201~"
	if err := m.Input("a", paste, ""); err != nil {
		t.Fatal(err)
	}
	if i := m.info(s); i.Status != session.Confirm || i.ConfirmID != "question" {
		t.Fatalf("%+v", i)
	}
	if m.Input("a", "x\r", "") == nil {
		t.Error("Enter was accepted without the question")
	}
	if got := string(s.input.buf); got != paste {
		t.Errorf("typed %q", got)
	}
	if err := m.Input("a", "y\r", "question"); err != nil {
		t.Fatal(err)
	}
	if i := m.info(s); i.Status != session.Working || i.ConfirmID != "" {
		t.Errorf("%+v", i)
	}
}
