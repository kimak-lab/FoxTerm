package session

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// The order of the hooks and titles is what Claude Code 2.1.358 sends.
func TestClaudeDialogs(t *testing.T) {
	const waiting, working, working2, wait = "✳ Fix the bug", "◐ Fix the bug", "◑ Fix the bug", 2 * answerDelay
	started := Event{Name: "SessionStart", Source: "startup"}
	prompt := Event{Name: "UserPromptSubmit"}
	stop := Event{Name: "Stop"}
	ask := func(key, agent string) Event {
		return Event{Name: "PermissionRequest", Tool: "Bash", Key: key, Agent: agent}
	}
	done := func(key, agent string) Event {
		return Event{Name: "PostToolUse", Tool: "Bash", Key: key, Agent: agent}
	}
	batch := func(agent string) Event { return Event{Name: "PostToolBatch", Agent: agent} }
	plan := Event{Name: "PermissionRequest", Tool: toolPlan, Key: "a"}
	question := Event{Name: "PermissionRequest", Tool: toolQuestion, Key: "a"}
	notice := Event{Name: "Notification", Notification: "permission_prompt", Message: "network"}
	read := Event{Name: "PostToolUse", Tool: "Read", Key: "r"}

	for name, c := range map[string]struct {
		steps []any // titles, events, and the time between them, after a prompt
		want  Status
	}{
		"open":                          {[]any{waiting, ask("a", ""), wait}, Permission},
		"approved":                      {[]any{waiting, ask("a", ""), wait, working, working2, wait}, Working},
		"approved, hook before title":   {[]any{ask("a", ""), waiting, wait, working, wait}, Working},
		"question answered":             {[]any{waiting, question, wait, working, wait}, Working},
		"notification answered":         {[]any{waiting, wait, notice, working, wait}, Working},
		"refused with a comment":        {[]any{waiting, ask("a", ""), wait, batch("")}, Working},
		"plan with a comment":           {[]any{waiting, plan, wait, batch(""), read}, Working},
		"subagent refused":              {[]any{waiting, ask("a", "x"), wait, batch("x")}, Working},
		"subagent, main turn is over":   {[]any{ask("a", "x"), waiting, stop, wait, working, wait}, Idle},
		"approved, then the turn ended": {[]any{waiting, ask("a", ""), working, wait, done("a", ""), batch(""), stop, waiting}, Idle},

		// The status must not say that no dialog is open while one is.
		"not yet sure":                    {[]any{waiting, ask("a", ""), wait, working}, Permission},
		"next dialog, title first":        {[]any{waiting, ask("a", ""), wait, working, waiting, wait}, Permission},
		"next dialog, hook first":         {[]any{waiting, ask("a", ""), wait, working, ask("b", "x"), wait}, Permission},
		"next dialog after a while":       {[]any{waiting, ask("a", ""), wait, working, wait, ask("b", "x")}, Permission},
		"dialog again, without a hook":    {[]any{waiting, ask("a", ""), wait, working, wait, waiting}, Permission},
		"notice again, without a hook":    {[]any{waiting, notice, working, wait, waiting}, Permission},
		"new notice":                      {[]any{waiting, ask("a", ""), wait, working, wait, notice}, Permission},
		"second of two together":          {[]any{waiting, ask("a", ""), wait, working, wait, done("a", ""), waiting, ask("b", ""), wait}, Permission},
		"one of two subagents answered":   {[]any{ask("a", "x"), waiting, ask("b", "y"), wait, done("a", "x"), batch("x")}, Permission},
		"both subagents answered":         {[]any{ask("a", "x"), waiting, ask("b", "y"), wait, working, wait}, Working},
		"one subagent done, turn is over": {[]any{ask("a", "x"), waiting, ask("b", "y"), stop, done("a", "x"), batch("x"), wait}, Permission},
		"same command, other agent done":  {[]any{waiting, ask("a", "y"), ask("a", "x"), wait, done("a", "x"), batch("x")}, Permission},
		"main batch, subagent asks":       {[]any{waiting, ask("a", "x"), batch(""), wait}, Permission},
		"subagent batch, main asks":       {[]any{waiting, ask("a", ""), batch("x"), wait}, Permission},
		"batch does not close a notice":   {[]any{waiting, notice, batch(""), wait}, Permission},
		"title was late":                  {[]any{ask("a", ""), working, wait}, Permission},
		"spinning goes on":                {[]any{working, ask("a", ""), working2, wait}, Permission},
		"approved before, not now":        {[]any{waiting, working, ask("a", ""), wait}, Permission},

		// Titles that say nothing leave the status to the hooks.
		"no title":             {[]any{ask("a", ""), wait}, Permission},
		"no title, done":       {[]any{ask("a", ""), wait, done("a", "")}, Working},
		"other marks":          {[]any{"* Fix", ask("a", ""), wait, "⠋ Fix", wait}, Permission},
		"other waiting mark":   {[]any{"* Fix", ask("a", ""), wait, working, wait}, Permission},
		"other working mark":   {[]any{waiting, ask("a", ""), wait, "⠋ Fix", wait}, Permission},
		"other mark between":   {[]any{waiting, ask("a", ""), wait, "Fix", working, wait}, Permission},
		"mark without a space": {[]any{waiting, ask("a", ""), wait, "◐Fix", wait}, Permission},
		"titles without hooks": {[]any{waiting, wait, working, wait, waiting, wait}, Working},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := &session{project: &project{}, spec: spec{Kind: Claude}, state: *play(started, prompt), changed: make(chan struct{})}
				m := &Manager{cfg: Config{OnChange: func() {}}, sessions: []*session{s}}
				for _, step := range c.steps {
					switch step := step.(type) {
					case Event:
						m.update(s, func() { s.state.apply(step) })
					case string:
						m.claudeTitle(s, step)
					case time.Duration:
						time.Sleep(step)
					}
				}
				synctest.Wait()
				i := m.info(s)
				if i.Status != c.want {
					t.Errorf("got %s, want %s", i.Status, c.want)
				}
				if open := i.Status == Permission || i.Status == Question; open != (len(i.Waiting) > 0) {
					t.Errorf("%s, but waiting for %q", i.Status, i.Waiting)
				}
			})
		})
	}
}

