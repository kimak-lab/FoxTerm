package session

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Claude Code has no hook for the moment a dialog is answered, only for when the tool is done. But its
// title starts with ✳ while it waits for the user, also in a dialog, and with ◐ or ◑ while it works. A
// title without these marks changes nothing: the dialog then counts as open until the tool is done.

// answerDelay is how long the title has to show work before a dialog counts as answered, in case the
// next one opens right after it.
const answerDelay = 300 * time.Millisecond

// readTitle takes a new title of Claude Code. It reports whether the title went from waiting to working
// while a dialog was open. If s.asked is still the same after answerDelay, the dialog was answered.
func (s *state) readTitle(title string) bool {
	mark, _, _ := strings.Cut(title, " ")
	if mark == "◐" || mark == "◑" {
		left := s.resting && s.status() != s.phase
		s.resting = false
		return left
	}
	// A dialog may be open again. If one that counts as answered is not done, it can be that one.
	s.resting = mark == "✳"
	s.asked++
	s.setAnswered(false)
	return false
}

// claudeTitle ends the wait for the user as soon as the title shows that all dialogs were answered.
func (m *Manager) claudeTitle(s *session, title string) {
	m.mu.Lock()
	before := s.state.status()
	left, asked := s.state.readTitle(title), s.state.asked
	reopened := s.state.status() != before
	m.mu.Unlock()
	if reopened {
		m.update(s, s.reactedLocked)
	}
	if left {
		time.AfterFunc(answerDelay, func() {
			m.update(s, func() {
				if s.state.asked == asked {
					s.state.setAnswered(true)
				}
			})
		})
	}
}

func claudeCommand(cfg Config, id string, t spec, browser *MCPServer) (string, []string, []string, error) {
	settings, err := claudeSettings(cfg, id, browser)
	if err != nil {
		return "", nil, nil, err
	}
	args := []string{"--settings", settings}
	if browser != nil {
		file, err := browser.claudeConfig()
		if err != nil {
			return "", nil, nil, err
		}
		// Before another option, as --mcp-config takes every word up to the next one. The servers of the
		// user stay, so there is no --strict-mcp-config.
		args = append([]string{"--mcp-config", file}, args...)
	}
	// Without the flag, a manual session could resume in a different default mode. Only DefaultMode
	// leaves it out: Claude's own "default" value for the flag means manual.
	if t.PermissionMode != DefaultMode {
		args = append(args, "--permission-mode", t.PermissionMode)
	}
	if t.Conversation != "" {
		// Claude continues with the conversation's last model.
		args = append(args, "--resume", t.Conversation)
	} else if t.Model != "" {
		args = append(args, "--model", t.Model)
	}
	return cfg.Claude, args, nil, nil
}

// claudeSettings are the settings that FoxTerm adds to those of the user: the hooks, and for a session
// with a browser, the rules that let its tools run without asking. Rules of the user that deny or ask
// still do.
func claudeSettings(cfg Config, id string, browser *MCPServer) (string, error) {
	args := append(slices.Clone(cfg.Hook[1:]), cfg.Socket, id)
	hook := map[string]any{"type": "command", "command": cfg.Hook[0], "args": args, "timeout": 10}
	hooks := map[string]any{}
	for _, e := range HookEvents {
		hooks[e] = []any{map[string]any{"hooks": []any{hook}}}
	}
	settings := map[string]any{"hooks": hooks}
	if browser != nil {
		allow := []string{}
		for _, tool := range browser.Tools {
			allow = append(allow, "mcp__"+browser.Name+"__"+tool)
		}
		settings["permissions"] = map[string]any{"allow": allow}
	}
	b, err := json.Marshal(settings)
	return string(b), err
}

var claudeBlockedCommands = []string{
	"/permissions", "/allowed-tools", "/config", "/settings", "/sandbox", "/add-dir", "/login", "/logout",
}

func checkClaudeCommand(word string) error {
	for _, c := range claudeBlockedCommands {
		// Prefixes are rejected too, because Enter can complete them to the full command.
		if strings.HasPrefix(c, word) {
			return fmt.Errorf("%s changes permissions or the account, so only the user may run it.", c)
		}
	}
	return nil
}
