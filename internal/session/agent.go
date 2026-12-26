package session

import "fmt"

// agent describes an AI CLI that can run in a terminal. Supporting another CLI means adding an
// entry to agents.
type agent struct {
	label string
	// modes are the permission modes it supports besides AutoMode and DefaultMode. The first is
	// used when none is given.
	modes []string
	// command returns the program, its arguments, and extra environment variables. browser is nil for a
	// session that gets no browser.
	command func(cfg Config, id string, t spec, browser *MCPServer) (path string, args, env []string, err error)
	// program is the path or name of the CLI, and models asks it for its models.
	program func(cfg Config) string
	models  modelQuery
	// apply records a hook event.
	apply func(*state, Event)
	// title derives the status from the terminal title. It is nil if the hooks are enough,
	// and returns "" for a title it does not recognize.
	title func(string) Status
	// checkCommand decides whether MCP may send a slash command. word is in lower case.
	checkCommand func(word string) error
	// blockedKeys may not be pressed over MCP.
	blockedKeys []string
	// lost is what the program prints if the conversation to continue no longer exists.
	lost string
	// resume is the command that continues a conversation outside the app, without the ID.
	resume string
}

var agents = map[Kind]agent{
	Claude: {
		label:        "Claude Code",
		modes:        PermissionModes,
		command:      claudeCommand,
		program:      func(cfg Config) string { return cfg.Claude },
		models:       claudeModels,
		apply:        (*state).apply,
		checkCommand: checkClaudeCommand,
		lost:         "No conversation found",
		resume:       "claude --resume",
	},
	Codex: {
		label:        "Codex",
		modes:        []string{"manual", "acceptEdits"},
		command:      codexCommand,
		program:      func(cfg Config) string { return cfg.Codex },
		models:       codexModels,
		apply:        (*state).applyCodex,
		title:        codexTitle,
		checkCommand: checkCodexCommand,
		// Left opens Codex's list of all sessions, including ones with other permissions. Tab can
		// submit the prompt, which needs the user's confirmation.
		blockedKeys: []string{"Left", "Tab"},
		lost:        "No saved session found",
		resume:      "codex resume",
	},
}

// AgentKinds are the terminal types that MCP can open. The first is the default.
var AgentKinds = []string{string(Claude), string(Codex)}

// IsAgent reports whether the terminal runs an AI CLI, not a shell.
func (k Kind) IsAgent() bool {
	_, ok := agents[k]
	return ok
}

// ResumeCommand is the command that continues the conversation outside the app.
func (i Info) ResumeCommand() string {
	return fmt.Sprintf("%s %s", agents[i.Kind].resume, i.SessionID)
}
