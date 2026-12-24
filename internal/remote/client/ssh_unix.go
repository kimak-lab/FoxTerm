//go:build !windows

package client

import "os/exec"

func systemSSH() (string, error) { return exec.LookPath("ssh") }

func hideWindow(*exec.Cmd) {}
