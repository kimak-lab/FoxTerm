//go:build !windows

package mcpserver

import (
	"syscall"

	"foxterm/internal/infra/procenv"
)

// printAndExit makes the shell print an escape sequence that asks for replies, and exit.
const printAndExit = "printf '\\033[?2031h'; exit\r"

// shellInput writes the marker of a session to the file env, then runs a program that writes its
// process ID to the file pid and keeps running.
func shellInput(exe string) string {
	return "echo marker=[$" + procenv.ChildMarker + "] > env; '" + exe + "' linger pid\r"
}

func running(pid int) bool { return syscall.Kill(pid, 0) == nil }
