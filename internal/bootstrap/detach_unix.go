//go:build !windows

package bootstrap

import (
	"os"
	"os/exec"
	"syscall"
)

// startDetached runs a program that keeps running after this one and its terminal are gone.
func startDetached(exe string, output *os.File) (*exec.Cmd, error) {
	cmd := exec.Command(exe)
	cmd.Stdout, cmd.Stderr = output, output
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd, cmd.Start()
}
