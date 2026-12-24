package session

import (
	"slices"
	"strings"
)

// ChildMarker menandai proses yang berjalan di dalam sesi.
const ChildMarker = "AI_CLI_INTERACTIVE_CHILD"

// dropEnv berisi identitas sesi Claude induk dan terminal peluncur. Bila diwariskan, sesi
// anak mengira dirinya bagian dari induk atau berjalan di terminal lain.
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

// ChildEnv menyiapkan lingkungan untuk proses Claude di dalam PTY.
func ChildEnv(env []string) []string { return append(ShellEnv(env), ChildMarker+"=1") }

// ShellEnv menyiapkan lingkungan untuk shell pengguna. Tanpa ChildMarker, karena claude yang
// dijalankan pengguna di situ bukan sesi anak.
func ShellEnv(env []string) []string {
	out := slices.DeleteFunc(slices.Clone(env), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return slices.Contains(dropEnv, name)
	})
	return append(out, "TERM=xterm-256color", "COLORTERM=truecolor")
}
