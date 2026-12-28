package editorhost

import (
	"cmp"
	"os"
	"os/exec"
	"syscall"
)

// shell runs a command in cmd.exe, which is what the OpenSSH of Windows does, so editors expect it. Without a command,
// it is the shell of the user.
func shell(program, command string) *exec.Cmd {
	if command == "" {
		return exec.Command(program)
	}
	cmd := exec.Command(cmp.Or(os.Getenv("ComSpec"), "cmd.exe"), "/d", "/s", "/c", command)
	// cmd.exe has its own rules for quotes, so the line is passed on as it is. A terminal does not support that.
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CmdLine: `cmd.exe /d /s /c "` + command + `"`}
	return cmd
}
