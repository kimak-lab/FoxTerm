package sessions

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"testing/synctest"
	"time"

	"foxterm/internal/domain/session"
	"foxterm/internal/infra/agentcli"
	"foxterm/internal/infra/local"
)

// The order of the hooks and titles is what Claude Code 2.1.358 sends.
func TestClaudeDialogs(t *testing.T) {
	const waiting, working, working2, wait = "✳ Fix the bug", "◐ Fix the bug", "◑ Fix the bug", 2 * session.AnswerDelay
	started := session.Event{Name: "SessionStart", Source: "startup"}
	prompt := session.Event{Name: "UserPromptSubmit"}
	stop := session.Event{Name: "Stop"}
	ask := func(key, agent string) session.Event {
		return session.Event{Name: "PermissionRequest", Tool: "Bash", Key: key, Agent: agent}
	}
	done := func(key, agent string) session.Event {
		return session.Event{Name: "PostToolUse", Tool: "Bash", Key: key, Agent: agent}
	}
	batch := func(agent string) session.Event { return session.Event{Name: "PostToolBatch", Agent: agent} }
	plan := session.Event{Name: "PermissionRequest", Tool: "ExitPlanMode", Key: "a"}
	question := session.Event{Name: "PermissionRequest", Tool: "AskUserQuestion", Key: "a"}
	notice := session.Event{Name: "Notification", Notification: "permission_prompt", Message: "network"}
	read := session.Event{Name: "PostToolUse", Tool: "Read", Key: "r"}

	for name, c := range map[string]struct {
		steps []any // titles, events, and the time between them, after a prompt
		want  session.Status
	}{
		"open":                          {[]any{waiting, ask("a", ""), wait}, session.Permission},
		"approved":                      {[]any{waiting, ask("a", ""), wait, working, working2, wait}, session.Working},
		"approved, hook before title":   {[]any{ask("a", ""), waiting, wait, working, wait}, session.Working},
		"question answered":             {[]any{waiting, question, wait, working, wait}, session.Working},
		"notification answered":         {[]any{waiting, wait, notice, working, wait}, session.Working},
		"refused with a comment":        {[]any{waiting, ask("a", ""), wait, batch("")}, session.Working},
		"plan with a comment":           {[]any{waiting, plan, wait, batch(""), read}, session.Working},
		"subagent refused":              {[]any{waiting, ask("a", "x"), wait, batch("x")}, session.Working},
		"subagent, main turn is over":   {[]any{ask("a", "x"), waiting, stop, wait, working, wait}, session.Idle},
		"approved, then the turn ended": {[]any{waiting, ask("a", ""), working, wait, done("a", ""), batch(""), stop, waiting}, session.Idle},

		// The status must not say that no dialog is open while one is.
		"not yet sure":                    {[]any{waiting, ask("a", ""), wait, working}, session.Permission},
		"next dialog, title first":        {[]any{waiting, ask("a", ""), wait, working, waiting, wait}, session.Permission},
		"next dialog, hook first":         {[]any{waiting, ask("a", ""), wait, working, ask("b", "x"), wait}, session.Permission},
		"next dialog after a while":       {[]any{waiting, ask("a", ""), wait, working, wait, ask("b", "x")}, session.Permission},
		"dialog again, without a hook":    {[]any{waiting, ask("a", ""), wait, working, wait, waiting}, session.Permission},
		"notice again, without a hook":    {[]any{waiting, notice, working, wait, waiting}, session.Permission},
		"new notice":                      {[]any{waiting, ask("a", ""), wait, working, wait, notice}, session.Permission},
		"second of two together":          {[]any{waiting, ask("a", ""), wait, working, wait, done("a", ""), waiting, ask("b", ""), wait}, session.Permission},
		"one of two subagents answered":   {[]any{ask("a", "x"), waiting, ask("b", "y"), wait, done("a", "x"), batch("x")}, session.Permission},
		"both subagents answered":         {[]any{ask("a", "x"), waiting, ask("b", "y"), wait, working, wait}, session.Working},
		"one subagent done, turn is over": {[]any{ask("a", "x"), waiting, ask("b", "y"), stop, done("a", "x"), batch("x"), wait}, session.Permission},
		"same command, other agent done":  {[]any{waiting, ask("a", "y"), ask("a", "x"), wait, done("a", "x"), batch("x")}, session.Permission},
		"main batch, subagent asks":       {[]any{waiting, ask("a", "x"), batch(""), wait}, session.Permission},
		"subagent batch, main asks":       {[]any{waiting, ask("a", ""), batch("x"), wait}, session.Permission},
		"batch does not close a notice":   {[]any{waiting, notice, batch(""), wait}, session.Permission},
		"title was late":                  {[]any{ask("a", ""), working, wait}, session.Permission},
		"spinning goes on":                {[]any{working, ask("a", ""), working2, wait}, session.Permission},
		"approved before, not now":        {[]any{waiting, working, ask("a", ""), wait}, session.Permission},

		// Titles that say nothing leave the status to the hooks.
		"no title":             {[]any{ask("a", ""), wait}, session.Permission},
		"no title, done":       {[]any{ask("a", ""), wait, done("a", "")}, session.Working},
		"other marks":          {[]any{"* Fix", ask("a", ""), wait, "⠋ Fix", wait}, session.Permission},
		"other waiting mark":   {[]any{"* Fix", ask("a", ""), wait, working, wait}, session.Permission},
		"other working mark":   {[]any{waiting, ask("a", ""), wait, "⠋ Fix", wait}, session.Permission},
		"other mark between":   {[]any{waiting, ask("a", ""), wait, "Fix", working, wait}, session.Permission},
		"mark without a space": {[]any{waiting, ask("a", ""), wait, "◐Fix", wait}, session.Permission},
		"titles without hooks": {[]any{waiting, wait, working, wait, waiting, wait}, session.Working},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := &record{project: &project{}, spec: spec{Kind: session.Claude}, state: *play(started, prompt), changed: make(chan struct{})}
				m := &Manager{cfg: Config{Ports: ports, OnChange: func() {}}, sessions: []*record{s}}
				for _, step := range c.steps {
					switch step := step.(type) {
					case session.Event:
						m.update(s, func() { s.state.Apply(session.Claude, step) })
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
				if open := i.Status == session.Permission || i.Status == session.Question; open != (len(i.Waiting) > 0) {
					t.Errorf("%s, but waiting for %q", i.Status, i.Waiting)
				}
			})
		})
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
	m, err := NewManager(Config{Ports: local.Ports(agentcli.Config{Hook: []string{"true"}, Env: os.Environ()}), Options: session.Options{Claude: cli}})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Shutdown()
	i, err := m.Start(session.StartOptions{Name: "a", Kind: session.Claude, Cwd: dir})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range []session.Event{{Name: "SessionStart"}, {Name: "UserPromptSubmit"}, {Name: "PermissionRequest", Tool: "Bash", Key: "a"}} {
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
	until("no title", func() bool { m.mu.Lock(); defer m.mu.Unlock(); return s.state.Resting() })
	if got := m.info(s).Status; got != session.Permission {
		t.Fatalf("while the dialog is open: %s", got)
	}
	if err := m.Input(i.ID, "\r", ""); err != nil {
		t.Fatal(err)
	}
	until("approved", func() bool { return m.info(s).Status == session.Working })
}
