package session

import (
	"context"
	"io"
)

// Ports are what sessions need from the system.
type Ports struct {
	Programs    Programs
	NewEmulator func(cols, rows int) Emulator
	Folders     Folders
}

// Launch says which program to start in a terminal.
type Launch struct {
	// ID is the one of the terminal, which the hooks of the program report with.
	ID string
	// Name is the one that was chosen for the terminal, or "" if it only has a default one.
	Name                  string
	Kind                  Kind
	Cwd                   string
	Model, PermissionMode string
	// Conversation is the ID of the one to continue, or "".
	Conversation string
	// Browser is nil for a session that gets no browser.
	Browser *MCPServer
}

// Programs starts the shells and AI CLIs.
type Programs interface {
	Start(o Options, l Launch, cols, rows int) (Process, error)
	// Models asks an AI CLI for the models of the user's account.
	Models(ctx context.Context, o Options, kind Kind) ([]Model, error)
}

// Process is a program with a terminal of its own. Reading returns what it shows, and writing types into it.
type Process interface {
	io.ReadWriteCloser
	Resize(cols, rows int) error
	Pid() int
	// AtPrompt reports whether a shell takes the input itself, and not a program that runs in it. If that is not known, it is
	// false.
	AtPrompt() bool
	// Wait returns an error if the program failed.
	Wait() error
	// Hangup tells the program to stop, and Kill ends it with everything that it has started.
	Hangup()
	Kill()
}

// Emulator is the screen of a terminal. Reading returns its answers to the program, and may happen at any
// time. Everything else needs a lock.
type Emulator interface {
	io.ReadWriteCloser
	// Configure applies the options for how the terminal looks.
	Configure(o Options)
	Resize(cols, rows int)
	// Mode reports whether the program has turned on a DEC mode.
	Mode(mode int) bool
	// Titles returns the titles that the program has set since the last call.
	Titles() []string
	// Text returns the screen as plain text, preceded by history lines above it.
	Text(history int) string
	// Screen returns the screen with history lines above it, or all of them for AllHistory.
	Screen(history int) Screen
}

// Folders looks at the folders that terminals run in.
type Folders interface {
	// Check returns an error in words for the user unless path is absolute and a folder.
	Check(path string) error
	// Gone reports whether nothing is at path anymore.
	Gone(path string) bool
	// Resolve follows the links in path.
	Resolve(path string) (string, error)
}
