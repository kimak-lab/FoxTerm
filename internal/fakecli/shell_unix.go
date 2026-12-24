//go:build !windows

package fakecli

import "os/exec"

// hookShell runs a command in the way that Codex runs its hooks.
func hookShell(command string) *exec.Cmd { return exec.Command("sh", "-c", command) }
