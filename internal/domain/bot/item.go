package bot

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"foxterm/internal/domain/checks"
	"foxterm/internal/domain/session"
)

// ItemKind is what an item of a chat is.
type ItemKind string

const (
	// Asked is a message of the user, and Said one of the bot.
	Asked ItemKind = "asked"
	Said  ItemKind = "said"
	// Heard is a message of the agent in a terminal.
	Heard ItemKind = "heard"
	// Used is a tool that the bot has used.
	Used ItemKind = "used"
	// Permission is a question that only the user can answer.
	Permission ItemKind = "permission"
	// Note is from FoxTerm, such as why a turn has failed.
	Note ItemKind = "note"
)

// Item is one thing in a chat. They are in the order in which they began.
type Item struct {
	// ID is unique in the chat, and higher than the ones before it.
	ID   int       `json:"id"`
	Kind ItemKind  `json:"kind"`
	At   time.Time `json:"at"`
	// Text is Markdown for Said and Heard, and plain text otherwise.
	Text string `json:"text,omitempty"`
	// From is the full name of the session for Heard. Waiting means that the bot has not been given it yet.
	From    string `json:"from,omitempty"`
	Waiting bool   `json:"waiting,omitempty"`
	// Computer is where the user has written it, or where the session of Heard is.
	Computer string `json:"computer,omitempty"`
	// Unsent means that the server does not have it like this yet. The window does not need it.
	Unsent bool `json:"unsent,omitempty"`
	// Tool is set for Used, Request for Permission, and Why for a Note about a failure.
	Tool    *Tool    `json:"tool,omitempty"`
	Request *Request `json:"request,omitempty"`
	Why     Reason   `json:"why,omitempty"`
}

// Action is what a tool does, as far as it matters to the user.
type Action string

const (
	Read    Action = "read"
	Search  Action = "search"
	Edit    Action = "edit"
	Command Action = "command"
	Web     Action = "web"
	// Message writes to the agent in a terminal.
	Write Action = "message"
	// Other is any other tool, such as one of an MCP server.
	Other Action = "other"
)

// ToolState is how far a tool is.
type ToolState string

const (
	Running ToolState = "running"
	Done    ToolState = "done"
	Failed  ToolState = "failed"
	Denied  ToolState = "denied"
	// Stopped means that the turn has ended before the tool did.
	Stopped ToolState = "stopped"
)

// Tool is one use of a tool.
type Tool struct {
	Action Action `json:"action"`
	// Name is what the AI CLI calls it.
	Name string `json:"name"`
	// Detail is the command, the file, what was searched for, or the session that Message is for.
	Detail  string    `json:"detail"`
	Message string    `json:"message,omitempty"`
	State   ToolState `json:"state"`
	// Changes are the ones to files.
	Changes []Change `json:"changes,omitempty"`
	// Output is what the tool has returned. The window only gets it when the user opens it, and knows by HasOutput that there is
	// some. Cut means that the end is missing.
	Output    string `json:"output,omitempty"`
	HasOutput bool   `json:"hasOutput,omitempty"`
	Cut       bool   `json:"cut,omitempty"`
}

// SetOutput keeps as much of the output as fits.
func (t *Tool) SetOutput(text string) {
	text = strings.TrimRight(checks.Clean([]byte(text)), "\n")
	if utf8.RuneCountInString(text) > MaxOutput {
		text, t.Cut = string([]rune(text)[:MaxOutput]), true
	}
	t.Output, t.HasOutput = text, text != ""
}

// ChangeKind is what happens to a file.
type ChangeKind string

const (
	AddFile    ChangeKind = "add"
	UpdateFile ChangeKind = "update"
	DeleteFile ChangeKind = "delete"
	// WriteFile replaces all of a file, or adds it.
	WriteFile ChangeKind = "write"
)

