package session

import (
	"slices"
	"testing"
	"time"
)

func TestCodexStatus(t *testing.T) {
	submit := Event{Name: "UserPromptSubmit", SessionID: "a"}
	request := Event{Name: "PermissionRequest", SessionID: "a", Tool: "Bash", Detail: "rm x"}
	other := Event{Name: "PermissionRequest", SessionID: "a", Tool: "Bash", Detail: "rm y"}
	stop := Event{Name: "Stop", SessionID: "a", Message: "done"}
	const ready, working, asking = "Ready", "⠋ Working", "[ ! ] Action Required"
	const later = 2 * codexTogether

	for name, c := range map[string]struct {
		steps   []any // titles, events, and the time between them
		want    Status
		waiting []string
		message string
		err     string
	}{
		"initial":            {nil, Starting, nil, "", ""},
		"unknown title":      {[]any{"Reticulating"}, Starting, nil, "", ""},
		"ready":              {[]any{ready}, Idle, nil, "", ""},
		"servers starting":   {[]any{ready, "⠋ Starting"}, Starting, nil, "", ""},
		"prompt":             {[]any{ready, submit}, Working, nil, "", ""},
		"late server":        {[]any{ready, submit, working, "⠋ Starting"}, Working, nil, "", ""},
		"title ends turn":    {[]any{ready, submit, working, stop}, Working, nil, "done", ""},
		"finished":           {[]any{ready, submit, working, stop, ready}, Idle, nil, "done", ""},
		"approved by itself": {[]any{ready, submit, working, request}, Working, nil, "", ""},
		"permission":         {[]any{ready, submit, working, request, asking}, Permission, []string{"Bash rm x"}, "", ""},
		"answered":           {[]any{ready, submit, working, request, asking, working}, Working, nil, "", ""},
		"next question":      {[]any{ready, submit, working, request, asking, working, asking}, Permission, nil, "", ""},
		"interrupted":        {[]any{ready, submit, working, request, asking, ready}, Idle, nil, "", ""},
		"subagent":           {[]any{ready, submit, working, Event{Name: "Stop", Agent: "x", Message: "sub"}}, Working, nil, "", ""},
		"no hooks":           {[]any{ready, working, ready}, Idle, nil, "", errNoCodexHooks},
		"hooks approved":     {[]any{ready, working, ready, submit}, Working, nil, "", ""},
		"two at once":        {[]any{ready, submit, working, request, asking, other}, Permission, []string{"Bash rm x", "Bash rm y"}, "", ""},

		// The hooks and the title do not arrive the same way, so a hook can be first.
		"hook before title":               {[]any{ready, submit, request, working, asking}, Permission, []string{"Bash rm x"}, "", ""},
		"hook before title, answered":     {[]any{ready, submit, request, working, asking, working, asking}, Permission, nil, "", ""},
		"hook before title, not asked":    {[]any{ready, submit, request, working, later, other, asking}, Permission, []string{"Bash rm y"}, "", ""},
		"hook before title, turn is over": {[]any{ready, submit, request, working, stop, ready, working, asking}, Permission, nil, "done", ""},

		// The last dialog has no hook, so it would show what is left of an earlier request.
		"question after refusal":         {[]any{ready, submit, working, request, asking, ready, working, asking}, Permission, nil, "", ""},
		"question in the next turn":      {[]any{ready, submit, working, request, asking, ready, submit, working, asking}, Permission, nil, "", ""},
		"question after approved turn":   {[]any{ready, submit, working, request, stop, ready, working, asking}, Permission, nil, "done", ""},
		"question after queued prompt":   {[]any{ready, submit, working, request, stop, submit, asking}, Permission, nil, "", ""},
		"question after approved itself": {[]any{ready, submit, working, request, later, other, asking}, Permission, []string{"Bash rm y"}, "", ""},

		// Codex asks about tools that it called together one by one, starting with the first.
		"together":                     {[]any{ready, submit, working, request, other, asking}, Permission, []string{"Bash rm x", "Bash rm y"}, "", ""},
		"together, hooks before title": {[]any{ready, submit, request, other, working, asking}, Permission, []string{"Bash rm x", "Bash rm y"}, "", ""},
		"together, answered":           {[]any{ready, submit, working, request, other, asking, working}, Working, nil, "", ""},
	} {
		s := NewState(Codex, "")
		for _, step := range c.steps {
			switch step := step.(type) {
			case Event:
				s.applyCodex(step)
			case time.Duration:
				s.requested = s.requested.Add(-step)
			case string:
				if next := codexTitle(step); next != "" {
					s.Show(next)
				}
			}
		}
		if got := s.Waiting(); s.Status() != c.want || !slices.Equal(got, c.waiting) || s.lastMessage != c.message || s.err != c.err {
			t.Errorf("%s: status=%s waiting=%q message=%q err=%q", name, s.Status(), got, s.lastMessage, s.err)
		}
	}
}

