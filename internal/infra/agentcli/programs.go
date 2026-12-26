// Package agentcli starts the programs in the terminals: Claude Code, Codex, and shells.
package agentcli

import (
	"cmp"
	"context"
	"fmt"
	"os/exec"
	"runtime"

	"foxterm/internal/domain/session"
	"foxterm/internal/infra/procenv"
	"foxterm/internal/infra/pty"
)

// Config is what the programs are told about FoxTerm.
type Config struct {
	// Hook is the hook command. It is told the Socket and the session ID, as arguments or in
	// the environment.
	Hook   []string
	Socket string
	Env    []string
}

// Programs implements session.Programs.
type Programs struct{ cfg Config }

func New(cfg Config) *Programs { return &Programs{cfg} }

// cli is how an AI CLI is run.
type cli struct {
	// command returns the program, its arguments, and extra environment variables.
	command func(cfg Config, o session.Options, l session.Launch) (path string, args, env []string, err error)
	// program is the path or name of the CLI, and models asks it for its models.
	program func(o session.Options) string
	models  modelQuery
}

var clis = map[session.Kind]cli{
	session.Claude: {command: claudeCommand, program: func(o session.Options) string { return o.Claude }, models: claudeModels},
	session.Codex:  {command: codexCommand, program: func(o session.Options) string { return o.Codex }, models: codexModels},
}

func (p *Programs) Start(o session.Options, l session.Launch, cols, rows int) (session.Process, error) {
	var cmd *exec.Cmd
	if l.Kind == session.Shell {
		cmd = exec.Command(cmp.Or(o.Shell, DefaultShell(p.cfg.Env)), shellArgs...)
		cmd.Env = procenv.ShellEnv(p.cfg.Env)
	} else {
		path, args, env, err := clis[l.Kind].command(p.cfg, o, l)
		if err != nil {
			return nil, err
		}
		if path, args, err = unwrap(path, args); err != nil {
			return nil, err
		}
		cmd = exec.Command(path, args...)
		cmd.Env = append(procenv.ChildEnv(p.cfg.Env), env...)
	}
	cmd.Dir = l.Cwd
	if runtime.GOOS != "windows" {
		cmd.Env = append(cmd.Env, "PWD="+l.Cwd)
	}
	started, err := pty.Start(cmd, cols, rows)
	if err != nil {
		return nil, fmt.Errorf("Cannot run %s: %w", cmd.Path, err)
	}
	return started, nil
}

func (p *Programs) Models(ctx context.Context, o session.Options, kind session.Kind) ([]session.Model, error) {
	c := clis[kind]
	ctx, cancel := context.WithTimeout(ctx, modelsTimeout)
	defer cancel()
	return c.models.run(ctx, c.program(o), procenv.ChildEnv(p.cfg.Env))
}
