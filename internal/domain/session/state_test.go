package session

import (
	"strings"
	"testing"
	"time"
)

func play(events ...Event) *State {
	s := NewState(Claude, "")
	for _, e := range events {
		s.apply(e)
	}
	return &s
}

func TestStatus(t *testing.T) {
	started := Event{Name: "SessionStart", Source: "startup"}
	prompt := Event{Name: "UserPromptSubmit"}
	stop := Event{Name: "Stop"}
	ask := func(key string) Event { return Event{Name: "PermissionRequest", Tool: "Bash", Key: key} }
	askAgent := Event{Name: "PermissionRequest", Tool: "Bash", Key: "a", Agent: "x"}
	done := func(key string) Event { return Event{Name: "PostToolUse", Tool: "Bash", Key: key} }
	notice := Event{Name: "Notification", Notification: "permission_prompt", Message: "network"}
	question := Event{Name: "PermissionRequest", Tool: toolQuestion, Key: "a"}

	for name, c := range map[string]struct {
		events []Event
		want   Status
	}{
		"initial":                      {nil, Starting},
		"ready":                        {[]Event{started}, Idle},
		"working":                      {[]Event{started, prompt}, Working},
		"finished":                     {[]Event{started, prompt, stop}, Idle},
		"one of two permissions":       {[]Event{started, prompt, ask("a"), ask("b"), done("a")}, Permission},
		"all permissions":              {[]Event{started, prompt, ask("a"), ask("b"), done("a"), done("b")}, Working},
		"another tool finished":        {[]Event{started, prompt, ask("a"), done("other")}, Permission},
		"subagent permission persists": {[]Event{started, prompt, askAgent, stop}, Permission},
		"subagent finished":            {[]Event{started, prompt, askAgent, stop, {Name: "SubagentStop", Agent: "x"}}, Idle},
		"permission notification":      {[]Event{started, prompt, notice, done("other")}, Permission},
		"notification cleared":         {[]Event{started, prompt, notice, stop}, Idle},
		"other notification":           {[]Event{started, prompt, {Name: "Notification", Notification: "idle_prompt"}}, Working},
		"question":                     {[]Event{started, prompt, question}, Question},
		"question answered":            {[]Event{started, prompt, question, {Name: "PostToolUse", Tool: toolQuestion, Key: "b"}}, Working},
		"question with permission":     {[]Event{started, prompt, question, ask("b")}, Permission},
		"plan":                         {[]Event{started, prompt, {Name: "PermissionRequest", Tool: toolPlan}}, Permission},
		"compact mid-turn":             {[]Event{started, prompt, {Name: "SessionStart", Source: "compact"}}, Working},
		"ended":                        {[]Event{started, {Name: "SessionEnd"}}, Ended},
		"clear opens a new session":    {[]Event{started, {Name: "SessionEnd"}, {Name: "SessionStart", Source: "clear"}}, Idle},
		"interrupt cancels the dialog": {[]Event{started, prompt, ask("a"), {Name: "Interrupt"}}, Idle},
	} {
		if got := play(c.events...).Status(); got != c.want {
			t.Errorf("%s: got %s, want %s", name, got, c.want)
		}
	}
	if got := play(started, prompt, Event{Name: "StopFailure", Error: "rate_limit"}).err; got != "rate_limit" {
		t.Errorf("error = %q", got)
	}
}

// A turn records how it ended, which the status does not show.
func TestTurnEnd(t *testing.T) {
	started := Event{Name: "SessionStart", Source: "startup"}
	prompt := Event{Name: "UserPromptSubmit"}
	stop := Event{Name: "Stop"}
	failure := Event{Name: "StopFailure", Error: "rate_limit"}
	interrupt := Event{Name: "Interrupt"}
	start := func(source string) Event { return Event{Name: "SessionStart", Source: source} }

	for name, c := range map[string]struct {
		events []Event
		number int
		end    TurnEnd
	}{
		"no turn yet":                 {[]Event{started}, 0, ""},
		"running":                     {[]Event{started, prompt}, 0, ""},
		"finished":                    {[]Event{started, prompt, stop}, 1, TurnFinished},
		"failed":                      {[]Event{started, prompt, failure}, 1, TurnFailed},
		"interrupted":                 {[]Event{started, prompt, interrupt}, 1, TurnInterrupted},
		"two turns":                   {[]Event{started, prompt, stop, prompt, interrupt}, 2, TurnInterrupted},
		"the next one is running":     {[]Event{started, prompt, failure, prompt}, 1, TurnFailed},
		"prompt during the turn":      {[]Event{started, prompt, prompt, stop}, 1, TurnFinished},
		"a Stop hook continued":       {[]Event{started, prompt, stop, stop}, 1, TurnFinished},
		"compact mid-turn":            {[]Event{started, prompt, start("compact"), stop}, 1, TurnFinished},
		"cleared mid-turn":            {[]Event{started, prompt, {Name: "SessionEnd"}, start("clear"), stop}, 0, ""},
		"subagent permission is open": {[]Event{started, prompt, {Name: "PermissionRequest", Tool: "Bash", Agent: "x"}, stop}, 1, TurnFinished},
	} {
		if got := play(c.events...).turn; got.Number != c.number || got.End != c.end {
			t.Errorf("%s: %+v", name, got)
		}
	}

	s := play(started, prompt)
	s.running.Started = s.running.Started.Add(-time.Minute)
	first := s.running.Started
	s.apply(prompt)
	s.apply(stop)
	if !s.turn.Started.Equal(first) || s.turn.Ended.Sub(first) < time.Minute {
		t.Errorf("a prompt during the turn does not start another: %+v", s.turn)
	}

	s = play(started, prompt, stop)
	s.ProgramFailed()
	if s.turn.Number != 2 || s.turn.End != TurnFailed || !s.turn.Started.IsZero() {
		t.Errorf("the program failed between turns: %+v", s.turn)
	}
}