// Codex has no hook for a turn that fails, and its Stop hook is the only sign that one was completed.
func TestCodexTurnEnd(t *testing.T) {
	submit := Event{Name: "UserPromptSubmit", SessionID: "a"}
	stop := Event{Name: "Stop", SessionID: "a"}
	sub := Event{Name: "Stop", SessionID: "a", Agent: "x"}
	interrupt := Event{Name: "Interrupt", SessionID: "a"}
	const ready, working, asking = "Ready", "⠋ Working", "[ ! ] Action Required"

	for name, c := range map[string]struct {
		steps  []any
		number int
		end    TurnEnd
	}{
		"hook of an interrupt":      {[]any{ready, submit, working, interrupt, ready}, 1, TurnInterrupted},
		"title before interrupt":    {[]any{ready, submit, working, ready, interrupt}, 1, TurnInterrupted},
		"interrupted after a stop":  {[]any{ready, submit, working, stop, interrupt, ready}, 1, TurnInterrupted},
		"after an interrupted one":  {[]any{ready, submit, working, interrupt, ready, submit, working, stop, ready}, 2, TurnFinished},
		"started":                   {[]any{ready, "⠋ Starting", ready}, 0, ""},
		"running":                   {[]any{ready, submit, working, stop}, 0, ""},
		"finished":                  {[]any{ready, submit, working, stop, ready}, 1, TurnFinished},
		"hook before title":         {[]any{ready, submit, stop, working, ready}, 1, TurnFinished},
		"title before hook":         {[]any{ready, working, submit, stop, ready}, 1, TurnFinished},
		"interrupted":               {[]any{ready, submit, working, ready}, 1, ""},
		"interrupted in a dialog":   {[]any{ready, submit, working, asking, ready}, 1, ""},
		"next one is interrupted":   {[]any{ready, submit, working, stop, ready, submit, working, ready}, 2, ""},
		"queued one is interrupted": {[]any{ready, submit, working, stop, submit, ready}, 1, ""},
		"subagent":                  {[]any{ready, submit, working, sub, ready}, 1, ""},
		"no hooks":                  {[]any{ready, working, ready}, 1, ""},
	} {
		s := NewState(Codex, "")
		for _, step := range c.steps {
			switch step := step.(type) {
			case Event:
				s.applyCodex(step)
			case string:
				s.Show(codexTitle(step))
			}
		}
		if got := s.turn; got.Number != c.number || got.End != c.end || c.number > 0 && got.Started.IsZero() {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestCodexGuard(t *testing.T) {
	for _, text := range []string{"hello", "/compact", "/review the diff", "/home/me is full"} {
		if err := CheckInput(Codex, Idle, text); err != nil {
			t.Errorf("%q was rejected: %v", text, err)
		}
	}
	for _, text := range []string{"!ls", "/permissions", "/approve", "/hooks", "/PRESETS", "/comp", "/something-new"} {
		if CheckInput(Codex, Idle, text) == nil {
			t.Errorf("%q should be rejected", text)
		}
	}
	if CheckKey(Codex, Idle, "Left") == nil || CheckKey(Codex, Idle, "Tab") == nil || CheckKey(Codex, Idle, "Down") != nil || CheckKey(Codex, Permission, "Enter") == nil {
		t.Error("wrong key rules")
	}
}
