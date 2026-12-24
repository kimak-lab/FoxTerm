package fakecli

import (
	"os/exec"
	"syscall"
)

// hookShell runs a command in the way that Codex runs its hooks.
func hookShell(command string) *exec.Cmd {
	cmd := exec.Command("cmd.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `cmd.exe /C "` + command + `"`}
	return cmd
}
