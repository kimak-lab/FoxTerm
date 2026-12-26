//go:build !windows

package browser

import (
	"os/exec"
	"syscall"
)

// start runs the browser in a session of its own, so that signals to FoxTerm or to its terminal, such
// as Ctrl+C, do not reach it.
func start(command func() *exec.Cmd) (*exec.Cmd, error) {
	cmd := command()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd, cmd.Start()
}

// hideWindow is for Windows, where a console program would open a window.
func hideWindow(*exec.Cmd) {}
