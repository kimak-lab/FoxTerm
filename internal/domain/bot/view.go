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
	Sync    Sync     `json:"sync"`
}

// Sync is how the bots get to the other computers of the user.
type Sync struct {
	// Account is the one of the server that has them, and On says that the user wants that. Asked means that they have decided.
	Account string `json:"account"`
	On      bool   `json:"on"`
	Asked   bool   `json:"asked"`
	// Problem is why it does not work now, or "". Text has more about it.
	Problem SyncProblem `json:"problem"`
	Text    string      `json:"text"`
	// Unsent is how many chats the server does not have like this computer.
	Unsent int `json:"unsent"`
}

// SyncProblem is why the server does not have everything.
type SyncProblem string

const (
	// SyncSilent means that the server does not answer, and SyncSignedOut that the user has to sign in again.
	SyncSilent    SyncProblem = "silent"
	SyncSignedOut SyncProblem = "signed-out"
	// SyncOld means that the server is of a version that has no bots, and SyncFull that there is no more room.
	SyncOld  SyncProblem = "old"
	SyncFull SyncProblem = "full"
	// SyncRefused is anything else that the server says.
	SyncRefused SyncProblem = "refused"
)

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
	// Project is the name of the project, also if this computer does not have it. Suggest is the ID of the one here that it may
	// be, or "".
	Project string `json:"project"`
	Suggest string `json:"suggest"`
	// Computer is the one that holds the chat if that is not this one, and Busy says that the bot works there.
	Computer string `json:"computer"`
	Busy     bool   `json:"busy"`
	Copy     bool   `json:"copy"`
	// Unsent means that the server does not have all of it yet, and Local is why it will not get it, or "".
	Unsent bool  `json:"unsent"`
	Local  Local `json:"local"`
}

// Local is why a chat stays on this computer, although the user wants the others to have it.
type Local string

const (
	// LocalServer means that its project belongs to an organization on another server.
	LocalServer Local = "server"
	LocalFull   Local = "full"
	// LocalRefused means that the server does not take it.
	LocalRefused Local = "refused"
)

// Closed is why a chat is only for reading.
type Closed string

const (
	// ProjectRemoved means that the project is no longer in FoxTerm, and ProjectMoved that it has another folder.
	ProjectRemoved Closed = "removed"
	ProjectMoved   Closed = "moved"
	// Elsewhere means that another computer holds the chat, and NoFolder that the user has not said which project it is here.
	Elsewhere Closed = "elsewhere"
	NoFolder  Closed = "folder"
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
