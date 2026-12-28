package editor

import "io"

// What an editor on another computer uses here. It is as much as a shell, so only an owner's device that is allowed
// to gets it.

// Terminal is the terminal that a program gets. Without a Name, it gets none.
type Terminal struct {
	Name string `json:"name,omitempty"` // such as xterm-256color
	Cols int    `json:"cols,omitempty"`
	Rows int    `json:"rows,omitempty"`
}

// Process is a program that an editor has started.
type Process interface {
	Stdin() io.WriteCloser
	// Stdout and Stderr must be read until they end. With a terminal, Stderr is nil.
	Stdout() io.Reader
	Stderr() io.Reader
	Resize(cols, rows int) error
	// Wait returns the exit code.
	Wait() int
	// Close takes the input, the output, and the terminal away. Programs that were left running go on.
	Close()
}

// Host is the computer that has the project.
type Host interface {
	// Run runs a command in the shell of the user, or the shell itself without a command.
	Run(command string, t Terminal) (Process, error)
	// Files serves the files of the user over SFTP until conn ends.
	Files(conn io.ReadWriteCloser) error
}
