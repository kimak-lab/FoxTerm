package session

import (
	"slices"
	"strings"
)

// ChildMarker marks processes that run inside a session.
const ChildMarker = "AI_CLI_INTERACTIVE_CHILD"

// dropEnv lists the identity of the parent Claude session and the launching terminal. If it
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
	"TMUX", "TMUX_PANE",
	"TERM", "COLORTERM", "TERM_PROGRAM", "TERM_PROGRAM_VERSION", "VTE_VERSION",
	ChildMarker,
}

// ChildEnv prepares the environment for the Claude process inside the PTY.
func ChildEnv(env []string) []string { return append(ShellEnv(env), ChildMarker+"=1") }

// ShellEnv prepares the environment for the user's shell. It has no ChildMarker, because a claude
// that the user runs there is not a child session.
func ShellEnv(env []string) []string {
	out := slices.DeleteFunc(slices.Clone(env), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return slices.Contains(dropEnv, name)
	})
	return append(out, "TERM=xterm-256color", "COLORTERM=truecolor")
}
