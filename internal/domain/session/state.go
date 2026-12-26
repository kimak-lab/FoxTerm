package session

import (
	"slices"
	"strings"
	"time"
)

// Status of a session is derived from hook events and the terminal title. It is not guessed from
// the screen text.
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

// TurnEnd is how a turn ended. It is "" if the CLI does not tell, such as for a turn of Codex that the
// user interrupted.
type TurnEnd string

const (
	TurnFinished    TurnEnd = "finished"
	TurnFailed      TurnEnd = "failed"
	TurnInterrupted TurnEnd = "interrupted"
)

// Turn is what an AI CLI did from taking a prompt until it waited for the next one. A program that ends
// with an error counts as a failed turn too, also if there was no prompt.
type Turn struct {
	// Number counts the turns that have ended since the terminal was opened, from 1. A reader of the
	// Status alone can miss a short turn, but sees that this number has changed.
	Number int `json:"number"`
	// Started is when the CLI took the first prompt of the turn, and is zero if there was none.
	Started time.Time `json:"started"`
	Ended   time.Time `json:"ended"`
	End     TurnEnd   `json:"end"`
	// ByAgent means that an agent sent the last prompt, over MCP or from another computer, so it is the
	// agent that waits for the result.
	ByAgent bool `json:"byAgent"`
}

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
	// answered means that the dialog was closed. The tool can still be running.
	answered bool
}

// State is what an AI CLI has reported about itself, and what follows from it. A terminal of another program
// has one too, which does not change. Its owner guards it with a lock.
type State struct {
	phase   Status
	pending []pending
	// notice is a dialog known only from a Notification, such as sandbox network permission.
	notice         string
	noticeAnswered bool
	// resting and asked are only used for Claude Code: whether its title shows that it waits for the
	// user, and a number that changes whenever a dialog may have opened.
	resting bool
	asked   int
	// unanswered is how many dialogs of Claude Code opened since there was none, less the keys that answer
	// one. moved means that another answer than the first may be selected.
	unanswered int
	moved      bool
	// ready means that the CLI has waited for a prompt before.
	ready bool
	// turn is the last turn that has ended. running is the one that has not, and is zero between turns.
	turn, running Turn
	// sentByAgent means that the last prompt that was sent is from an agent, not from the user.
	sentByAgent bool
	// asking and requests are only used for Codex: whether a dialog is open, and the permissions
	// requested since the last one was closed. requested is when the last of them arrived.
	asking      bool
	requests    []string
	requested   time.Time
	sessionID   string
	lastMessage string
	err         string
	events      int
	// conversation is the ID of a conversation that already has a prompt. Without one, nothing
	// is saved and it cannot be continued.
	conversation string
}

// NewState is the state of a program that was just started. conversation is the ID of the one that it
// continues, or "".
func NewState(kind Kind, conversation string) State {
	s := State{phase: Starting, sessionID: conversation, conversation: conversation}
	if kind == Shell {
		s.phase = Running
	}
	return s
}

// SavedState is the state of a terminal from an earlier run.
func SavedState(kind Kind, conversation string) State {
	s := NewState(kind, conversation)
	s.phase = Saved
	return s
}

// Phase is the status without open dialogs.
func (s *State) Phase() Status { return s.phase }

// Ready reports whether the CLI has waited for a prompt before.
func (s *State) Ready() bool { return s.ready }

// WasReady records that the CLI has waited for a prompt, also if this only lasts for a moment.
func (s *State) WasReady() { s.ready = true }

// Events counts what was reported.
func (s *State) Events() int { return s.events }

// SessionID is what the CLI calls the session, or "".
func (s *State) SessionID() string { return s.sessionID }

// Conversation is the ID of the conversation that can be continued, or "".
func (s *State) Conversation() string { return s.conversation }

// ForgetConversation is for a conversation that does not exist anymore.
func (s *State) ForgetConversation() { s.conversation = "" }

func (s *State) LastMessage() string { return s.lastMessage }

// Err is what went wrong, in words for the user, or "".
func (s *State) Err() string { return s.err }

// Turn is the last turn that has ended. Its number is 0 before the first one.
func (s *State) Turn() Turn { return s.turn }

// SentByAgent reports whether the last prompt that was sent is from an agent.
func (s *State) SentByAgent() bool { return s.sentByAgent }

// Sent records who sends a prompt now.
func (s *State) Sent(byAgent bool) { s.sentByAgent = byAgent }

// Asked is a number that changes whenever a dialog of Claude Code may have opened.
func (s *State) Asked() int { return s.asked }

// Resting reports whether the title of Claude Code shows that it waits for the user.
func (s *State) Resting() bool { return s.resting }

// Unanswered is how many dialogs of Claude Code the keys so far have not answered.
func (s *State) Unanswered() int { return s.unanswered }

// InDialog reports whether a dialog of the CLI is open that takes the keys. While it starts for the first
// time, that can be the one that asks to trust the folder.
func (s *State) InDialog() bool {
	status := s.Status()
	return status == Question || status == Permission || status == Starting && !s.ready
}

// LeavesText is leavesText for keys that are pressed now, and follows which dialogs they answer. A dialog of
// Claude Code can count as open for a while after it was answered. The keys after the answer are then not
// for the dialog.
func (s *State) LeavesText(kind Kind, keys string) bool {
	// Between turns, a dialog of a background agent may be open or not, so keys can go to the input.
	if !s.InDialog() || s.phase == Idle {
		return leavesText(keys, false)
	}
	if kind != Claude || s.Status() != Permission || !dialogKeys.MatchString(keys) {
		return leavesText(keys, true)
	}
	for keys != "" && s.unanswered > 0 {
		key := dialogKey.FindString(keys)
		keys = keys[len(key):]
		switch {
		case !answerKey.MatchString(key):
			s.moved = true
		case s.moved || !strings.Contains("\r1yYnN", key):
			// Such as "Yes, and do not ask again", which can answer all of them.
			s.unanswered, s.moved = 0, false
		default:
			s.unanswered--
		}
	}
	return leavesText(keys, false)
}

