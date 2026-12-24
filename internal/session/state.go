package session

import (
	"slices"
	"strings"
)

// Status of a session is derived from hook events and, for Codex, from the terminal title. It is
// not guessed from the screen text.
type Status string

const (
	Starting   Status = "starting"
	Idle       Status = "idle"
	Working    Status = "working"
	Question   Status = "question"
	Permission Status = "permission"
	// Confirm means an agent asked to press Enter over MCP, and the user has not answered yet.
	Confirm Status = "confirm"
	Ended   Status = "ended"
	// Running is an open shell. Shells have no hooks, so whether one is busy is unknown.
	Running Status = "running"
	// Saved is a terminal from an earlier run that has not been reopened yet.
	Saved Status = "saved"
)

// Event is a summary of one hook call.
type Event struct {
	Name      string `json:"name"`
	SessionID string `json:"sessionId,omitempty"`
	Source    string `json:"source,omitempty"`
	Tool      string `json:"tool,omitempty"`
	// Key is a hash of the tool name and input, used to match PermissionRequest with PostToolUse.
	Key          string `json:"key,omitempty"`
	Detail       string `json:"detail,omitempty"`
	Agent        string `json:"agent,omitempty"`
	Notification string `json:"notification,omitempty"`
	Message      string `json:"message,omitempty"`
	Error        string `json:"error,omitempty"`
}

type pending struct {
	tool, key, detail, agent string
}

type state struct {
	phase   Status
	pending []pending
	// notice is a dialog known only from a Notification, such as sandbox network permission.
	notice string
	// asking and requests are only used for Codex: whether a dialog is open, and the permissions
	// requested since the last one was closed.
	asking      bool
	requests    []string
	sessionID   string
	lastMessage string
	err         string
	events      int
	// conversation is the ID of a conversation that already has a prompt. Without one, nothing
	// is saved and it cannot be continued.
	conversation string
}

func newState(t spec) state {
	s := state{phase: Starting, sessionID: t.Conversation, conversation: t.Conversation}
	if t.Kind == Shell {
		s.phase = Running
	}
	return s
}

const (
	toolQuestion = "AskUserQuestion"
	toolPlan     = "ExitPlanMode"
)

func (s *state) endTurn(phase Status) {
	s.phase = phase
	s.notice = ""
	// Permissions of background subagents stay open even after the main turn ends.
	s.pending = slices.DeleteFunc(s.pending, func(p pending) bool { return p.agent == "" })
}

func (s *state) apply(e Event) {
	s.events++
	if e.SessionID != "" {
		s.sessionID = e.SessionID
	}
	switch e.Name {
	case "SessionStart":
		switch e.Source {
		case "resume", "fork":
			s.conversation = s.sessionID
		case "compact":
			if s.conversation != "" {
				s.conversation = s.sessionID
			}
		default:
			s.conversation = ""
		}
		// Compaction can happen mid-turn, so it does not change the status.
		if e.Source != "compact" {
			s.endTurn(Idle)
			s.pending = nil
		}
	case "UserPromptSubmit":
		s.endTurn(Working)
		s.conversation = s.sessionID
		s.lastMessage, s.err = "", ""
	case "PermissionRequest":
		s.pending = append(s.pending, pending{e.Tool, e.Key, e.Detail, e.Agent})
	case "PostToolUse", "PostToolUseFailure":
		i := slices.IndexFunc(s.pending, func(p pending) bool {
			// The input of these two tools changes once answered, so they are matched by name only.
			if p.tool == toolQuestion || p.tool == toolPlan {
				return p.tool == e.Tool
			}
			return p.key == e.Key
		})
		if i >= 0 {
			s.pending = slices.Delete(s.pending, i, i+1)
		}
	case "SubagentStop":
		s.pending = slices.DeleteFunc(s.pending, func(p pending) bool { return p.agent != "" && p.agent == e.Agent })
	case "Notification":
		switch e.Notification {
		case "permission_prompt", "elicitation_dialog", "elicitation_url_dialog":
			if len(s.pending) == 0 {
				s.notice = e.Message
				if s.notice == "" {
					s.notice = e.Notification
				}
			}
		case "elicitation_complete", "elicitation_response":
			s.notice = ""
		}
	case "Stop":
		s.endTurn(Idle)
		s.lastMessage = e.Message
	case "StopFailure":
		s.endTurn(Idle)
		s.err = strings.Trim(e.Error+": "+e.Message, ": ")
	case "Interrupt":
		s.endTurn(Idle)
	case "SessionEnd":
		s.endTurn(Ended)
		s.pending = nil
	}
}

func (s *state) status() Status {
	switch {
	case s.phase == Ended:
		return Ended
	case s.asking || s.notice != "" || slices.ContainsFunc(s.pending, func(p pending) bool { return p.tool != toolQuestion }):
		return Permission
	case len(s.pending) > 0:
		return Question
	}
	return s.phase
}

// waiting describes what is waiting for the user's answer.
func (s *state) waiting() []string {
	out := []string{}
	for _, p := range s.pending {
		out = append(out, strings.TrimSpace(p.tool+" "+p.detail))
	}
	if s.notice != "" {
		out = append(out, s.notice)
	}
	if s.asking {
		out = append(out, s.requests...)
	}
	return out
}
