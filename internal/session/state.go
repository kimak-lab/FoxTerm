package session

import (
	"slices"
	"strings"
)

// Status sesi dihitung dari event hook Claude Code, bukan ditebak dari teks layar.
type Status string

const (
	Starting   Status = "starting"
	Idle       Status = "idle"
	Working    Status = "working"
	Question   Status = "question"
	Permission Status = "permission"
	Ended      Status = "ended"
	// Running adalah shell yang terbuka. Shell tidak punya hook, jadi kesibukannya tidak diketahui.
	Running Status = "running"
	// Saved adalah terminal dari pemakaian sebelumnya yang belum dibuka lagi.
	Saved Status = "saved"
)

// Event adalah ringkasan satu hook Claude Code.
type Event struct {
	Name      string `json:"name"`
	SessionID string `json:"sessionId,omitempty"`
	Source    string `json:"source,omitempty"`
	Tool      string `json:"tool,omitempty"`
	// Key adalah hash nama tool dan input, untuk mencocokkan PermissionRequest dengan PostToolUse.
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
	// notice adalah dialog yang hanya diketahui dari Notification, misalnya izin jaringan sandbox.
	notice      string
	sessionID   string
	lastMessage string
	err         string
	events      int
	// conversation adalah ID percakapan yang sudah berisi prompt. Tanpa prompt, Claude tidak
	// menyimpan apa pun dan --resume akan gagal.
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
	// Izin milik subagent latar tetap terbuka walau giliran utama selesai.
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
		// Compact bisa terjadi di tengah giliran, jadi tidak mengubah status.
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
			// Input kedua tool ini berubah setelah dijawab, jadi dicocokkan lewat nama saja.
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
	case s.notice != "" || slices.ContainsFunc(s.pending, func(p pending) bool { return p.tool != toolQuestion }):
		return Permission
	case len(s.pending) > 0:
		return Question
	}
	return s.phase
}

// waiting menjelaskan apa yang sedang menunggu jawaban pengguna.
func (s *state) waiting() []string {
	out := []string{}
	for _, p := range s.pending {
		out = append(out, strings.TrimSpace(p.tool+" "+p.detail))
	}
	if s.notice != "" {
		out = append(out, s.notice)
	}
	return out
}
