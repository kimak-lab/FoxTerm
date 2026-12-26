package bootstrap

import (
	"errors"
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// startDetached runs a program that keeps running after this one and its terminal are gone.
func startDetached(exe string, output *os.File) (*exec.Cmd, error) {
	start := func(flags uint32) (*exec.Cmd, error) {
		cmd := exec.Command(exe)
		cmd.Stdout, cmd.Stderr = output, output
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.DETACHED_PROCESS | flags}
		return cmd, cmd.Start()
	}
	// An agent can keep its MCP servers in a job that ends together with the agent.
	cmd, err := start(windows.CREATE_BREAKAWAY_FROM_JOB)
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return start(0) // the job does not let anything out
	}
	return cmd, err
}
