package checks

import (
	"cmp"
	"context"
	"os/exec"
	"syscall"

	"foxterm/internal/infra/procenv"
)

// shell runs a command in cmd.exe: unlike the older PowerShell it has "&&", and it exits with what the command exits with.
func shell(ctx context.Context, env []string, command string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, cmp.Or(procenv.Lookup(env, "ComSpec"), "cmd.exe"))
	// cmd.exe has its own rules for quotes, so the line is passed on as it is.
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `cmd.exe /d /s /c "` + command + `"`}
	return cmd
}

// afterwards closes the job, which also ends what the command has left in the background.
func afterwards(kill func()) { kill() }