// Change is one to a file. It has either Diff, which is a part of a unified diff, or Before and After.
type Change struct {
	Path string     `json:"path"`
	Kind ChangeKind `json:"kind"`
	// To is the new path of a file that is moved.
	To     string `json:"to,omitempty"`
	Diff   string `json:"diff,omitempty"`
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
	// All means that Before is replaced wherever it is in the file.
	All bool `json:"all,omitempty"`
}

// RequestState is what the user has decided.
type RequestState string

const (
	Open    RequestState = "open"
	Allowed RequestState = "allowed"
	Refused RequestState = "refused"
	// Expired means that the bot has stopped before there was an answer. It was not allowed then.
	Expired RequestState = "expired"
)

// Request is what a bot needs permission for. All of it is shown, because the user decides on it.
type Request struct {
	Action Action `json:"action"`
	Name   string `json:"name"`
	// Text is the command, the message, or what another tool is given.
	Text string `json:"text"`
	// To is the session that a message is for.
	To      string   `json:"to,omitempty"`
	Changes []Change `json:"changes,omitempty"`
	// Folder is where a command runs.
	Folder string `json:"folder"`
	// Reason is what the bot says about it. It is not to be trusted more than the bot.
	Reason string `json:"reason"`
	// Complete is false if FoxTerm does not know what it is about. Then it can only be refused.
	Complete bool         `json:"complete"`
	State    RequestState `json:"state"`
}

// Reveal returns text with everything visible that could hide something from the reader. What the user allows must be what they
// have read, so nothing is left out.
func Reveal(text string) string {
	text = strings.ToValidUTF8(text, string(utf8.RuneError))
	hides := session.DropHidden(text) != text
	var out strings.Builder
	for i, r := range text {
		switch {
		case r == '\r' && strings.HasPrefix(text[i:], "\r\n"):
		case r == '\n' || r == '\t':
			out.WriteRune(r)
		case r < 0x20 || r >= 0x7f && r <= 0x9f || r == 0x2028 || r == 0x2029 || hides && session.DropHidden(string(r)) == "":
			fmt.Fprintf(&out, `\u{%x}`, r)
		default:
			out.WriteRune(r)
		}
	}
	return out.String()
}

// Shown returns the request with everything visible.
func (r Request) Shown() Request {
	r.Name, r.Text, r.To, r.Folder, r.Reason, r.Changes = Reveal(r.Name), Reveal(r.Text), Reveal(r.To), Reveal(r.Folder), Reveal(r.Reason), ShownChanges(r.Changes)
	return r
}

// Prompt is what a bot is given for messages of the user and of agents. before is what it has to know first, or "", see Moved.
func Prompt(before string, items []Item) string {
	var parts []string
	if before != "" {
		parts = append(parts, before)
	}
	for _, i := range items {
		switch {
		case i.Kind == Heard:
			parts = append(parts, session.BotText(i.From, i.Text))
		case len(items) > 1 || before != "":
			parts = append(parts, session.UserText(i.Text))
		default:
			parts = append(parts, i.Text)
		}
	}
	return strings.Join(parts, "\n\n")
}

// ShownChanges returns the changes with everything visible.
func ShownChanges(list []Change) []Change {
	out := make([]Change, len(list))
	for i, c := range list {
		c.Path, c.To, c.Diff, c.Before, c.After = Reveal(c.Path), Reveal(c.To), Reveal(c.Diff), Reveal(c.Before), Reveal(c.After)
		out[i] = c
	}
	return out
}

// Unsettled reports whether Settle would change an item.
func (i Item) Unsettled() bool {
	return i.Request != nil && i.Request.State == Open || i.Tool != nil && i.Tool.State == Running
}

// Settle returns the items of a chat whose bot does not run anymore: what was open is not open now.
func Settle(items []Item) []Item {
	for i := range items {
		if r := items[i].Request; r != nil && r.State == Open {
			r.State = Expired
		}
		if t := items[i].Tool; t != nil && t.State == Running {
			t.State = Stopped
		}
	}
	return items
}
