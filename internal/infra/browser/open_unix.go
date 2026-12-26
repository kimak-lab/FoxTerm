//go:build !windows

package browser

import "os/exec"

// hideWindow is for Windows, where a console program would open a window.
func hideWindow(*exec.Cmd) {}
