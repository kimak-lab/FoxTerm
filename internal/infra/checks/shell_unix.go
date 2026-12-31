//go:build !windows

package checks

import (
	"context"
	"os/exec"

	"foxterm/internal/infra/agentcli"
)

// shell runs a command in the shell of the user, where it means the same as in a terminal.
func shell(ctx context.Context, env []string, command string) *exec.Cmd {
	return exec.CommandContext(ctx, agentcli.DefaultShell(env), "-c", command)
}

// afterwards does nothing: the process ID can be the one of another program by now.
func afterwards(func()) {}
