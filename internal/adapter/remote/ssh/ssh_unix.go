//go:build !windows

package ssh

import "os/exec"

func systemSSH() (string, error) { return exec.LookPath("ssh") }

func hideWindow(*exec.Cmd) {}
