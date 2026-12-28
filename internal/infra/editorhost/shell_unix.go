//go:build !windows

package editorhost

import (
	"os/exec"
	"path/filepath"
	"syscall"
)

// shell runs a command in the shell of the user as sshd does, or the shell as for a login.
func shell(program, command string) *exec.Cmd {
	if command == "" {
		cmd := exec.Command(program)
		cmd.Args[0] = "-" + filepath.Base(program)
		return cmd
	}
	cmd := exec.Command(program, "-c", command)
	cmd.SysProcAttr = &syscall.SysProcAttr{} // the terminal, if there is one, sets it
	return cmd
}
