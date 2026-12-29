package agentcli

import (
	"encoding/json"
	"fmt"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"foxterm/internal/domain/session"
	"foxterm/internal/infra/procenv"
)

func TestCodexCommand(t *testing.T) {
	cfg := Config{Hook: []string{"/it's here/app", "hook"}, Socket: "/s"}
	args := func(id string, s session.Launch) []string {
		path, args, env, err := codexCommand(cfg, session.Options{Codex: "codex"}, launch(id, s, nil))
		if err != nil || path != "codex" || !reflect.DeepEqual(env, []string{procenv.HookSocketEnv + "=/s", procenv.HookIDEnv + "=" + id}) {
			t.Fatal(path, env, err)
		}
		return args
	}
	for mode, want := range map[string]string{
		"manual": "-a on-request -s read-only", "acceptEdits": "-a on-request -s workspace-write", session.AutoMode: "--approve-for-me",
	} {
		if got := strings.Join(args("1", session.Launch{PermissionMode: mode}), " "); !strings.HasSuffix(got, " "+want) {
			t.Errorf("%s: %s", mode, got)
		}
	}
	// The default mode leaves the permissions to Codex's config, also when resuming.
	for _, s := range []session.Launch{{PermissionMode: session.DefaultMode}, {PermissionMode: session.DefaultMode, Conversation: "c"}} {
		for _, flag := range []string{"-a", "-s", "--approve-for-me"} {
			if a := args("1", s); slices.Contains(a, flag) {
				t.Errorf("default mode passes %s: %q", flag, a)
			}
		}
	}
	// Otherwise Codex would ask the user to approve the hooks again for every session.
	a, b := args("1", session.Launch{Model: "m"}), args("2", session.Launch{Model: "m"})
	if !slices.Equal(a, b) {
		t.Errorf("arguments depend on the session: %q %q", a, b)
	}
	line, _ := json.Marshal(shellLine(runtime.GOOS, cfg.Hook))
	for event, timeout := range map[string]int{"Stop": 10, "PreModelRequest": 10, "Interrupt": 3, "SessionEnd": 3} {
		if !slices.Contains(a, fmt.Sprintf(`hooks.%s=[{hooks=[{type="command",command=%s,timeout=%d}]}]`, event, line, timeout)) {
			t.Errorf("hook %s: %q", event, a)
		}
	}
	if got := args("1", session.Launch{Conversation: "c", Model: "m", Cwd: "/d"}); !slices.Equal(got[:4], []string{"resume", "c", "-C", "/d"}) || slices.Contains(got, "-m") {
		t.Errorf("resume: %q", got)
	}
	if got := args("1", session.Launch{Cwd: "/d"}); slices.Contains(got, "-C") {
		t.Errorf("start: %q", got)
	}
}

func TestCodexBrowser(t *testing.T) {
	cfg := Config{Hook: []string{"/app", "hook"}, Socket: "/s"}
	browser := &session.MCPServer{
		Name: "foxterm-browser", Command: `C:\Program Files\node.exe`, Args: []string{"/it's \"here\"/tools.js", "--config=/c.json"},
		Env: map[string]string{"TMPDIR": "/t", "A": "1"},
	}
	command := func(s session.Launch, b *session.MCPServer) []string {
		_, args, _, err := codexCommand(cfg, session.Options{Codex: "codex"}, launch("1", s, b))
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
	for _, s := range []session.Launch{
		{PermissionMode: "manual", Cwd: "/d"}, {PermissionMode: session.AutoMode, Model: "m", Cwd: "/d"},
		{PermissionMode: session.DefaultMode, Conversation: "c", Cwd: "/d"}, {PermissionMode: "acceptEdits", Conversation: "c", Cwd: "/d"},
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
