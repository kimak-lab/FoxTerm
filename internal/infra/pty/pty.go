// Package pty runs programs inside a pseudo terminal, and stops them together with the programs
// they started. It uses a PTY on Linux and macOS, and ConPTY on Windows.
//
// A PTY has the same methods everywhere. Wait must be called exactly once. Reading must go on
// until it fails, because on Windows a program cannot finish while its output is not read.
package pty

import "io"

var _ interface {
	io.ReadWriteCloser
	// Pid is the process ID of the program.
	Pid() int
	// AtPrompt reports whether no other program of the terminal takes the input. If that is not known, it is false.
	AtPrompt() bool
	Resize(cols, rows int) error
	// Wait returns an error if the program failed. Afterwards, the output ends.
	Wait() error
	// Hangup tells the programs that the terminal is closed. They may take a while to exit.
	Hangup()
	// Kill stops the programs right away.
	Kill()
} = (*PTY)(nil)
