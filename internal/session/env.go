package session

import (
	"bytes"
	"fmt"
	"os"
	"slices"
	"strings"
)

// ChildMarker marks processes that run inside a session.
const ChildMarker = "AI_CLI_INTERACTIVE_CHILD"

// These tell the Codex hook where to report. Its command must be the same for every session.
const (
	HookSocketEnv = "AI_CLI_INTERACTIVE_HOOK_SOCKET"
	HookIDEnv     = "AI_CLI_INTERACTIVE_HOOK_ID"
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

// InChild reports whether this process runs inside a session. Codex does not pass ChildMarker on
// to MCP servers, so the parent processes are checked too, up to the app itself.
func InChild() bool {
	if os.Getenv(ChildMarker) != "" {
		return true
	}
	self, _ := os.Readlink("/proc/self/exe")
	for pid := os.Getppid(); pid > 1; pid = parent(pid) {
		// In a shell opened by the app, the app is a parent but its own environment does not count.
		if exe, err := os.Readlink(fmt.Sprintf("/proc/%d/exe", pid)); err == nil && exe == self {
			return false
		}
		env, _ := os.ReadFile(fmt.Sprintf("/proc/%d/environ", pid))
		for kv := range bytes.SplitSeq(env, []byte{0}) {
			if v, ok := bytes.CutPrefix(kv, []byte(ChildMarker+"=")); ok && len(v) > 0 {
				return true
			}
		}
	}
	return false
}

// parent returns the parent process, or 0 if it is unknown.
func parent(pid int) (ppid int) {
	stat, _ := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	// The process name is in parentheses and may contain spaces.
	if i := bytes.LastIndexByte(stat, ')'); i >= 0 {
		var state string
		_, _ = fmt.Sscan(string(stat[i+1:]), &state, &ppid)
	}
	return ppid
}
