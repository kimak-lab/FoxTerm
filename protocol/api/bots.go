package api

import (
	"encoding/json"
	"strconv"
	"time"
)

// The bots of a person, and what was said in their chats, for all of the computers of that person. They belong to nobody else:
// no role in an organization can see them. Whoever runs the server can read them, because they are not encrypted for the person
// alone.
//
// The server knows what a bot or a chat is only as far as it has to. The rest is in a Body, which is an object in JSON that the
// apps agree on.
const (
	PathBots     = "/v1/bots"                  // GET BotChanges, with ParamAfter
	PathBot      = "/v1/bots/{id}"             // PUT SaveBot. DELETE: with its chats
	PathBotChat  = "/v1/bots/chats/{id}"       // POST PushBotChat: BotMark. DELETE
	PathBotTake  = "/v1/bots/chats/{id}/take"  // POST TakeBotChat: BotMark
	PathBotItems = "/v1/bots/chats/{id}/items" // GET BotItems, with ParamAfter and ParamAll

	// ParamAll also asks for the items that this device has sent itself, for one that does not have them anymore.
	ParamAll = "all"
)

const (
	MaxBots     = 200
	MaxBotChats = 5000
	// MaxBotBody and the others are bytes of a Body.
	MaxBotBody     = 96 << 10
	MaxBotChatBody = 32 << 10
	MaxBotItemBody = 512 << 10
	// MaxBotItem is the highest ID of an item, and MaxBotBatch how many a request can have. It can be MaxBotRequest bytes long.
	MaxBotItem    = 1_000_000
	MaxBotBatch   = 500
	MaxBotRequest = MaxWikiRequest
	// BotSilence is how long the computer that holds a chat can say nothing while its bot works, until another one may take it
	// anyway. It says something at least every BotBeat then.
	BotSilence = 2 * time.Minute
	BotBeat    = 30 * time.Second
)

// Bot is one of the person. Of one that was deleted, it only has the ID.
type Bot struct {
	ID      string          `json:"id"`
	Body    json.RawMessage `json:"body,omitempty"`
	Change  int64           `json:"change"`
	Deleted bool            `json:"deleted,omitempty"`
}

// SaveBot makes a bot, or replaces what it was. The last one counts.
type SaveBot struct {
	Body json.RawMessage `json:"body"`
}

// BotChat is a chat without what was said in it. Only the computer that holds it can add to it.
type BotChat struct {
	ID   string          `json:"id"`
	Bot  string          `json:"bot,omitempty"`
	Body json.RawMessage `json:"body,omitempty"`
	// Computer is the name of the one that holds it, or empty if none does, as after the server was restored. Mine says that it
	// is the one that asks.
	Computer string `json:"computer,omitempty"`
	Mine     bool   `json:"mine,omitempty"`
	// Busy says that the bot works there, or waits for the user.
	Busy    bool  `json:"busy,omitempty"`
	Change  int64 `json:"change"`
	Deleted bool  `json:"deleted,omitempty"`
}

// BotItem is one thing in a chat. It can change, such as while a tool runs.
type BotItem struct {
	ID   int             `json:"id"`
	Body json.RawMessage `json:"body"`
}

// BotChanges are the bots and chats that have changed since ParamAfter. Ask for the next ones with Last, at once if there are
// More. A chat can come before its bot, until there are no more. A chat also changes with each of its items.
type BotChanges struct {
	// Tag is another one after the server was restored from a backup, or has forgotten the person. Then nothing that somebody
	// knows is sure.
	Tag   string    `json:"tag"`
	Last  int64     `json:"last"`
	Bots  []Bot     `json:"bots"`
	Chats []BotChat `json:"chats"`
	More  bool      `json:"more,omitempty"`
}

// PushBotChat makes a chat that the device then holds, or changes one that it holds. It is refused with CodeMoved if another one
// does, and with CodeFull if there is no more room.
type PushBotChat struct {
	Bot  string          `json:"bot"`
	Body json.RawMessage `json:"body"`
	Busy bool            `json:"busy,omitempty"`
	// Items are those that are new or different.
	Items []BotItem `json:"items,omitempty"`
}

// TakeBotChat lets the device that asks hold the chat from now on. It is refused with CodeBusy while the bot works on the other
// one, and with CodeSilent if that one has said nothing for BotSilence. Anyway is for the user who wants it then.
type TakeBotChat struct {
	Anyway bool `json:"anyway,omitempty"`
}

// BotMark has the last change of a chat. A device that took it has to get everything up to there before it adds something.
type BotMark struct {
	Change int64 `json:"change"`
}

// BotItems are what has changed in a chat since ParamAfter, in the order in which that happened. Without ParamAll, they are only
// those of other computers.
type BotItems struct {
	Last  int64     `json:"last"`
	Items []BotItem `json:"items"`
	More  bool      `json:"more,omitempty"`
}

// BotVersion is what Versions.Bots is for a BotChanges. It is never empty, also if the person has no bots.
func BotVersion(tag string, last int64) string {
	if tag == "" {
		return "none"
	}
	return tag + "." + strconv.FormatInt(last, 10)
}
