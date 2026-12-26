package session

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
)

// agent describes an AI CLI that can run in a terminal. Supporting another CLI means adding an
// entry to agents, and one for how it is started in package agentcli.
type agent struct {
	label string
	// modes are the permission modes it supports besides AutoMode and DefaultMode. The first is
	// used when none is given.
	modes []string
	// apply records a hook event.
	apply func(*State, Event)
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
		apply:        (*State).apply,
		checkCommand: checkClaudeCommand,
		lost:         "No conversation found",
		resume:       "claude --resume",
	},
	Codex: {
		label:        "Codex",
		modes:        []string{"manual", "acceptEdits"},
		apply:        (*State).applyCodex,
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

// Label is what the AI CLI is called.
func (k Kind) Label() string { return agents[k].label }

// StrictestMode is the permission mode of an AI CLI when none is given, and "" for a shell.
func (k Kind) StrictestMode() string {
	if a, ok := agents[k]; ok {
		return a.modes[0]
	}
	return ""
}

// TitleStatus derives the status from the terminal title, for an AI CLI that needs it. It returns "" for a
// title that says nothing about it. Claude Code has State.ReadTitle instead.
func (k Kind) TitleStatus(title string) Status {
	if a := agents[k]; a.title != nil {
		return a.title(title)
	}
	return ""
}

// Lost is what an AI CLI prints if the conversation to continue no longer exists.
func (k Kind) Lost() string { return agents[k].lost }

// ResumeCommand is the command that continues the conversation outside the app.
func (i Info) ResumeCommand() string {
	return fmt.Sprintf("%s %s", agents[i.Kind].resume, i.SessionID)
}

// ErrUnknownKind is for a type that is not one of AgentKinds.
func ErrUnknownKind(kind Kind) error { return fmt.Errorf("Unknown terminal type: %s", kind) }

// CheckAgent reports whether an AI CLI can be started with this model and permission mode. An
// empty model means the CLI's own default.
func CheckAgent(kind Kind, model, permissionMode string) error {
	a, ok := agents[kind]
	if !ok {
		return ErrUnknownKind(kind)
	}
	if model != "" && !ValidModel(model) {
		return fmt.Errorf("Invalid model: %s", model)
	}
	if permissionMode != AutoMode && permissionMode != DefaultMode && !slices.Contains(a.modes, permissionMode) {
		return fmt.Errorf("Invalid permission mode for %s: %s", a.label, permissionMode)
	}
	return nil
}

// CheckAgentStart decides what an agent may open. Without a kind, it is Claude Code: clients from
// before Codex was supported send none.
func CheckAgentStart(o StartOptions) error {
	if !cmp.Or(o.Kind, Claude).IsAgent() {
		return errors.New("Only the user may open this type of terminal, in the app window.")
	}
	if o.PermissionMode == AutoMode || o.PermissionMode == DefaultMode {
		return fmt.Errorf("Only the user may choose the %s permission mode, in the app window.", o.PermissionMode)
	}
	return nil
}
