// Package settings holds the user's settings. Only the UI can change them: over MCP they would let
// an agent choose which programs run.
package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"

	"foxterm/internal/browser"
	"foxterm/internal/session"
)

// Theme is the color scheme of the app.
type Theme string

const (
	Dark  Theme = "dark"
	Light Theme = "light"
	// System follows the desktop.
	System Theme = "system"
)

const (
	minFontSize, maxFontSize     = 8, 32
	minScrollback, maxScrollback = 1_000, 100_000
)

// fontRE keeps the font name from breaking out of the quotes around it in CSS.
var fontRE = regexp.MustCompile(`^[\pL\pN][\pL\pN ._+-]{0,99}$`)

type Settings struct {
	Theme Theme `json:"theme"`
	// Font is the terminal font. Empty means the app's own choice.
	Font     string `json:"font"`
	FontSize int    `json:"fontSize"`
	// Scrollback is the number of lines kept above the screen.
	Scrollback int `json:"scrollback"`
	// Kind, Claude, and Codex fill in the dialog for a new terminal. Sessions opened over MCP also
	// use the model and permission mode of Claude and Codex, where the agent names none.
	Kind     session.Kind `json:"kind"`
	Claude   Agent        `json:"claude"`
	Codex    Agent        `json:"codex"`
	Programs Programs     `json:"programs"`
	// ConfirmSend asks the user before an agent submits text over MCP.
	ConfirmSend bool `json:"confirmSend"`
	// CheckUpdates lets the app look for updates by itself.
	CheckUpdates bool `json:"checkUpdates"`
	// Notifications are what the user is told about on the desktop.
	Notifications Notifications `json:"notifications"`
	// RemoteAccess lets other computers of the user connect to this one. Each of them also needs an
	// approval in the app window.
	RemoteAccess bool `json:"remoteAccess"`
}

// Notifications are the choices about desktop notifications.
type Notifications struct {
	// Enabled turns all of them on or off. The choices below keep their value meanwhile.
	Enabled bool `json:"enabled"`
	// One for each kind of thing that a session can tell.
	Permission bool `json:"permission"`
	Question   bool `json:"question"`
	Send       bool `json:"send"`
	Finished   bool `json:"finished"`
	Failed     bool `json:"failed"`
	// Details adds the command that needs permission, or the start of the answer, which others may then
	// read on the screen too. Sound plays one with each notification. Both are off unless the user turns
	// them on.
	Details bool `json:"details"`
	Sound   bool `json:"sound"`
	// Muted are the projects that give no notifications on this computer.
	Muted []MutedProject `json:"muted"`
	// Computers says which sessions of another computer give notifications on this one, by the ID of
	// that computer. Without an entry, all of them do.
	Computers map[string]OtherSessions `json:"computers"`
}

// OtherSessions is a choice of sessions on another computer.
type OtherSessions string

const (
	AllSessions OtherSessions = "all"
	// AgentSessions are the ones that an agent has opened from another computer.
	AgentSessions OtherSessions = "agents"
	NoSessions    OtherSessions = "off"
)

func (o OtherSessions) valid() bool {
	return o == AllSessions || o == AgentSessions || o == NoSessions
}

// MutedProject is a project that the user has muted.
type MutedProject struct {
	// ID is the one that the window uses: for a project of another computer, it starts with the ID of
	// that computer.
	ID string `json:"id"`
	// Name is the last known one, to show while the computer of the project is not connected.
	Name string `json:"name"`
}

// Agent is what a new terminal or MCP session of an AI CLI starts with.
type Agent struct {
	Model          string `json:"model"`
	PermissionMode string `json:"permissionMode"`
}

// Programs are absolute paths. Empty means the app looks for the program itself.
type Programs struct {
	Claude string `json:"claude"`
	Codex  string `json:"codex"`
	Shell  string `json:"shell"`
	// Browser opens web pages with the profiles of FoxTerm.
	Browser string `json:"browser"`
}

func Default() Settings {
	agent := Agent{PermissionMode: session.PermissionModes[0]}
	return Settings{
		Theme: Dark, FontSize: 13, Scrollback: 10_000,
		Kind: session.Claude, Claude: agent, Codex: agent, ConfirmSend: true, CheckUpdates: true,
		Notifications: Notifications{Enabled: true, Permission: true, Question: true, Send: true, Finished: true, Failed: true},
	}
}

