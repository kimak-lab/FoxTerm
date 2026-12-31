// Package checks has the types for the check of a project: a command of the user, such as the one that runs the tests. How it
// exits says whether the work of an agent is good, not what the agent says about it.
package checks

import (
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"foxterm/internal/domain/session"
)

const (
	// DefaultMinutes is how long a check may take if the user has not chosen anything else.
	DefaultMinutes = 5
	MaxMinutes     = 60
	// MaxOutput is how many bytes of the end of the output are kept.
	MaxOutput = 200_000
)

// Settings are what the user has chosen for a project. There is no check without a command.
type Settings struct {
	Command string `json:"command"`
	// Minutes is how long the command may take.
	Minutes int `json:"minutes"`
}

// Tidy returns the settings as they are kept, or an error in words for the user.
func (s Settings) Tidy() (Settings, error) {
	s.Command = strings.TrimSpace(s.Command)
	if s.Command == "" {
		return Settings{}, nil
	}
	if s.Minutes == 0 {
		s.Minutes = DefaultMinutes
	}
	if s.Minutes < 0 || s.Minutes > MaxMinutes {
		return Settings{}, fmt.Errorf("A check can take from 1 to %d minutes.", MaxMinutes)
	}
	return s, session.CheckCommand(s.Command)
}

// State is how far a check is.
type State string

const (
	Running State = "running"
	// Passed means that the command has exited with 0, and Failed that it has not.
	Passed State = "passed"
	Failed State = "failed"
	// TimedOut and Canceled say nothing about the work.
	TimedOut State = "timed-out"
	Canceled State = "canceled"
)

// Result is the last check in a folder.
type Result struct {
	ProjectID string `json:"projectId"`
	// Terminals are the IDs of the sessions that work in the folder. They share the result.
	Terminals []string `json:"terminals"`
	// Command is the one that was run.
	Command string `json:"command"`
	State   State  `json:"state"`
	// Stale means that an agent has worked in the folder since the check was started.
	Stale bool `json:"stale"`
	// Code is what a command that has Failed has exited with. It is negative if a signal has ended it.
	Code    int       `json:"code"`
	Started time.Time `json:"started"`
	// Ended is zero while it runs.
	Ended time.Time `json:"ended"`
}

// Overview is all that the window shows, but for the output.
type Overview struct {
	// Projects has the settings by the ID of the project. Projects without a check are not in it.
	Projects map[string]Settings `json:"projects"`
	Results  []Result            `json:"results"`
}

// Output is what a check has written, as plain text.
type Output struct {
	Text string `json:"text"`
	// Cut means that the start is missing.
	Cut bool `json:"cut"`
}

// Runner runs a command as the user would in a shell, but without a terminal, so nothing can be typed into it.
type Runner interface {
	// Start writes everything that the command writes to out, from any goroutine.
	Start(folder, command string, out io.Writer) (Process, error)
}

// Process is a command that was started.
type Process interface {
	// Wait returns what the command exits with. It must be called once.
	Wait() (int, error)
	// Kill ends the command with everything that it has started. It can be called at any time.
	Kill()
}

// ErrNoCheck is for a project without a command.
var ErrNoCheck = errors.New("This project has no check yet. Set one in the menu of the project.")

// escapes are the sequences for colors, titles, and the cursor.
var escapes = regexp.MustCompile("\x1b(?:\\[[0-?]*[ -/]*[@-~]|\\][^\x07\x1b]*(?:\x07|\x1b\\\\)?|[ -/]*[0-~])")

// Clean makes output readable as plain text: without colors, and with only the last version of a line that was written again and
// again, such as the one of a progress bar.
func Clean(output []byte) string {
	text := strings.ToValidUTF8(string(output), string(utf8.RuneError))
	text = strings.ReplaceAll(escapes.ReplaceAllString(text, ""), "\r\n", "\n")
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		line = strings.TrimRight(line, "\r")
		lines[i] = line[strings.LastIndexByte(line, '\r')+1:]
	}
	return session.DropHidden(strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\n' && r != '\t' || r >= 0x7f && r <= 0x9f {
			return -1
		}
		return r
	}, strings.Join(lines, "\n")))
}
