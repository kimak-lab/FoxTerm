package sessions

import (
	"context"
	"testing"
	"time"

	"foxterm/internal/domain/session"
	"foxterm/internal/infra/pty"
)

// The turn tells whether the user or an agent waits for its result.
func TestTurnSender(t *testing.T) {
	// A session whose input goes nowhere, so that the test is the CLI.
	newSession := func(t *testing.T, skipConfirm bool) (*Manager, *record) {
		t.Helper()
		m, err := NewManager(Config{Ports: ports, Options: session.Options{SkipConfirm: skipConfirm}})
		if err != nil {
			t.Fatal(err)
		}
		s := &record{
			id: "a", project: &project{name: "shop"}, state: *play(session.Event{Name: "SessionStart"}), pty: &pty.PTY{},
			spec: spec{Kind: session.Claude, Name: "a"},
			term: testTerminal(20, 5), input: newQueue(), changed: make(chan struct{}),
		}
		m.sessions = append(m.sessions, s)
		return m, s
	}
	hook := func(t *testing.T, m *Manager, names ...string) {
		t.Helper()
		for _, name := range names {
			if err := m.Hook("a", session.Event{Name: name, Tool: "Bash"}); err != nil {
				t.Fatal(err)
			}
		}
	}
	enter := func(t *testing.T, m *Manager, confirmID string) {
		t.Helper()
		if err := m.Input("a", "\r", confirmID); err != nil {
			t.Fatal(err)
		}
	}
	// ask is an agent that types a text and calls Submit, and then stops waiting for the answer.
	ask := func(t *testing.T, m *Manager) string {
		t.Helper()
		if _, err := m.Type("shop/a", "hello"); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
		defer cancel()
		i, err := m.Submit(ctx, "shop/a")
		if err != nil || i.Status != session.Confirm {
			t.Fatal(i.Status, err)
		}
		return i.ConfirmID
	}
	byAgent := func(t *testing.T, m *Manager, s *record, number int, want bool) {
		t.Helper()
		if turn := m.info(s).Turn; turn == nil || turn.Number != number || turn.ByAgent != want {
			t.Errorf("turn %+v, want number %d by agent %t", turn, number, want)
		}
	}

	t.Run("the user types", func(t *testing.T) {
		m, s := newSession(t, false)
		enter(t, m, "")
		hook(t, m, "UserPromptSubmit", "Stop")
		byAgent(t, m, s, 1, false)
	})
	t.Run("an agent sends without asking", func(t *testing.T) {
		m, s := newSession(t, true)
		if _, err := m.Submit(t.Context(), "shop/a"); err != nil {
			t.Fatal(err)
		}
		hook(t, m, "UserPromptSubmit", "Stop")
		byAgent(t, m, s, 1, true)

		// Claude Code can start a turn by itself, which is still about what the agent asked.
		hook(t, m, "UserPromptSubmit", "Stop")
		byAgent(t, m, s, 2, true)

		enter(t, m, "")
		hook(t, m, "UserPromptSubmit", "Stop")
		byAgent(t, m, s, 3, false)
	})
	t.Run("the user presses Send", func(t *testing.T) {
		m, s := newSession(t, false)
		if err := m.Confirm("a", ask(t, m), true); err != nil {
			t.Fatal(err)
		}
		hook(t, m, "UserPromptSubmit", "Stop")
		byAgent(t, m, s, 1, true)
	})
	t.Run("the user presses Enter to send", func(t *testing.T) {
		m, s := newSession(t, false)
		enter(t, m, ask(t, m))
		hook(t, m, "UserPromptSubmit", "Stop")
		byAgent(t, m, s, 1, true)
	})
	t.Run("the user declines, then sends", func(t *testing.T) {
		m, s := newSession(t, false)
		if err := m.Confirm("a", ask(t, m), false); err != nil {
			t.Fatal(err)
		}
		enter(t, m, "")
		hook(t, m, "UserPromptSubmit", "Stop")
		byAgent(t, m, s, 1, false)
	})
	t.Run("the user answers a dialog", func(t *testing.T) {
		m, s := newSession(t, true)
		if _, err := m.Submit(t.Context(), "shop/a"); err != nil {
			t.Fatal(err)
		}
		hook(t, m, "UserPromptSubmit", "PermissionRequest")
		enter(t, m, "")
		hook(t, m, "PostToolUse", "UserPromptSubmit", "Stop")
		byAgent(t, m, s, 1, true)
	})
	t.Run("an agent on another computer", func(t *testing.T) {
		for name, send := range map[string]func(*testing.T, *Delegated){
			"asks": func(t *testing.T, d *Delegated) {
				if err := d.m.Answer("a", d.ask(t).ConfirmID, send); err != nil {
					t.Fatal(err)
				}
				d.settle(t)
			},
			"sends without asking": func(t *testing.T, d *Delegated) {
				if _, asked, err := d.Send(); err != nil || asked {
					t.Fatal(asked, err)
				}
			},
		} {
			m, d := newDelegated(t)
			d.write(t, "hello")
			send(t, d)
			hook(t, m, "UserPromptSubmit", "Stop")
			if turn := d.Info().Turn; turn == nil || !turn.ByAgent {
				t.Errorf("%s: %+v", name, turn)
			}
		}
	})
}