// Load reads the settings. Whatever is missing or invalid gets its default, and the settings
// returned with an error can be used too.
func Load(path string) (Settings, error) {
	s := Default()
	body, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	} else if err != nil {
		return s, fmt.Errorf("cannot read the settings: %w", err)
	}
	if err := json.Unmarshal(body, &s); err != nil {
		// A corrupt file is set aside, not overwritten, so that it can still be repaired.
		return Default(), errors.Join(
			fmt.Errorf("settings are corrupt, moved to %s.corrupt: %w", path, err),
			os.Rename(path, path+".corrupt"),
		)
	}
	for _, r := range rules {
		if err := r.check(s); err != nil {
			log.Printf("setting ignored: %v", err)
			r.reset(&s, Default())
		}
	}
	return s, nil
}

func (s Settings) Save(path string) error {
	body, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return session.WriteFile(path, body)
}

// Check reports what is wrong with settings that are about to replace old. A program is only
// checked if it changes, so that one that has since been uninstalled does not block the rest.
func (s Settings) Check(old Settings) error {
	for _, r := range rules {
		if err := r.check(s); err != nil {
			return err
		}
	}
	for _, p := range [][2]string{
		{s.Programs.Claude, old.Programs.Claude},
		{s.Programs.Codex, old.Programs.Codex},
		{s.Programs.Shell, old.Programs.Shell},
	} {
		if p[0] == "" || p[0] == p[1] {
			continue
		}
		if !filepath.IsAbs(p[0]) {
			return fmt.Errorf("The program must be an absolute path: %s", p[0])
		}
		if _, err := exec.LookPath(p[0]); err != nil {
			return fmt.Errorf("This is not a program that can be run: %s", p[0])
		}
	}
	if p := s.Programs.Browser; p != "" && p != old.Programs.Browser {
		return browser.Check(p)
	}
	return nil
}

// rules check one setting each, so that Load can reset only the invalid ones.
var rules = []struct {
	check func(Settings) error
	reset func(s *Settings, d Settings)
}{
	{
		func(s Settings) error {
			if !slices.Contains([]Theme{Dark, Light, System}, s.Theme) {
				return fmt.Errorf("Unknown theme: %s", s.Theme)
			}
			return nil
		},
		func(s *Settings, d Settings) { s.Theme = d.Theme },
	},
	{
		func(s Settings) error {
			if s.Font != "" && !fontRE.MatchString(s.Font) {
				return errors.New("Enter the name of one font, without quotes or commas.")
			}
			return nil
		},
		func(s *Settings, d Settings) { s.Font = d.Font },
	},
	{
		func(s Settings) error {
			if s.FontSize < minFontSize || s.FontSize > maxFontSize {
				return fmt.Errorf("The font size must be between %d and %d.", minFontSize, maxFontSize)
			}
			return nil
		},
		func(s *Settings, d Settings) { s.FontSize = d.FontSize },
	},
	{
		func(s Settings) error {
			if s.Scrollback < minScrollback || s.Scrollback > maxScrollback {
				return fmt.Errorf("Scrollback must be between %d and %d lines.", minScrollback, maxScrollback)
			}
			return nil
		},
		func(s *Settings, d Settings) { s.Scrollback = d.Scrollback },
	},
	{
		func(s Settings) error {
			if s.Kind != session.Shell && !s.Kind.IsAgent() {
				return fmt.Errorf("Unknown terminal type: %s", s.Kind)
			}
			return nil
		},
		func(s *Settings, d Settings) { s.Kind = d.Kind },
	},
	{
		func(s Settings) error {
			return session.CheckAgent(session.Claude, s.Claude.Model, s.Claude.PermissionMode)
		},
		func(s *Settings, d Settings) { s.Claude = d.Claude },
	},
	{
		func(s Settings) error {
			return session.CheckAgent(session.Codex, s.Codex.Model, s.Codex.PermissionMode)
		},
		func(s *Settings, d Settings) { s.Codex = d.Codex },
	},
	{
		func(s Settings) error {
			for _, o := range s.Notifications.Computers {
				if !o.valid() {
					return fmt.Errorf("Unknown choice of sessions: %s", o)
				}
			}
			return nil
		},
		func(s *Settings, _ Settings) {
			maps.DeleteFunc(s.Notifications.Computers, func(_ string, o OtherSessions) bool { return !o.valid() })
		},
	},
	{
		// A relative path would depend on the folder that the app was started in, which can be a
		// project. Unlike the other programs, this one is checked also if the file was edited by hand.
		func(s Settings) error {
			if p := s.Programs.Browser; p != "" && !filepath.IsAbs(p) {
				return fmt.Errorf("The program must be an absolute path: %s", p)
			}
			return nil
		},
		func(s *Settings, d Settings) { s.Programs.Browser = d.Programs.Browser },
	},
}
