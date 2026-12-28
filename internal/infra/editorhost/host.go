// Package editorhost is what an editor on another computer uses here, as sshd would give it: programs, terminals, and
// files, with the rights of the user. Package host decides who gets it.
package editorhost

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"sync"

	"github.com/pkg/sftp"

	"foxterm/internal/domain/editor"
	"foxterm/internal/infra/agentcli"
	"foxterm/internal/infra/procenv"
	"foxterm/internal/infra/pty"
)

// System is this computer. Env is the environment of the app.
type System struct{ Env []string }

// command prepares a program, which starts in the home folder of the user.
func (s System) command(command string) (*exec.Cmd, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	cmd := shell(agentcli.DefaultShell(s.Env), command)
	cmd.Dir, cmd.Env = home, procenv.ShellEnv(s.Env)
	return cmd, nil
}

func (s System) Run(command string, t editor.Terminal) (editor.Process, error) {
	cmd, err := s.command(command)
	if err != nil {
		return nil, err
	}
	if t.Name != "" {
		cmd.Env = append(cmd.Env, "TERM="+t.Name)
		term, err := pty.Start(cmd, clamp(t.Cols, 80), clamp(t.Rows, 24))
		if err != nil {
			return nil, err
		}
		return &inTerminal{PTY: term}, nil
	}
	return start(cmd)
}

// clamp keeps a size in what a terminal can have. 0 is not known.
func clamp(n, unknown int) int {
	if n <= 0 {
		return unknown
	}
	return min(n, 1000)
}

type inTerminal struct {
	*pty.PTY
	once sync.Once
}

func (p *inTerminal) Stdin() io.WriteCloser { return noEnd{p.PTY} }
func (p *inTerminal) Stdout() io.Reader     { return p.PTY }
func (p *inTerminal) Stderr() io.Reader     { return nil }
func (p *inTerminal) Resize(cols, rows int) error {
	return p.PTY.Resize(clamp(cols, 80), clamp(rows, 24))
}
func (p *inTerminal) Wait() int { return code(p.PTY.Wait()) }
func (p *inTerminal) Close() {
	p.once.Do(func() { p.Hangup(); _ = p.PTY.Close() })
}

// noEnd ignores the end of the input, because a terminal has none.
type noEnd struct{ io.Writer }

func (noEnd) Close() error { return nil }

func code(err error) int {
	var e *exec.ExitError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &e) && e.ExitCode() >= 0:
		return e.ExitCode()
	}
	return 255 // as ssh, for a program that a signal has ended
}

// process has its own pipes, and not those of os/exec, because Wait must not wait for programs in the background.
type process struct {
	cmd             *exec.Cmd
	in, out, errOut *os.File
	once            sync.Once
}

func start(cmd *exec.Cmd) (_ *process, err error) {
	p := &process{cmd: cmd}
	var theirs []*os.File
	defer func() {
		for _, f := range theirs {
			f.Close()
		}
		if err != nil {
			p.Close()
		}
	}()
	pipe := func() (r, w *os.File) {
		if err == nil {
			r, w, err = os.Pipe()
		}
		return r, w
	}
	inR, inW := pipe()
	outR, outW := pipe()
	errR, errW := pipe()
	p.in, p.out, p.errOut = inW, outR, errR
	theirs = []*os.File{inR, outW, errW} // closing nil does nothing
	if err != nil {
		return nil, err
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = inR, outW, errW
	return p, cmd.Start()
}

func (p *process) Stdin() io.WriteCloser { return p.in }
func (p *process) Stdout() io.Reader     { return p.out }
func (p *process) Stderr() io.Reader     { return p.errOut }
func (p *process) Resize(int, int) error { return nil }
func (p *process) Wait() int             { return code(p.cmd.Wait()) }
func (p *process) Close() {
	p.once.Do(func() {
		for _, f := range []*os.File{p.in, p.out, p.errOut} {
			f.Close()
		}
	})
}

// Files serves the files of the user. Relative paths start at the home folder.
func (System) Files(conn io.ReadWriteCloser) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	server, err := sftp.NewServer(conn, sftp.WithServerWorkingDirectory(home))
	if err != nil {
		return err
	}
	return server.Serve()
}
