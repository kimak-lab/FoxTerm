package local

import (
	"bytes"
	"cmp"
	"context"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"foxterm/internal/infra/agentcli"
	"foxterm/internal/infra/pty"
)

// SetupEnv makes up for what macOS leaves out for an app that is opened from the Finder or the Dock:
// the PATH that the user's shell sets up, and the character encoding.
func SetupEnv() {
	if runtime.GOOS != "darwin" {
		return
	}
	if cmp.Or(os.Getenv("LC_ALL"), os.Getenv("LC_CTYPE"), os.Getenv("LANG")) == "" {
		os.Setenv("LC_CTYPE", "UTF-8")
	}
	const launchd = 1
	if os.Getppid() != launchd {
		return // opened from a terminal or by an agent, with their environment
	}
	if path := shellPath(agentcli.DefaultShell(os.Environ())); path != "" {
		os.Setenv("PATH", path)
	}
}

// shellPath asks a new login shell for its PATH. It returns "" if the shell does not answer in time.
func shellPath(shell string) string {
	// The marks tell the PATH from anything else that the user's setup prints. They start with a
	// character that cannot be part of the variable name.
	const mark = "<foxterm>"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, shell, "-ilc", `printf "%s" "`+mark+`$PATH`+mark+`"`)
	cmd.WaitDelay = time.Second
	var out bytes.Buffer
	cmd.Stdout = &out
	if _, err := pty.StartTree(cmd); err != nil {
		return ""
	}
	_ = cmd.Wait()
	parts := strings.Split(out.String(), mark)
	if len(parts) != 3 {
		return ""
	}
	return parts[1]
}
