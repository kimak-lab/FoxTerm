// Package checks runs the checks of projects on this computer.
package checks

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"time"

	"foxterm/internal/domain/checks"
	"foxterm/internal/infra/procenv"
	"foxterm/internal/infra/pty"
)

// outputDelay is how long the output is still read after the command has exited. A program that it leaves in the background
// can keep the output open for as long as it runs.
const outputDelay = time.Second

// System is this computer. Env is the environment of the app.
type System struct{ Env []string }

type process struct {
	cmd    *exec.Cmd
	cancel context.CancelFunc
	// clean gives back what the system keeps for the processes.
	clean func()
}

func (s System) Start(folder, command string, out io.Writer) (checks.Process, error) {
	ctx, cancel := context.WithCancel(context.Background())
	cmd := shell(ctx, s.Env, command)
	cmd.Dir, cmd.Env, cmd.WaitDelay = folder, procenv.ShellEnv(s.Env), outputDelay
	cmd.Stdout, cmd.Stderr = out, out
	kill, err := pty.StartTree(cmd)
	if err != nil {
		cancel()
		return nil, err
	}
	return &process{cmd, cancel, func() { afterwards(kill) }}, nil
}

func (p *process) Wait() (int, error) {
	defer p.cancel()
	err := p.cmd.Wait()
	p.clean()
	var exit *exec.ExitError
	switch {
	case p.cmd.ProcessState != nil && p.cmd.ProcessState.Success():
		return 0, nil // also if the output was still open
	case errors.As(err, &exit):
		return exit.ExitCode(), nil
	case p.cmd.ProcessState != nil:
		return p.cmd.ProcessState.ExitCode(), nil
	}
	return -1, err
}

// Kill leaves it to os/exec, which knows whether the process ID is still the one of the command.
func (p *process) Kill() { p.cancel() }