// Only conversations that already have a prompt can be continued.
func TestResumableConversation(t *testing.T) {
	start := func(source, id string) Event { return Event{Name: "SessionStart", Source: source, SessionID: id} }
	prompt := func(id string) Event { return Event{Name: "UserPromptSubmit", SessionID: id} }
	for name, c := range map[string]struct {
		events []Event
		want   string
	}{
		"no prompt":              {[]Event{start("startup", "a")}, ""},
		"after a prompt":         {[]Event{start("startup", "a"), prompt("a")}, "a"},
		"clear":                  {[]Event{start("startup", "a"), prompt("a"), start("clear", "b")}, ""},
		"clear then prompt":      {[]Event{start("startup", "a"), prompt("a"), start("clear", "b"), prompt("b")}, "b"},
		"resume without prompt":  {[]Event{start("resume", "c")}, "c"},
		"compact":                {[]Event{start("startup", "a"), prompt("a"), start("compact", "d")}, "d"},
		"compact without prompt": {[]Event{start("startup", "a"), start("compact", "a")}, ""},
		"ended is still saved":   {[]Event{start("startup", "a"), prompt("a"), {Name: "SessionEnd"}}, "a"},
	} {
		if got := play(c.events...).conversation; got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
}

func TestGuard(t *testing.T) {
	for _, text := range []string{"hello\nworld;", "/compact", "/", "a ! b"} {
		if err := CheckInput(Claude, Idle, text); err != nil {
			t.Errorf("%q was rejected: %v", text, err)
		}
	}
	for _, text := range []string{"", " ", "!ls", "  !ls", "/permissions", "/PERMIS", "/config x", "a\x1b[201~b", "a\u009bb"} {
		if CheckInput(Claude, Idle, text) == nil {
			t.Errorf("%q should be rejected", text)
		}
	}
	for _, s := range []Status{Starting, Working, Question, Permission, Confirm, Ended, Saved} {
		if CheckInput(Claude, s, "hello") == nil || CheckSubmit(s) == nil {
			t.Errorf("send while %s should be rejected", s)
		}
	}
	for _, s := range []Status{Starting, Permission, Confirm, Ended, Saved} {
		if CheckKey(Claude, s, "Enter") == nil || CheckKey(Claude, s, "Escape") == nil {
			t.Errorf("key while %s should be rejected", s)
		}
	}
	if CheckKey(Claude, Working, "Enter") == nil || CheckKey(Claude, Working, "Escape") != nil || CheckKey(Claude, Question, "Enter") != nil || CheckKey(Claude, Idle, "Enter") == nil {
		t.Error("wrong key rules")
	}
	if k, ok := FindKey("Shift+Tab"); !ok || k.normal != "\x1b[Z" {
		t.Errorf("wrong Shift+Tab: %+v", k)
	}
	if CheckKey(Claude, Idle, "Shift+Tab") != nil || CheckKey(Claude, Working, "Shift+Tab") == nil || CheckKey(Claude, Permission, "Shift+Tab") == nil {
		t.Error("wrong Shift+Tab rules")
	}
}

func TestParseHook(t *testing.T) {
	parse := func(s string) Event {
		e, err := ParseHook(strings.NewReader(s))
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	a := parse(`{"hook_event_name":"PermissionRequest","tool_name":"Bash","tool_input":{"command":"rm x","z":1}}`)
	b := parse(`{"hook_event_name":"PostToolUse","tool_name":"Bash","tool_input":{"z":1,"command":"rm x"}}`)
	if a.Key == "" || a.Key != b.Key || a.Detail != "rm x" || b.Detail != "" {
		t.Errorf("a=%+v b=%+v", a, b)
	}
}
