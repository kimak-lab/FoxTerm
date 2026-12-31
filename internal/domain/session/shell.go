package session

import (
	"errors"
	"strings"
	"unicode/utf8"
)

// ShellState is what an agent is told about a shell that it has opened.
type ShellState string

const (
	// ShellReady means that no program runs in it, as far as FoxTerm can tell.
	ShellReady   ShellState = "ready"
	ShellRunning ShellState = "running"
	// ShellConfirm means that the user was asked about a command.
	ShellConfirm ShellState = "confirm"
	ShellEnded   ShellState = "ended"
	// ShellSaved means that FoxTerm was closed since, and that the user has not opened the shell again.
	ShellSaved ShellState = "saved"
)

// AgentShell is a shell that an agent has opened.
type AgentShell struct {
	Info  Info       `json:"info"`
	State ShellState `json:"state"`
}

// MaxCommand is the most characters that a command of an agent can have. The user has to read all of it.
const MaxCommand = 4000

// CheckCommand decides whether the user may be asked to run a command of an agent in a shell. The text has to be trimmed. What
// the user reads must be all that the shell gets, and exactly one line of it.
func CheckCommand(text string) error {
	switch {
	case text == "":
		return errors.New("The command is empty.")
	case strings.ContainsAny(text, "\r\n\u2028\u2029"):
		return errors.New("The command has several lines. Send one line at a time, or write a script and run that.")
	case strings.ContainsFunc(text, func(r rune) bool { return r < 0x20 || r >= 0x7f && r <= 0x9f }):
		return errors.New("The command contains control characters.")
	case !utf8.ValidString(text) || DropHidden(text) != text:
		return errors.New("The command contains characters that the user could not see.")
	case strings.HasSuffix(text, `\`):
		return errors.New("The command ends with a backslash, so the shell would wait for another line.")
	case utf8.RuneCountInString(text) > MaxCommand:
		return errors.New("The command is longer than 4,000 characters. Write a script and run that.")
	}
	return nil
}
