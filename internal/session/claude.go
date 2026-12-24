package session

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

func claudeCommand(cfg Config, id string, t spec) (string, []string, []string, error) {
	settings, err := claudeSettings(cfg, id)
	if err != nil {
		return "", nil, nil, err
	}
	args := []string{"--settings", settings}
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

func claudeSettings(cfg Config, id string) (string, error) {
	args := append(slices.Clone(cfg.Hook[1:]), cfg.Socket, id)
	hook := map[string]any{"type": "command", "command": cfg.Hook[0], "args": args, "timeout": 10}
	hooks := map[string]any{}
	for _, e := range HookEvents {
		hooks[e] = []any{map[string]any{"hooks": []any{hook}}}
	}
	b, err := json.Marshal(map[string]any{"hooks": hooks})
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