// Apply records a hook event.
func (s *State) Apply(kind Kind, e Event) {
	if a, ok := agents[kind]; ok {
		a.apply(s, e)
	}
}

const (
	toolQuestion = "AskUserQuestion"
	toolPlan     = "ExitPlanMode"
)

func (s *State) endTurn(phase Status) {
	s.phase = phase
	s.ready = s.ready || phase == Idle
	s.notice = ""
	// Permissions of background subagents stay open even after the main turn ends.
	s.pending = slices.DeleteFunc(s.pending, func(p pending) bool { return p.agent == "" })
}

// beginTurn is called when the CLI takes a prompt, also one that joins the running turn.
func (s *State) beginTurn() {
	if s.running.Started.IsZero() {
		s.running.Started = time.Now()
	}
	s.running.End, s.running.ByAgent = "", s.sentByAgent
}

// endRunningTurn records how the running turn ended. Without one, there is nothing to record: another Stop
// hook can make the CLI continue after its turn has ended, which must not count twice.
func (s *State) endRunningTurn(end TurnEnd) {
	if !s.running.Started.IsZero() {
		s.recordTurn(end)
	}
}

// ProgramFailed records that the program ended with an error, during a turn or between turns.
func (s *State) ProgramFailed() {
	if s.running.Started.IsZero() {
		s.running.ByAgent = s.sentByAgent
	}
	s.recordTurn(TurnFailed)
}

func (s *State) recordTurn(end TurnEnd) {
	t := s.running
	t.Number, t.Ended, t.End = s.turn.Number+1, time.Now(), end
	s.turn, s.running = t, Turn{}
}

func (s *State) apply(e Event) {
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
			s.pending, s.running = nil, Turn{}
		}
	case "UserPromptSubmit":
		s.endTurn(Working)
		s.beginTurn()
		s.conversation = s.sessionID
		s.lastMessage, s.err = "", ""
	case "PermissionRequest":
		s.openedDialog()
		s.pending = append(s.pending, pending{tool: e.Tool, key: e.Key, detail: e.Detail, agent: e.Agent})
		s.asked++
	case "PostToolUse", "PostToolUseFailure":
		i := slices.IndexFunc(s.pending, func(p pending) bool {
			if p.agent != e.Agent {
				return false
			}
			// The input of these two tools changes once answered, so they are matched by name only.
			if p.tool == toolQuestion || p.tool == toolPlan {
				return p.tool == e.Tool
			}
			return p.key == e.Key
		})
		if i >= 0 {
			s.pending = slices.Delete(s.pending, i, i+1)
		}
	case "PostToolBatch":
		// All tools that this agent called together are done or refused. A refusal with a comment, which
		// lets the turn go on, has no other event.
		s.pending = slices.DeleteFunc(s.pending, func(p pending) bool { return p.agent == e.Agent })
	case "SubagentStop":
		s.pending = slices.DeleteFunc(s.pending, func(p pending) bool { return p.agent != "" && p.agent == e.Agent })
	case "Notification":
		switch e.Notification {
		case "permission_prompt", "elicitation_dialog", "elicitation_url_dialog":
			if len(s.open()) == 0 {
				s.openedDialog()
				s.noticeAnswered = false
				s.asked++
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
		s.endRunningTurn(TurnFinished)
		s.lastMessage = e.Message
	case "StopFailure":
		s.endTurn(Idle)
		s.endRunningTurn(TurnFailed)
		s.err = strings.Trim(e.Error+": "+e.Message, ": ")
	case "Interrupt":
		s.endTurn(Idle)
		s.endRunningTurn(TurnInterrupted)
	case "SessionEnd":
		s.endTurn(Ended)
		s.pending = nil
	}
}

// openedDialog is called just before a dialog is added.
func (s *State) openedDialog() {
	if status := s.Status(); status != Permission && status != Question {
		s.unanswered, s.moved = 0, false
	}
	s.unanswered++
}

// open lists the permissions and questions that are not answered yet.
func (s *State) open() []pending {
	return slices.DeleteFunc(slices.Clone(s.pending), func(p pending) bool { return p.answered })
}

// SetAnswered records whether all dialogs were closed.
func (s *State) SetAnswered(answered bool) {
	for i := range s.pending {
		s.pending[i].answered = answered
	}
	s.noticeAnswered = answered
}

func (s *State) Status() Status {
	open, notice := s.open(), s.notice != "" && !s.noticeAnswered
	switch {
	case s.phase == Ended:
		return Ended
	case s.asking || notice || slices.ContainsFunc(open, func(p pending) bool { return p.tool != toolQuestion }):
		return Permission
	case len(open) > 0:
		return Question
	}
	return s.phase
}

// Waiting describes what is waiting for the user's answer.
func (s *State) Waiting() []string {
	out := []string{}
	for _, p := range s.open() {
		out = append(out, strings.TrimSpace(p.tool+" "+p.detail))
	}
	if s.notice != "" && !s.noticeAnswered {
		out = append(out, s.notice)
	}
	if s.asking {
		out = append(out, s.requests...)
	}
	return out
}
