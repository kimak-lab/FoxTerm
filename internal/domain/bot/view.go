package bot

import "time"

// Status is what a bot or a chat does now.
type Status string

const (
	Idle Status = "idle"
	// Queued means that it waits until fewer than MaxWorking others work.
	Queued  Status = "queued"
	Working Status = "working"
	// Asking means that it waits for the user.
	Asking Status = "asking"
)

// Overview is all that the window shows, but for what was said.
type Overview struct {
	Bots []View `json:"bots"`
	// Trusted are the IDs of the projects whose folder the user trusts for bots.
	Trusted []string `json:"trusted"`
}

// View is a bot with its chats, the last one first.
type View struct {
	Bot
	Status Status     `json:"status"`
	Chats  []ChatView `json:"chats"`
}

// ChatView is a chat in a list.
type ChatView struct {
	ID        string    `json:"id"`
	BotID     string    `json:"botId"`
	Title     string    `json:"title"`
	ProjectID string    `json:"projectId"`
	Folder    string    `json:"folder"`
	Preview   string    `json:"preview"`
	Updated   time.Time `json:"updated"`
	Unread    bool      `json:"unread"`
	Failed    bool      `json:"failed"`
	Status    Status    `json:"status"`
	// Request is the first one that waits, without what it is about.
	Request *Request `json:"request,omitempty"`
	// Closed is why nothing can be sent, or "".
	Closed Closed `json:"closed"`
	// Since is when the turn has begun, or zero.
	Since time.Time `json:"since"`
}

// Closed is why a chat is only for reading.
type Closed string

const (
	// ProjectRemoved means that the project is no longer in FoxTerm, and ProjectMoved that it has another folder.
	ProjectRemoved Closed = "removed"
	ProjectMoved   Closed = "moved"
)

// Page is a chat that the window has opened.
type Page struct {
	Chat string `json:"chat"`
	// Seq is the number of the last Update that is in Items.
	Seq   int    `json:"seq"`
	Items []Item `json:"items"`
}

// Update has the items of the chat that the window has opened that are new or different. If its Seq is not the next one, the
// window has missed something.
type Update struct {
	Chat  string `json:"chat"`
	Seq   int    `json:"seq"`
	Items []Item `json:"items"`
}

// Message is what the user sends.
type Message struct {
	BotID string `json:"botId"`
	// ChatID is empty for a new chat, which then works in ProjectID. That may be empty too.
	ChatID    string `json:"chatId"`
	ProjectID string `json:"projectId"`
	Text      string `json:"text"`
}
