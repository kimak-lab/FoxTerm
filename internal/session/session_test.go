package session

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func play(events ...Event) *state {
	s := newState(spec{Kind: Claude})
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
		if got := play(c.events...).status(); got != c.want {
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
	s.programFailed()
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
		if err := checkInput(Claude, Idle, text); err != nil {
			t.Errorf("%q was rejected: %v", text, err)
		}
	}
	for _, text := range []string{"", " ", "!ls", "  !ls", "/permissions", "/PERMIS", "/config x", "a\x1b[201~b", "a\u009bb"} {
		if checkInput(Claude, Idle, text) == nil {
			t.Errorf("%q should be rejected", text)
		}
	}
	for _, s := range []Status{Starting, Working, Question, Permission, Confirm, Ended, Saved} {
		if checkInput(Claude, s, "hello") == nil || checkSubmit(s) == nil {
			t.Errorf("send while %s should be rejected", s)
		}
	}
	for _, s := range []Status{Starting, Permission, Confirm, Ended, Saved} {
		if checkKey(Claude, s, "Enter") == nil || checkKey(Claude, s, "Escape") == nil {
			t.Errorf("key while %s should be rejected", s)
		}
	}
	if checkKey(Claude, Working, "Enter") == nil || checkKey(Claude, Working, "Escape") != nil || checkKey(Claude, Question, "Enter") != nil || checkKey(Claude, Idle, "Enter") == nil {
		t.Error("wrong key rules")
	}
	if k, ok := findKey("Shift+Tab"); !ok || k.normal != "\x1b[Z" {
		t.Errorf("wrong Shift+Tab: %+v", k)
	}
	if checkKey(Claude, Idle, "Shift+Tab") != nil || checkKey(Claude, Working, "Shift+Tab") == nil || checkKey(Claude, Permission, "Shift+Tab") == nil {
		t.Error("wrong Shift+Tab rules")
	}
}

func TestChildEnv(t *testing.T) {
	got := ChildEnv([]string{"CLAUDECODE=1", "CLAUDE_CODE_MESSAGING_TOKEN=x", "TMUX=y", "TERM=dumb", "CLAUDE_CONFIG_DIR=/c", "PATH=/bin"})
	want := []string{"CLAUDE_CONFIG_DIR=/c", "PATH=/bin", "TERM=xterm-256color", "COLORTERM=truecolor", ChildMarker + "=1"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
}

// A claude that the user runs in a shell is not a child session.
func TestShellEnvHasNoChildMarker(t *testing.T) {
	got := ShellEnv([]string{"CLAUDECODE=1", "SSH_CONNECTION=100.64.0.2 1 100.64.0.1 22", "SSH_CLIENT=x", "SSH_TTY=y", ChildMarker + "=1", "PATH=/bin"})
	if want := []string{"PATH=/bin", "TERM=xterm-256color", "COLORTERM=truecolor"}; !slices.Equal(got, want) {
		t.Errorf("got %q", got)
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

// look returns what a new viewer starts with.
func look(t *testing.T, term *terminal) Screen {
	t.Helper()
	v := term.watch(WatchOptions{History: AllHistory})
	defer v.Close()
	return *next(t, v).Screen
}

// The screen sent to the UI must look the same when written to an empty terminal.
func TestAttachRestoresScreen(t *testing.T) {
	for name, input := range map[string]string{
		"empty":           "",
		"color":           "\x1b[31mred\x1b[m plain\r\n\x1b[1mbold",
		"full line":       strings.Repeat("x", 45) + "\r\nend",
		"scrollback":      strings.Repeat("line\r\n", 30) + "end",
		"cursor":          "one\r\ntwo\x1b[1;2H",
		"full screen":     "main\r\n\x1b[?1049h\x1b[2J\x1b[3;4Hfull",
		"wide characters": "日本語 é 🎉\r\ndone",
	} {
		t.Run(name, func(t *testing.T) {
			src := newTerminal(20, 6)
			src.write([]byte(input + "\x1b[?2004h\x1b[?1h\x1b[?1l"))
			s := look(t, src)
			dst := newTerminal(s.Cols, s.Rows)
			dst.write([]byte(s.Data))

			if got, want := dst.emu.Render(), src.emu.Render(); got != want {
				t.Errorf("screen %q, want %q", got, want)
			}
			if got, want := dst.emu.CursorPosition(), src.emu.CursorPosition(); got != want {
				t.Errorf("cursor %v, want %v", got, want)
			}
			if got, want := dst.emu.Scrollback().Len(), src.emu.Scrollback().Len(); got != want {
				t.Errorf("scrollback %d, want %d", got, want)
			}
			if !dst.modes[2004] || dst.modes[1] || dst.emu.IsAltScreen() != src.emu.IsAltScreen() {
				t.Errorf("modes not restored: %v", dst.modes)
			}
		})
	}
}

// A program that sends queries must not make the emulator hang.
func TestQueriesAreAnsweredOnce(t *testing.T) {
	term := newTerminal(20, 5)
	replies := make(chan string, 8)
	go func() {
		buf := make([]byte, 256)
		for {
			n, err := term.emu.Read(buf)
			if err != nil {
				return
			}
			replies <- string(buf[:n])
		}
	}()
	term.write([]byte("\x1b[?u\x1b[6n"))
	select {
	case r := <-replies:
		if r != "\x1b[1;1R" {
			t.Errorf("reply %q", r)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no reply")
	}
}

// xterm.js wraps lines padded with spaces to the edge as soon as the UI narrows the terminal,
// so only colored spaces may be sent at the end of a line.
func TestAttachTrimsBlankCells(t *testing.T) {
	term := newTerminal(20, 3)
	term.write([]byte("one\r\n\x1b[44m  \x1b[m\r\n"))
	want := "one\x1b[m\r\n\x1b[44m  \x1b[m\x1b[m\r\n\x1b[m\x1b[3;1H"
	if got := look(t, term).Data; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// configure must reach a program that asks for the background color.
func TestConfigureTerminal(t *testing.T) {
	term := newTerminal(20, 5)
	replies := make(chan string, 8)
	go func() {
		buf := make([]byte, 256)
		for {
			n, err := term.emu.Read(buf)
			if err != nil {
				return
			}
			replies <- string(buf[:n])
		}
	}()
	defer term.emu.Close()
	want := func(part string) {
		t.Helper()
		select {
		case r := <-replies:
			if !strings.Contains(r, part) {
				t.Errorf("reply %q, want %q", r, part)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("no reply")
		}
	}
	term.write([]byte(strings.Repeat("line\r\n", 3000) + "\x1b]11;?\a"))
	want("rgb:0a0a/0a0a/0a0a")
	if n := term.emu.Scrollback().Len(); n < 2900 {
		t.Fatalf("scrollback %d", n)
	}

	// Mode 2031 asks to be told when the background turns light or dark.
	term.write([]byte("\x1b[?2031h"))
	term.configure(Options{Light: true, Scrollback: 1000})
	want("\x1b[?997;2n")
	term.write([]byte("\x1b]11;?\a"))
	want("rgb:ffff/ffff/ffff")
	if n := term.emu.Scrollback().Len(); n != 1000 {
		t.Errorf("scrollback %d", n)
	}
}
