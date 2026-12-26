package mcpserver

import (
	"golang.org/x/sys/windows"

	"foxterm/internal/infra/procenv"
)

// printAndExit makes the shell print an escape sequence that asks for replies, and exit.
const printAndExit = "[Console]::Write([char]27 + '[?2031h'); exit\r"

// shellInput writes the marker of a session to the file env, then runs a program that writes its
// process ID to the file pid and keeps running.
func shellInput(exe string) string {
	return "Set-Content env \"marker=[$env:" + procenv.ChildMarker + "]\"; & '" + exe + "' linger pid\r"
}

func running(pid int) bool {
	process, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(process)
	state, _ := windows.WaitForSingleObject(process, 0)
	return state == uint32(windows.WAIT_TIMEOUT)
}
