//go:build !windows

package pty

import (
	"os"
	"syscall"

	"github.com/creack/pty"
)

func terminalSize() (cols, rows int) {
	rows, cols, err := pty.Getsize(os.Stdin)
	if err != nil {
		panic(err)
	}
	return cols, rows
}

func running(pid int) bool { return syscall.Kill(pid, 0) == nil }
