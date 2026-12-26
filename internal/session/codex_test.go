package session

import (
	"encoding/json"
	"fmt"
	"reflect"
	"runtime"
	"slices"
	"strings"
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
		s := newState(spec{Kind: Codex})
		for _, step := range c.steps {
			switch step := step.(type) {
			case Event:
				s.applyCodex(step)
			case time.Duration:
				s.requested = s.requested.Add(-step)
			case string:
				if next := codexTitle(step); next != "" {
					s.show(next)
				}
			}
		}
		if got := s.waiting(); s.status() != c.want || !slices.Equal(got, c.waiting) || s.lastMessage != c.message || s.err != c.err {
			t.Errorf("%s: status=%s waiting=%q message=%q err=%q", name, s.status(), got, s.lastMessage, s.err)
		}
	}
}

// Codex has no hook for a turn that fails, and its Stop hook is the only sign that one was completed.
func TestCodexTurnEnd(t *testing.T) {
	submit := Event{Name: "UserPromptSubmit", SessionID: "a"}
	stop := Event{Name: "Stop", SessionID: "a"}
	sub := Event{Name: "Stop", SessionID: "a", Agent: "x"}
	const ready, working, asking = "Ready", "⠋ Working", "[ ! ] Action Required"

	for name, c := range map[string]struct {
		steps  []any
		number int
		end    TurnEnd
	}{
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
		s := newState(spec{Kind: Codex})
		for _, step := range c.steps {
			switch step := step.(type) {
			case Event:
				s.applyCodex(step)
			case string:
				s.show(codexTitle(step))
			}
		}
		if got := s.turn; got.Number != c.number || got.End != c.end || c.number > 0 && got.Started.IsZero() {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestCodexCommand(t *testing.T) {
	cfg := Config{Options: Options{Codex: "codex"}, Hook: []string{"/it's here/app", "hook"}, Socket: "/s"}
	args := func(id string, s spec) []string {
		path, args, env, err := codexCommand(cfg, id, s, nil)
		if err != nil || path != "codex" || !reflect.DeepEqual(env, []string{HookSocketEnv + "=/s", HookIDEnv + "=" + id}) {
			t.Fatal(path, env, err)
		}
		return args
	}
	for mode, want := range map[string]string{
		"manual": "-a on-request -s read-only", "acceptEdits": "-a on-request -s workspace-write", AutoMode: "--approve-for-me",
	} {
		if got := strings.Join(args("1", spec{PermissionMode: mode}), " "); !strings.HasSuffix(got, " "+want) {
			t.Errorf("%s: %s", mode, got)
		}
	}
	// The default mode leaves the permissions to Codex's config, also when resuming.
	for _, s := range []spec{{PermissionMode: DefaultMode}, {PermissionMode: DefaultMode, Conversation: "c"}} {
		for _, flag := range []string{"-a", "-s", "--approve-for-me"} {
			if a := args("1", s); slices.Contains(a, flag) {
				t.Errorf("default mode passes %s: %q", flag, a)
			}
		}
	}
	// Otherwise Codex would ask the user to approve the hooks again for every session.
	a, b := args("1", spec{Model: "m"}), args("2", spec{Model: "m"})
	if !slices.Equal(a, b) {
		t.Errorf("arguments depend on the session: %q %q", a, b)
	}
	line, _ := json.Marshal(shellLine(runtime.GOOS, cfg.Hook))
	if !slices.Contains(a, fmt.Sprintf(`hooks.Stop=[{hooks=[{type="command",command=%s,timeout=10}]}]`, line)) {
		t.Errorf("hook: %q", a)
	}
	if got := args("1", spec{Conversation: "c", Model: "m", Cwd: "/d"}); !slices.Equal(got[:4], []string{"resume", "c", "-C", "/d"}) || slices.Contains(got, "-m") {
		t.Errorf("resume: %q", got)
	}
	if got := args("1", spec{Cwd: "/d"}); slices.Contains(got, "-C") {
		t.Errorf("start: %q", got)
	}
}

func TestCodexBrowser(t *testing.T) {
	cfg := Config{Options: Options{Codex: "codex"}, Hook: []string{"/app", "hook"}, Socket: "/s"}
	browser := &MCPServer{
		Name: "foxterm-browser", Command: `C:\Program Files\node.exe`, Args: []string{"/it's \"here\"/tools.js", "--config=/c.json"},
		Env: map[string]string{"TMPDIR": "/t", "A": "1"},
	}
	command := func(s spec, b *MCPServer) []string {
		_, args, _, err := codexCommand(cfg, "1", s, b)
		if err != nil {
			t.Fatal(err)
		}
		return args
	}
	want := []string{
		"-c", `mcp_servers.foxterm-browser.command="C:\\Program Files\\node.exe"`,
		"-c", `mcp_servers.foxterm-browser.args=["/it's \"here\"/tools.js","--config=/c.json"]`,
		"-c", `mcp_servers.foxterm-browser.env={A="1",TMPDIR="/t"}`,
		"-c", `mcp_servers.foxterm-browser.default_tools_approval_mode="approve"`,
	}
	for _, s := range []spec{
		{PermissionMode: "manual", Cwd: "/d"}, {PermissionMode: AutoMode, Model: "m", Cwd: "/d"},
		{PermissionMode: DefaultMode, Conversation: "c", Cwd: "/d"}, {PermissionMode: "acceptEdits", Conversation: "c", Cwd: "/d"},
	} {
		plain, args := command(s, nil), command(s, browser)
		if strings.Contains(strings.Join(plain, " "), "mcp_servers") {
			t.Errorf("without permission: %q", plain)
		}
		// The server is all that is added, also when resuming: the hooks must not change.
		at := slices.Index(args, want[1]) - 1
		if at < 0 || !slices.Equal(args[at:at+len(want)], want) || !slices.Equal(slices.Delete(slices.Clone(args), at, at+len(want)), plain) {
			t.Errorf("%q\nwithout: %q", args, plain)
		}
	}
}

func TestShellLine(t *testing.T) {
	for goos, c := range map[string]struct {
		words []string
		want  string
	}{
		"linux":   {[]string{"/it's here/app", "hook"}, `'/it'\''s here/app' 'hook'`},
		"darwin":  {[]string{"/Applications/FoxTerm.app/Contents/MacOS/foxterm", "hook"}, `'/Applications/FoxTerm.app/Contents/MacOS/foxterm' 'hook'`},
		"windows": {[]string{`C:\Users\A B\foxterm.exe`, "hook"}, `"C:\Users\A B\foxterm.exe" "hook"`},
	} {
		if got := shellLine(goos, c.words); got != c.want {
			t.Errorf("%s: %s", goos, got)
		}
	}
}

func TestCodexGuard(t *testing.T) {
	for _, text := range []string{"hello", "/compact", "/review the diff", "/home/me is full"} {
		if err := checkInput(Codex, Idle, text); err != nil {
			t.Errorf("%q was rejected: %v", text, err)
		}
	}
	for _, text := range []string{"!ls", "/permissions", "/approve", "/hooks", "/PRESETS", "/comp", "/something-new"} {
		if checkInput(Codex, Idle, text) == nil {
			t.Errorf("%q should be rejected", text)
		}
	}
	if checkKey(Codex, Idle, "Left") == nil || checkKey(Codex, Idle, "Tab") == nil || checkKey(Codex, Idle, "Down") != nil || checkKey(Codex, Permission, "Enter") == nil {
		t.Error("wrong key rules")
	}
}
