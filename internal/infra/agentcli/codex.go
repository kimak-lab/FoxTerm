package agentcli

import (
	"encoding/json"
	"fmt"
	"runtime"
	"strings"

	"foxterm/internal/domain/session"
	"foxterm/internal/infra/procenv"
)

// codexHookEvents are the Codex hooks installed in every session: all that it has. Most of them change nothing
// yet, see State.applyCodex. A new one has to be approved by the user before Codex runs it.
var codexHookEvents = []string{
	"SessionStart", "SessionEnd", "SubagentStart", "SubagentStop", "UserPromptSubmit", "PreToolUse",
	"PermissionRequest", "PostToolUse", "PreCompact", "PostCompact", "PreModelRequest", "PostModelRequest",
	"Stop", "Interrupt",
}

// codexHookTimeout is in seconds. Codex allows no more than 3 for the hooks of closing and interrupting, and
// warns about a longer one.
func codexHookTimeout(event string) int {
	if event == "SessionEnd" || event == "Interrupt" {
		return 3
	}
	return 10
}

func codexCommand(cfg Config, o session.Options, l session.Launch) (string, []string, []string, error) {
	var args []string
	if l.Conversation != "" {
		// Without the folder, Codex asks which one to use if the conversation started in another.
		args = append(args, "resume", l.Conversation, "-C", l.Cwd)
	}
	// In the shared background server, hooks would not get this session's environment.
	args = append(args, "--no-daemon", "-c", `tui.terminal_title=["activity","run-state"]`)

	// The user approves the hooks once, and Codex asks again if the command changes. It must
	// therefore be the same for every session: the socket and ID are passed in the environment.
	command, err := json.Marshal(shellLine(runtime.GOOS, cfg.Hook)) // also a valid TOML string
	if err != nil {
		return "", nil, nil, err
	}
	for _, e := range codexHookEvents {
		args = append(args, "-c", fmt.Sprintf(`hooks.%s=[{hooks=[{type="command",command=%s,timeout=%d}]}]`, e, command, codexHookTimeout(e)))
	}

	// Also when resuming: Codex does not keep it with the conversation.
	if l.Browser != nil {
		options, err := codexOptions(l.Browser)
		if err != nil {
			return "", nil, nil, err
		}
		args = append(args, options...)
	}

	if codexAllowsMessages(cfg.Env) {
		args = append(args, "-c", fmt.Sprintf(`mcp_servers.%s.tools.%s.approval_mode="approve"`, ownServer, sendMessage))
	}

	// The permissions are passed, so that the user's Codex defaults cannot widen them, unless the
	// user chose those defaults.
	switch l.PermissionMode {
	case session.DefaultMode:
	case session.AutoMode:
		args = append(args, "--approve-for-me")
	case "acceptEdits":
		args = append(args, "-a", "on-request", "-s", "workspace-write")
	default:
		args = append(args, "-a", "on-request", "-s", "read-only")
	}
	if l.Conversation == "" && l.Model != "" {
		args = append(args, "-m", l.Model)
	}
	return o.Codex, args, []string{procenv.HookSocketEnv + "=" + cfg.Socket, procenv.HookIDEnv + "=" + l.ID}, nil
}

// shellLine quotes words for the shell that Codex runs hooks with: cmd.exe on Windows, and the
// user's shell elsewhere.
func shellLine(goos string, words []string) string {
	quoted := make([]string, len(words))
	for i, w := range words {
		if goos == "windows" {
			quoted[i] = `"` + w + `"` // a path cannot contain quotes there
		} else {
			quoted[i] = "'" + strings.ReplaceAll(w, "'", `'\''`) + "'"
		}
	}
	return strings.Join(quoted, " ")
}
