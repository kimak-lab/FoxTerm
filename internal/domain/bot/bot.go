// Package bot has the types for bots. A bot is an AI CLI with a name and a role that the user has given it, and that they chat
// with. It has no terminal, and belongs to no project: each of its chats works in the folder of one, or in none.
package bot

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"foxterm/internal/domain/session"
)

const (
	// MaxRole is the most characters that a role can have, and MaxMessage that the user can send at once.
	MaxRole    = 8_000
	MaxMessage = session.MaxDraft
	// MaxOutput is how many characters of what a tool returns are kept.
	MaxOutput = 20_000
	// MaxHeard is how many messages of agents can wait for a chat, and MaxGiven how many of them a bot gets at once.
	MaxHeard = 100
	MaxGiven = 10
	// MaxWorking is how many bots work at the same time. The others wait for their turn.
	MaxWorking = 4

	maxTitle   = 60
	maxPreview = 160
)

// The permission modes of a bot. Strict is the one of a new bot.
const (
	// Strict asks before anything is changed.
	Strict = "manual"
	// Edits lets the bot edit files in its folder without asking.
	Edits = "acceptEdits"
)

// Colors are what the picture of a bot can have. The page knows how they look.
var Colors = []string{"blue", "green", "amber", "red", "violet", "pink", "teal", "gray"}

// Profile is what the user chooses for a bot.
type Profile struct {
	Name  string `json:"name"`
	Color string `json:"color"`
	// Role says what the bot should do and how. It limits nothing: Mode does.
	Role string `json:"role"`
	// Kind is the AI CLI. It cannot change, because its conversations cannot move to another one.
	Kind session.Kind `json:"kind"`
	// Model may be empty, for the default of the CLI.
	Model string `json:"model"`
	Mode  string `json:"mode"`
}

// Bot is one that the user has made.
type Bot struct {
	ID string `json:"id"`
	Profile
	Created time.Time `json:"created"`
}

// Tidy returns the profile as it is kept, or an error in words for the user.
func (p Profile) Tidy() (Profile, error) {
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" {
		return p, errors.New("Enter a name for the bot.")
	}
	if err := session.CheckName(p.Name); err != nil {
		return p, err
	}
	p.Role = strings.TrimSpace(session.DropHidden(strings.ReplaceAll(p.Role, "\r\n", "\n")))
	if utf8.RuneCountInString(p.Role) > MaxRole {
		return p, fmt.Errorf("The role is longer than %d characters.", MaxRole)
	}
	if !slices.Contains(Colors, p.Color) {
		p.Color = Colors[0]
	}
	if p.Mode != Strict && p.Mode != Edits {
		return p, errors.New("This permission mode is not for bots.")
	}
	return p, session.CheckAgent(p.Kind, p.Model, p.Mode)
}

// Instructions are what the AI CLI is told besides its own instructions.
func (p Profile) Instructions() string {
	text := "Your name is " + p.Name + ". You are a bot that the user has made in FoxTerm, a desktop app. " +
		"They talk to you in a chat, not in a terminal: they read your answers as Markdown, and allow or deny what needs permission with a button. " +
		"If you have a question, ask it in your answer. " +
		"With the tools of the MCP server foxterm, if you have it, you can open the Claude Code and Codex sessions in the terminals of FoxTerm and give them work. " +
		"You talk to them by message: send_message writes to one, and its answer comes to you later as a new message that starts with [FoxTerm]. " +
		"So end your turn after you have sent a message, and do not watch the terminal or wait for it."
	if p.Role != "" {
		text += "\n\nThis is your role, as the user has written it:\n\n" + p.Role
	}
	return text
}

// CheckMessage returns a message as it is sent.
func CheckMessage(text string) (string, error) {
	text = strings.Map(func(r rune) rune {
		if r < 0x20 && r != '\n' && r != '\t' || r >= 0x7f && r <= 0x9f {
			return -1
		}
		return r
	}, strings.ReplaceAll(strings.ToValidUTF8(text, ""), "\r\n", "\n"))
	text = strings.TrimSpace(session.DropHidden(text))
	if text == "" {
		return "", errors.New("The message is empty.")
	}
	if utf8.RuneCountInString(text) > MaxMessage {
		return "", fmt.Errorf("The message is longer than %d characters.", MaxMessage)
	}
	return text, nil
}

// Chat is one conversation with a bot. What was said in it is in its Items.
type Chat struct {
	ID    string `json:"id"`
	BotID string `json:"botId"`
	// Title is the start of the first message.
	Title string `json:"title"`
	// ProjectID is empty for a chat without a project.
	ProjectID string `json:"projectId"`
	// Folder is where the bot works. It never changes, so that the chat is only for reading once the project has another one.
	Folder string `json:"folder"`
	// Conversation is the ID that the AI CLI continues with, or "" before it has one. Told are the instructions that it knows.
	Conversation string `json:"conversation"`
	Told         string `json:"told"`
	// Preview is the start of what was said last.
	Preview string    `json:"preview"`
	Created time.Time `json:"created"`
	Updated time.Time `json:"updated"`
	// Unread means that the bot has answered since the user looked.
	Unread bool `json:"unread"`
	// Failed means that the last turn did not come to its end.
	Failed bool `json:"failed"`
	// Given are the IDs of the items that the last turn has begun with.
	Given []int `json:"given,omitempty"`

	// Project is the name of the project, which is how the other computers of the user know it.
	Project string `json:"project,omitempty"`
	// Work is what the bot has left behind at the end of its last turn.
	Work Work `json:"work,omitzero"`
	// Copy means that it has what was said on this computer while the chat went on at another one.
	Copy bool `json:"copy,omitempty"`
	// Missed is the ID of the first item that Conversation does not have, because it is from another computer, or 0. Before is
	// where the chat was until the user went on with it here.
	Missed int   `json:"missed,omitempty"`
	Before Place `json:"before,omitzero"`
	// Sharing is what this computer knows of the chat on the server.
	Sharing Sharing `json:"sharing,omitzero"`
}

// Title makes the title of a chat from its first message.
func Title(text string) string { return firstLine(text, maxTitle) }

// Preview is one line about what was said.
func Preview(text string) string { return firstLine(text, maxPreview) }

func firstLine(text string, most int) string {
	for line := range strings.Lines(text) {
		// A title, a list, or a quote in Markdown, or the start of a block of code.
		line = strings.Join(strings.Fields(strings.TrimLeft(line, "#>*-` \t")), " ")
		if line == "" {
			continue
		}
		if runes := []rune(line); len(runes) > most {
			return strings.TrimSpace(string(runes[:most-1])) + "…"
		}
		return line
	}
	return ""
}
