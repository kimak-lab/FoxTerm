package session

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"io"
)

// HookEvents are the Claude Code hooks installed in every session.
var HookEvents = []string{
	"SessionStart", "UserPromptSubmit", "PermissionRequest", "PostToolUse", "PostToolUseFailure",
	"PostToolBatch", "SubagentStop", "Notification", "Stop", "StopFailure", "Interrupt", "SessionEnd",
}

// ParseHook summarizes the JSON sent to the hook's stdin. Codex uses the same format as Claude Code.
func ParseHook(r io.Reader) (Event, error) {
	var in struct {
		Name         string  `json:"hook_event_name"`
		SessionID    string  `json:"session_id"`
		Source       string  `json:"source"`
		Tool         string  `json:"tool_name"`
		Input        any     `json:"tool_input"`
		Agent        string  `json:"agent_id"`
		Notification string  `json:"notification_type"`
		LastMessage  *string `json:"last_assistant_message"`
		Message      string  `json:"message"`
		Error        string  `json:"error"`
	}
	if err := json.NewDecoder(r).Decode(&in); err != nil {
		return Event{}, err
	}
	e := Event{
		Name: in.Name, SessionID: in.SessionID, Source: in.Source, Tool: in.Tool,
		Agent: in.Agent, Notification: in.Notification, Message: in.Message, Error: in.Error,
	}
	if in.LastMessage != nil {
		e.Message = *in.LastMessage
	}
	if in.Tool != "" {
		// json.Marshal sorts map keys, so the hash is stable.
		canonical, err := json.Marshal(in.Input)
		if err != nil {
			return Event{}, err
		}
		sum := sha1.Sum([]byte(in.Tool + "\x00" + string(canonical)))
		e.Key = hex.EncodeToString(sum[:])
		if in.Name == "PermissionRequest" {
			e.Detail = describe(in.Input, canonical)
		}
	}
	return e, nil
}

func describe(input any, canonical []byte) string {
	text := string(canonical)
	if m, ok := input.(map[string]any); ok {
		for _, k := range []string{"command", "file_path", "url"} {
			if v, ok := m[k].(string); ok {
				text = v
				break
			}
		}
	}
	if r := []rune(text); len(r) > 300 {
		return string(r[:300])
	}
	return text
}
