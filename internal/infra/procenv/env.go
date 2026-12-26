// Package procenv is the environment of the programs in the terminals, and what it tells about this process.
package procenv

import (
	"cmp"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"foxterm/internal/domain/session"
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
	// "foxterm connect" takes these for a connection from another computer.
	"SSH_CLIENT", "SSH_CONNECTION", "SSH_TTY",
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
	return append(addLocalBin(out), "TERM=xterm-256color", "COLORTERM=truecolor")
}

// systemPath stands in for an empty PATH. With only ~/.local/bin in it, not even ls would be found.
func systemPath(env []string) string {
	if runtime.GOOS == "windows" {
		root := cmp.Or(Lookup(env, "SystemRoot"), `C:\Windows`)
		return filepath.Join(root, "System32") + string(filepath.ListSeparator) + root
	}
	return "/usr/local/bin:/usr/bin:/bin"
}

// homeEnv is the variable with the home folder, as in os.UserHomeDir.
func homeEnv() string {
	if runtime.GOOS == "windows" {
		return "USERPROFILE"
	}
	return "HOME"
}

// addLocalBin puts ~/.local/bin first in PATH if it is missing, because the PATH of a desktop app
// is often shorter than the PATH of a terminal. Hooks and tools in the session need it. It may
// modify env.
func addLocalBin(env []string) []string {
	home := Lookup(env, homeEnv())
	if !filepath.IsAbs(home) {
		return env
	}
	dir := filepath.Join(home, ".local", "bin")
	path := cmp.Or(Lookup(env, "PATH"), systemPath(env))
	if slices.ContainsFunc(filepath.SplitList(path), func(p string) bool { return session.SamePath(filepath.Clean(p), dir) }) {
		return env
	}
	env = slices.DeleteFunc(env, func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return sameEnv(name, "PATH")
	})
	return append(env, "PATH="+dir+string(filepath.ListSeparator)+path)
}

// Lookup returns the value of a variable, or "" if it is not set. The last one counts, as in os/exec.
func Lookup(env []string, name string) (value string) {
	for _, kv := range env {
		if n, v, ok := strings.Cut(kv, "="); ok && sameEnv(n, name) {
			value = v
		}
	}
	return value
}

// sameEnv compares names of variables. Windows ignores the case of letters, and calls PATH "Path".
func sameEnv(a, b string) bool {
	return a == b || runtime.GOOS == "windows" && strings.EqualFold(a, b)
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
