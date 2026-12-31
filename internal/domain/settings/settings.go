// Package settings holds the user's settings. Only the UI can change them: over MCP they would let
// an agent choose which programs run.
package settings

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"

	"foxterm/internal/domain/access"
	"foxterm/internal/domain/agenttools"
	"foxterm/internal/domain/editor"
	"foxterm/internal/domain/locale"
	"foxterm/internal/domain/session"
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
	minPort, maxPort             = 1024, 65535
	minFontSize, maxFontSize     = 8, 32
	minScrollback, maxScrollback = 1_000, 100_000
)

// fontRE keeps the font name from breaking out of the quotes around it in CSS.
var fontRE = regexp.MustCompile(`^[\pL\pN][\pL\pN ._+-]{0,99}$`)

type Settings struct {
	Theme Theme `json:"theme"`
	// Locale is the language of the app.
	Locale locale.Lang `json:"locale"`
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
	// Editors are the choices for opening projects in an editor.
	Editors Editors `json:"editors"`
	// ConfirmSend asks the user before an agent submits text over MCP.
	ConfirmSend bool `json:"confirmSend"`
	// AgentTools are the tools that the user has turned on or off for agents on this computer.
	AgentTools agenttools.Choices `json:"agentTools"`
	// CheckUpdates lets the app look for updates by itself.
	CheckUpdates bool `json:"checkUpdates"`
	// Notifications are what the user is told about on the desktop.
	Notifications Notifications `json:"notifications"`
	// RemoteAccess lets other computers of the user connect to this one. Each of them also needs an
	// approval in the app window.
	RemoteAccess bool `json:"remoteAccess"`
	// RemotePort is where this computer listens for them, for UDP and TCP.
	RemotePort int `json:"remotePort"`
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

// Editors are the choices for opening projects in an editor.
type Editors struct {
	// Last is the editor that was used last, by the ID of the computer that has the project: "" for this one.
	Last map[string]editor.ID `json:"last"`
	// Programs are absolute paths. Without one, the app looks for the editor itself.
	Programs map[editor.ID]string `json:"programs"`
}

func badTool(name agenttools.Name, _ bool) bool { return !name.Known() }

func badLast(_ string, id editor.ID) bool { return !id.Known() }

// badProgram is for the same reason as the check of the browser below. "" is as good as no entry.
func badProgram(id editor.ID, path string) bool {
	return !id.Known() || path != "" && !filepath.IsAbs(path)
}

func Default() Settings {
	agent := Agent{PermissionMode: session.PermissionModes[0]}
	return Settings{
		Theme: Dark, Locale: locale.System, FontSize: 13, Scrollback: 10_000,
		Kind: session.Claude, Claude: agent, Codex: agent, ConfirmSend: true, CheckUpdates: true, RemotePort: access.DefaultPort,
		Notifications: Notifications{Enabled: true, Permission: true, Question: true, Send: true, Finished: true, Failed: true},
	}
}

// ValidFont reports whether name can be the font of the terminals.
func ValidFont(name string) bool { return fontRE.MatchString(name) }

// Check reports the first setting that is not valid. It does not look for the programs.
func (s Settings) Check() error {
	for _, r := range rules {
		if err := r.check(s); err != nil {
			return err
		}
	}
	return nil
}

// Repair gives each setting that is not valid its default, and returns what was wrong.
func (s *Settings) Repair() (wrong []error) {
	for _, r := range rules {
		if err := r.check(*s); err != nil {
			wrong = append(wrong, err)
			r.reset(s, Default())
		}
	}
	return wrong
}

// rules check one setting each, so that Repair can reset only the invalid ones.
var rules = []struct {
	check func(Settings) error
	reset func(s *Settings, d Settings)
}{
	{
		func(s Settings) error {
			// Below it, some systems only let an administrator listen.
			if s.RemotePort < minPort || s.RemotePort > maxPort {
				return fmt.Errorf("The port must be between %d and %d.", minPort, maxPort)
			}
			return nil
		},
		func(s *Settings, d Settings) { s.RemotePort = d.RemotePort },
	},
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
			if !s.Locale.Valid() {
				return fmt.Errorf("Unknown language: %s", s.Locale)
			}
			return nil
		},
		func(s *Settings, d Settings) { s.Locale = d.Locale },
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
		// Such as one from a newer version.
		func(s Settings) error {
			for name := range s.AgentTools {
				if !name.Known() {
					return fmt.Errorf("Unknown tool: %s", name)
				}
			}
			return nil
		},
		func(s *Settings, _ Settings) { maps.DeleteFunc(s.AgentTools, badTool) },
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
	{
		func(s Settings) error {
			for computer, id := range s.Editors.Last {
				if badLast(computer, id) {
					return fmt.Errorf("Unknown editor: %s", id)
				}
			}
			return nil
		},
		func(s *Settings, _ Settings) { maps.DeleteFunc(s.Editors.Last, badLast) },
	},
	{
		func(s Settings) error {
			for id, path := range s.Editors.Programs {
				if badProgram(id, path) {
					return fmt.Errorf("The program of an editor must be an absolute path: %s", path)
				}
			}
			return nil
		},
		func(s *Settings, _ Settings) { maps.DeleteFunc(s.Editors.Programs, badProgram) },
	},
}
