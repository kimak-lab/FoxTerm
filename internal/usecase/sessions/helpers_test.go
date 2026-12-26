package sessions

import (
	"testing"

	"foxterm/internal/domain/session"
	"foxterm/internal/infra/agentcli"
	"foxterm/internal/infra/local"
)

// ports are the real ones of this computer, for terminals that report to nobody.
var ports = local.Ports(agentcli.Config{})

func testTerminal(cols, rows int) *terminal { return newTerminal(ports.NewEmulator, cols, rows) }

// play is the state of Claude Code after some events.
func play(events ...session.Event) *session.State {
	s := session.NewState(session.Claude, "")
	for _, e := range events {
		s.Apply(session.Claude, e)
	}
	return &s
}

func pasted(text string) string { return session.PasteStart + text + session.PasteEnd + "\r" }

// sendNow is what the window sends for Ctrl+Enter in Claude Code.
const sendNow = "\x18\x13"

// contents describes what a terminal shows.
func contents(t *terminal) string {
	// Ends synchronized output, which holds back what follows.
	t.write([]byte("\x1b[?2026l"))
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.emu.Screen(0).Data
}

// look returns what a new viewer starts with.
func look(t *testing.T, term *terminal) session.Screen {
	t.Helper()
	v := term.watch(WatchOptions{History: session.AllHistory})
	defer v.Close()
	return *next(t, v).Screen
}
