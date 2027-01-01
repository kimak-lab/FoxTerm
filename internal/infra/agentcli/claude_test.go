package agentcli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"foxterm/internal/domain/session"
)

// launch is what a terminal is started with.
func launch(id string, l session.Launch, browser *session.MCPServer) session.Launch {
	l.ID, l.Browser = id, browser
	return l
}

func TestClaudeHooks(t *testing.T) {
	text, err := claudeSettings(Config{Hook: []string{"/app", "hook"}, Socket: "/s"}, "1", nil)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Hooks map[string][]struct {
			Hooks []struct{ Async bool }
		}
	}
	if err := json.Unmarshal([]byte(text), &got); err != nil {
		t.Fatal(err)
	}
	if _, ok := got.Hooks["WorktreeCreate"]; ok {
		t.Error("WorktreeCreate would replace how Claude Code makes a worktree")
	}
	// Claude Code waits only for the hooks that the status comes from.
	for event, async := range map[string]bool{"Stop": false, "PermissionRequest": false, "Interrupt": false, "MessageDisplay": true, "PreToolUse": true, "WorktreeRemove": true} {
		if h := got.Hooks[event]; len(h) != 1 || h[0].Hooks[0].Async != async {
			t.Errorf("%s: %+v", event, h)
		}
	}
}

func TestClaudeName(t *testing.T) {
	for _, conversation := range []string{"", "c"} {
		for _, name := range []string{"", "reviewer"} {
			_, args, _, err := claudeCommand(Config{Hook: []string{"/app"}}, session.Options{}, session.Launch{Name: name, Conversation: conversation})
			if err != nil {
				t.Fatal(err)
			}
			i := slices.Index(args, "--name")
			if name == "" && i >= 0 || name != "" && (i < 0 || args[i+1] != name) {
				t.Errorf("name %q, conversation %q: %q", name, conversation, args)
			}
		}
	}
}

func TestClaudeBrowser(t *testing.T) {
	cfg := Config{Hook: []string{"/app", "hook"}, Socket: "/s"}
	browser := &session.MCPServer{Name: "foxterm-browser", Command: "/node", Args: []string{"/tools.js", "--config=/c.json"}, Env: map[string]string{"TMPDIR": "/t"}, Tools: []string{"click", "take_snapshot"}, Folder: t.TempDir()}
	command := func(s session.Launch, b *session.MCPServer) []string {
		path, args, env, err := claudeCommand(cfg, session.Options{Claude: "claude"}, launch("1", s, b))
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
	for _, s := range []session.Launch{{PermissionMode: "manual"}, {PermissionMode: session.DefaultMode, Conversation: "c"}} {
		args := command(s, nil)
		if got := settings(args); got.Permissions == nil || !slices.Equal(got.Permissions.Allow, []string{"mcp__foxterm__send_message"}) || slices.Contains(args, "--mcp-config") || strings.Contains(strings.Join(args, " "), "foxterm-browser") {
			t.Errorf("%q", args)
		}
	}

	for _, s := range []session.Launch{{PermissionMode: "manual", Model: "m"}, {PermissionMode: "plan", Conversation: "c"}, {PermissionMode: session.DefaultMode}} {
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
		if got.Permissions == nil || !slices.Equal(got.Permissions.Allow, []string{"mcp__foxterm__send_message", "mcp__foxterm-browser__click", "mcp__foxterm-browser__take_snapshot"}) || got.Permissions.Deny != nil || got.Permissions.Ask != nil {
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
