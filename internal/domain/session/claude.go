package session

import (
	"fmt"
	"strings"
	"time"
)

// Claude Code has no hook for the moment a dialog is answered, only for when the tool is done. But its
// title starts with ✳ while it waits for the user, also in a dialog, and with ◐ or ◑ while it works. A
// title without these marks changes nothing: the dialog then counts as open until the tool is done.

// AnswerDelay is how long the title has to show work before a dialog counts as answered, in case the
// next one opens right after it.
const AnswerDelay = 300 * time.Millisecond

// ReadTitle takes a new title of Claude Code. It reports whether the title went from waiting to working
// while a dialog was open. If Asked is still the same after AnswerDelay, the dialog was answered.
func (s *State) ReadTitle(title string) bool {
	mark, _, _ := strings.Cut(title, " ")
	if mark == "◐" || mark == "◑" {
		left := s.resting && s.Status() != s.phase
		s.resting = false
		return left
	}
	// A dialog may be open again. If one that counts as answered is not done, it can be that one.
	s.resting = mark == "✳"
	s.asked++
	s.SetAnswered(false)
	return false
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
