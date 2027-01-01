package agentcli

import (
	"encoding/json"
	"slices"

	"foxterm/internal/domain/session"
)

func claudeCommand(cfg Config, o session.Options, l session.Launch) (string, []string, []string, error) {
	settings, err := claudeSettings(cfg, l.ID, l.Browser)
	if err != nil {
		return "", nil, nil, err
	}
	args := []string{"--settings", settings}
	if l.Browser != nil {
		file, err := claudeConfig(l.Browser)
		if err != nil {
			return "", nil, nil, err
		}
		// Before another option, as --mcp-config takes every word up to the next one. The servers of the
		// user stay, so there is no --strict-mcp-config.
		args = append([]string{"--mcp-config", file}, args...)
	}
	// Claude Code shows it in its title and in its list of sessions. Without one, it makes its own from the
	// conversation, which says more than a default name of FoxTerm.
	if l.Name != "" {
		args = append(args, "--name", l.Name)
	}
	// Without the flag, a manual session could resume in a different default mode. Only DefaultMode
	// leaves it out: Claude's own "default" value for the flag means manual.
	if l.PermissionMode != session.DefaultMode {
		args = append(args, "--permission-mode", l.PermissionMode)
	}
	if l.Conversation != "" {
		// Claude continues with the conversation's last model.
		args = append(args, "--resume", l.Conversation)
	} else if l.Model != "" {
		args = append(args, "--model", l.Model)
	}
	return o.Claude, args, nil, nil
}

// claudeSettings are the settings that FoxTerm adds to those of the user: the hooks, and the rules that let
// sendMessage and the tools of a browser run without asking. Rules of the user that deny or ask still do.
func claudeSettings(cfg Config, id string, browser *session.MCPServer) (string, error) {
	args := append(slices.Clone(cfg.Hook[1:]), cfg.Socket, id)
	hooks := map[string]any{}
	for _, e := range session.HookEvents {
		hook := map[string]any{"type": "command", "command": cfg.Hook[0], "args": args, "timeout": 10}
		// Claude Code does not wait for a hook that FoxTerm does nothing with, and its failure stops nothing.
		if !session.ChangesStatus(e) {
			hook["async"] = true
		}
		hooks[e] = []any{map[string]any{"hooks": []any{hook}}}
	}
	allow := []string{"mcp__" + ownServer + "__" + sendMessage}
	if browser != nil {
		for _, tool := range browser.Tools {
			allow = append(allow, "mcp__"+browser.Name+"__"+tool)
		}
	}
	b, err := json.Marshal(map[string]any{"hooks": hooks, "permissions": map[string]any{"allow": allow}})
	return string(b), err
}
