package bot

import (
	"strings"

	"foxterm/internal/domain/session"
)

// Agent is a bot that uses a tool of FoxTerm.
type Agent struct {
	// Chat is the ID of the chat that it works for, and Name the one of the bot.
	Chat, Name string
	Kind       session.Kind
	// Project is the one of the chat, or nil if that has none.
	Project *session.Project
}

// Sender is the bot as the one who sends a message.
func (a Agent) Sender() session.BotSender {
	return session.BotSender{Chat: a.Chat, Address: Address(a.Name, a.Chat)}
}

// Address is where agents in terminals send their answers to a bot. It names the chat, because a bot can have several.
func Address(name, chat string) string {
	return session.BotMark + name + "/" + strings.ToLower(chat[:min(len(chat), 8)])
}

// IsAddress reports whether a message is for a bot.
func IsAddress(to string) bool { return strings.HasPrefix(to, session.BotMark) }

// Agents is what agents reach of the bots. They cannot make or change one, or answer what it asks the user.
type Agents interface {
	// AgentOf returns the bot that one of these processes is, if there is one.
	AgentOf(pids []int) (Agent, bool)
	// Allowed reports whether the user has allowed the bot of a chat to send this text there. It counts once.
	Allowed(chat, to, text string) bool
	// ChatAt returns the ID of the chat with an address, or "".
	ChatAt(address string) string
	// Hear gives the bot of a chat a message of the agent in a session. It does not wait for the bot.
	Hear(chat, from, text string) error
}