// Without this hook, a refusal with a comment goes unnoticed until the turn ends.
func TestClaudeBatchHook(t *testing.T) {
	if !slices.Contains(HookEvents, "PostToolBatch") {
		t.Error("PostToolBatch is not installed")
	}
}

// The titles have to arrive from a real terminal.
func TestClaudeApprovedInTerminal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell script")
	}
	dir := t.TempDir()
	cli := filepath.Join(dir, "claude")
	script := "#!/bin/sh\nprintf '\\033]0;✳ x\\007'; read a; printf '\\033]0;◐ x\\007'; sleep 20\n"
	if err := os.WriteFile(cli, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	m, err := NewManager(Config{Options: Options{Claude: cli}, Hook: []string{"true"}, Env: os.Environ()})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Shutdown()
	i, err := m.Start(StartOptions{Name: "a", Kind: Claude, Cwd: dir})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range []Event{{Name: "SessionStart"}, {Name: "UserPromptSubmit"}, {Name: "PermissionRequest", Tool: "Bash", Key: "a"}} {
		if err := m.Hook(i.ID, e); err != nil {
			t.Fatal(err)
		}
	}
	until := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%s: status is %s", what, m.List()[0].Status)
			}
		}
	}
	s, err := m.byID(i.ID)
	if err != nil {
		t.Fatal(err)
	}
	until("no title", func() bool { m.mu.Lock(); defer m.mu.Unlock(); return s.state.resting })
	if got := m.info(s).Status; got != Permission {
		t.Fatalf("while the dialog is open: %s", got)
	}
	if err := m.Input(i.ID, "\r", ""); err != nil {
		t.Fatal(err)
	}
	until("approved", func() bool { return m.info(s).Status == Working })
}

func TestClaudeBrowser(t *testing.T) {
	cfg := Config{Options: Options{Claude: "claude"}, Hook: []string{"/app", "hook"}, Socket: "/s"}
	browser := &MCPServer{Name: "foxterm-browser", Command: "/node", Args: []string{"/tools.js", "--config=/c.json"}, Env: map[string]string{"TMPDIR": "/t"}, Tools: []string{"click", "take_snapshot"}, Folder: t.TempDir()}
	command := func(s spec, b *MCPServer) []string {
		path, args, env, err := claudeCommand(cfg, "1", s, b)
		if err != nil || path != "claude" || env != nil {
			t.Fatal(path, env, err)
		}
		return args
	}
	settings := func(args []string) (out struct {
		Hooks       map[string]any
		Permissions *struct{ Allow, Deny, Ask []string }
	}) {
		if err := json.Unmarshal([]byte(args[slices.Index(args, "--settings")+1]), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	// Without permission, nothing says that there is a browser.
	for _, s := range []spec{{PermissionMode: "manual"}, {PermissionMode: DefaultMode, Conversation: "c"}} {
		args := command(s, nil)
		if got := settings(args); got.Permissions != nil || slices.Contains(args, "--mcp-config") || strings.Contains(strings.Join(args, " "), "foxterm-browser") {
			t.Errorf("%q", args)
		}
	}

	for _, s := range []spec{{PermissionMode: "manual", Model: "m"}, {PermissionMode: "plan", Conversation: "c"}, {PermissionMode: DefaultMode}} {
		plain, args := command(s, nil), command(s, browser)
		file := filepath.Join(browser.Folder, "claude-mcp.json")
		if len(args) < 3 || args[0] != "--mcp-config" || args[1] != file || args[2] != "--settings" {
			t.Fatalf("--mcp-config takes every word up to the next option: %q", args)
		}
		// Besides that and the rules, everything is as without a browser, and the servers of the user stay.
		if rest := args[4:]; !slices.Equal(rest, plain[2:]) || slices.Contains(args, "--strict-mcp-config") {
			t.Errorf("%q and %q", args, plain)
		}
		got := settings(args)
		if got.Permissions == nil || !slices.Equal(got.Permissions.Allow, []string{"mcp__foxterm-browser__click", "mcp__foxterm-browser__take_snapshot"}) || got.Permissions.Deny != nil || got.Permissions.Ask != nil {
			t.Errorf("%+v", got.Permissions)
		}
		if !reflect.DeepEqual(got.Hooks, settings(plain).Hooks) {
			t.Error("the hooks have changed")
		}
		body, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		const want = `{"mcpServers":{"foxterm-browser":{"args":["/tools.js","--config=/c.json"],"command":"/node","env":{"TMPDIR":"/t"}}}}`
		if string(body) != want {
			t.Errorf("%s", body)
		}
		if st, err := os.Stat(file); err != nil || runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
			t.Error(st.Mode(), err)
		}
	}
}
