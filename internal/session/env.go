package session

import (
	"os"
	"slices"
	"strings"
)

// ChildMarker marks processes that run inside a session.
const ChildMarker = "FOXTERM_CHILD"

// These tell the Codex hook where to report. Its command must be the same for every session.
const (
	HookSocketEnv = "FOXTERM_HOOK_SOCKET"
	HookIDEnv     = "FOXTERM_HOOK_ID"
)

// dropEnv lists the identity of the parent AI session and the launching terminal. If it
// were inherited, a child session would think it is part of the parent or runs in another terminal.
var dropEnv = []string{
	"CLAUDECODE",
	"CLAUDE_CODE_CHILD_NOTES_DIR",
	"CLAUDE_CODE_CHILD_SESSION",
	"CLAUDE_CODE_ENTRYPOINT",
	"CLAUDE_CODE_EXECPATH",
	"CLAUDE_CODE_MESSAGING_SOCKET",
	"CLAUDE_CODE_MESSAGING_TOKEN",
	"CLAUDE_CODE_SESSION_ATTENDED",
	"CLAUDE_CODE_SESSION_ID",
	"CLAUDE_CODE_SSE_PORT",
	"CLAUDE_CODE_STARTER_READS_FOLDER_SETTINGS",
	"CLAUDE_EFFORT",
	"CLAUDE_PID",
	"CLAUDE_PROJECT_DIR",
	"CODEX_SANDBOX",
	"CODEX_SANDBOX_NETWORK_DISABLED",
	"CODEX_SESSION_ID",
	"CODEX_THREAD_ID",
	"CODEX_TOOL_CALL_ID",
	"TMUX", "TMUX_PANE",
	"TERM", "COLORTERM", "TERM_PROGRAM", "TERM_PROGRAM_VERSION", "VTE_VERSION",
	ChildMarker, HookSocketEnv, HookIDEnv,
}

// ChildEnv prepares the environment for the AI CLI inside the PTY.
func ChildEnv(env []string) []string { return append(ShellEnv(env), ChildMarker+"=1") }

// ShellEnv prepares the environment for the user's shell. It has no ChildMarker, because an AI CLI
// that the user runs there is not a child session.
func ShellEnv(env []string) []string {
	out := slices.DeleteFunc(slices.Clone(env), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return slices.Contains(dropEnv, name)
	})
	return append(out, "TERM=xterm-256color", "COLORTERM=truecolor")
}

// InChild reports whether this process runs inside a session, as far as the environment tells. Codex
// does not pass ChildMarker on to MCP servers, so the app must be asked about the Ancestors too.
func InChild() bool { return os.Getenv(ChildMarker) != "" || markedAncestor() }

// Ancestors returns the parent process, its parent, and so on, as far as they are known.
func Ancestors() []int {
	var pids []int
	// On Windows, the ID of a parent that has exited can be reused, even by one of its descendants.
	for pid := os.Getppid(); pid > 1 && !slices.Contains(pids, pid); pid = parent(pid) {
		pids = append(pids, pid)
	}
	return pids
}
