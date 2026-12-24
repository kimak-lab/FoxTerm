//go:build !windows

package pty

import (
	"os"
	"os/exec"
	"syscall"

	"github.com/creack/pty"
)

// PTY is the app's side of a terminal, and the program in it.
type PTY struct {
	*os.File
	cmd *exec.Cmd
}

// Start runs cmd in a new terminal.
func Start(cmd *exec.Cmd, cols, rows int) (*PTY, error) {
	f, err := pty.StartWithSize(cmd, size(cols, rows))
	if err != nil {
		return nil, err
	}
	return &PTY{f, cmd}, nil
}

func size(cols, rows int) *pty.Winsize {
	return &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)}
}

func (p *PTY) Pid() int                    { return p.cmd.Process.Pid }
func (p *PTY) Resize(cols, rows int) error { return pty.Setsize(p.File, size(cols, rows)) }
func (p *PTY) Wait() error                 { return p.cmd.Wait() }

// The program leads its own process group, so its children get the signals too.
func (p *PTY) Hangup() { _ = syscall.Kill(-p.Pid(), syscall.SIGHUP) }
func (p *PTY) Kill()   { _ = syscall.Kill(-p.Pid(), syscall.SIGKILL) }

// StartTree starts cmd without a terminal. kill stops it and its children, and must be called
// before cmd.Wait. The same happens when the context of cmd is done.
func StartTree(cmd *exec.Cmd) (kill func(), err error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return func() { _ = cmd.Cancel() }, nil
}
