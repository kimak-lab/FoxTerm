package bot

import "foxterm/internal/domain/session"

// Agent is a bot that uses a tool of FoxTerm.
type Agent struct {
	// Chat is the ID of the chat that it works for, and Name the one of the bot.
	Chat, Name string
	Kind       session.Kind
	// Project is the one of the chat, or nil if that has none.
	Project *session.Project
}

// Agents finds out which bot a process belongs to. It cannot do anything with the bots.
type Agents interface {
	// AgentOf returns the bot that one of these processes is, if there is one.
	AgentOf(pids []int) (Agent, bool)
}
