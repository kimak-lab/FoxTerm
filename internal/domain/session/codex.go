package session

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// Codex runs its SessionStart hook only when the first turn starts, and has no hook for every
// kind of dialog. So the status comes from the terminal title, which is set to show only the run
// state and never contains text from the model. The hooks supply what the title cannot: the
// conversation ID, the last answer, and what a permission is for.

// codexTogether is the most time between the requests of tools that Codex called together. Between those
// of two steps, the model has to answer.
const codexTogether = 500 * time.Millisecond

// codexTitle reads titles such as "Ready", "⠋ Working", and "[ ! ] Action Required".
func codexTitle(title string) Status {
	if strings.Contains(title, "Action Required") {
		return Permission
	}
	words := strings.Fields(title)
	if len(words) == 0 {
		return ""
	}
	switch words[len(words)-1] {
	case "Starting":
		return Starting
	case "Ready":
		return Idle
	case "Working", "Thinking", "Waiting":
		return Working
	}
	return ""
}

const errNoCodexHooks = "Codex did not run this app's hooks, so the last answer is not available and the conversation cannot be continued later. Approve them with /hooks in this terminal."

// Show applies a status read from the title. Only changes are passed in.
func (s *State) Show(next Status) {
	s.events++
	switch next {
	case Permission:
		s.asking = true
		return
	case Starting:
		// MCP servers can start late, even during a turn.
		if s.phase == Idle {
			s.phase = Starting
		}
		return
	case Working:
		// The hook of the prompt can be first, and is missing until the user approves the hooks.
		if s.running.Started.IsZero() {
			s.beginTurn()
		}
	case Idle:
		if s.phase == Working && s.conversation == "" {
			s.err = errNoCodexHooks
		}
		// Codex runs its Stop hook only for a turn that it completes. Without it, the turn may have failed or
		// been interrupted.
		s.endRunningTurn(s.running.End)
	}
	// A dialog was closed, or the turn is over. Otherwise this is the start of a turn, and the hook of its
	// first request can arrive before the title does.
	if s.asking || next == Idle {
		s.requests = nil
	}
	s.phase, s.asking = next, false
}

func (s *State) applyCodex(e Event) {
	s.events++
	if e.Name == "PermissionRequest" {
		// Codex may still approve it by itself. Only the title tells whether it asks the user. If it did
		// not ask about the earlier ones, it has approved them, except those of tools that it called
		// together with this one: it asks about them one by one, and the title comes after all of them.
		if !s.asking && time.Since(s.requested) > codexTogether {
			s.requests = nil
		}
		s.requested = time.Now()
		s.requests = append(s.requests, strings.TrimSpace(e.Tool+" "+e.Detail))
		return
	}
	if e.Agent != "" {
		return
	}
	switch e.Name {
	case "UserPromptSubmit":
		s.beginTurn()
		s.phase, s.requests = Working, nil
		s.sessionID, s.conversation = e.SessionID, e.SessionID
		s.lastMessage, s.err = "", ""
	case "Stop":
		// The title ends the turn, because another Stop hook can make Codex continue.
		s.running.End = TurnFinished
		s.lastMessage = e.Message
	case "Interrupt":
		// The title ends the turn too, and can be there first.
		if s.running.Started.IsZero() {
			s.turn.End = TurnInterrupted
		} else {
			s.running.End = TurnInterrupted
		}
	}
}

// codexCommands are the slash commands allowed over MCP. Codex has many that change permissions,
// run saved commands, or open other sessions, so new ones must not be allowed by default.
var codexCommands = []string{
	"/clear", "/compact", "/diff", "/init", "/new", "/recap", "/review", "/status", "/usage",
}

func checkCodexCommand(word string) error {
	// A path such as /home/me is not a command.
	if slices.Contains(codexCommands, word) || strings.Contains(word[1:], "/") {
		return nil
	}
	return fmt.Errorf("Only the user may run %s. Allowed here: %s.", word, strings.Join(codexCommands, ", "))
}
