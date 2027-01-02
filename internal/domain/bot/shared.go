package bot

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"foxterm/internal/domain/session"
	"foxterm/protocol/api"
)

// The computers of the user have the same bots and chats, through a server. One computer holds a chat, and only there can it go
// on. What is in this file is what they tell each other, and it is checked when it comes back: who runs the server could have
// changed it.

// maxComputer is how many characters the name of a computer can have.
const maxComputer = 64

// Work is the state of the code that a bot works on.
type Work struct {
	// Commit is the one that is checked out, or "" without git.
	Commit string `json:"commit,omitempty"`
	// Changed means that there is something that is not committed.
	Changed bool `json:"changed,omitempty"`
}

// Place is a computer with the code there.
type Place struct {
	Computer string `json:"computer"`
	Work     Work   `json:"work"`
}

// Sharing is what this computer knows of a chat on the server.
type Sharing struct {
	// Once means that the server has had it, and Shared that it has all of it, but for what is Unsent.
	Once   bool `json:"once,omitempty"`
	Shared bool `json:"shared,omitempty"`
	// Elsewhere means that another computer holds the chat. Computer is its name, and Busy says that the bot works there.
	Elsewhere bool   `json:"elsewhere,omitempty"`
	Computer  string `json:"computer,omitempty"`
	Busy      bool   `json:"busy,omitempty"`
	// Retake means that the server takes this computer for another one, because the user has signed in again.
	Retake bool `json:"retake,omitempty"`
	// Change is the last one of the chat that this computer knows, Has the one that its items are from, and Got the last one of
	// its items.
	Change int64 `json:"change,omitempty"`
	Has    int64 `json:"has,omitempty"`
	Got    int64 `json:"got,omitempty"`
	// Unsent means that there are items with Item.Unsent. Sent and SentBusy are what the server was told about the chat last.
	Unsent   bool   `json:"unsent,omitempty"`
	Sent     string `json:"sent,omitempty"`
	SentBusy bool   `json:"sentBusy,omitempty"`
}

// SharedBot is a bot as the server has it.
type SharedBot struct {
	Profile
	Created time.Time `json:"created"`
}

// SharedChat is a chat as the server has it. It has nothing that only means something on one computer.
type SharedChat struct {
	Title   string    `json:"title"`
	Project string    `json:"project,omitempty"`
	Preview string    `json:"preview"`
	Created time.Time `json:"created"`
	Updated time.Time `json:"updated"`
	Failed  bool      `json:"failed,omitempty"`
	Given   []int     `json:"given,omitempty"`
	Work    Work      `json:"work,omitzero"`
	Copy    bool      `json:"copy,omitempty"`
}

// Share returns the chat as the server gets it.
func (c Chat) Share() SharedChat {
	return SharedChat{
		Title: c.Title, Project: c.Project, Preview: c.Preview, Created: c.Created.UTC(), Updated: c.Updated.UTC(), Failed: c.Failed, Given: c.Given, Work: c.Work, Copy: c.Copy,
	}
}

// Take replaces what the chat was with what the server has sent.
func (c *Chat) Take(body []byte) error {
	var in SharedChat
	if err := json.Unmarshal(body, &in); err != nil {
		return err
	}
	c.Title, c.Preview, c.Project = clean(in.Title, maxTitle), clean(in.Preview, maxPreview), in.Project
	if session.CheckName(in.Project) != nil {
		c.Project = ""
	}
	c.Created, c.Updated, c.Failed, c.Given, c.Copy = in.Created, in.Updated, in.Failed, in.Given, in.Copy
	c.Work = Work{Commit: commit(in.Work.Commit), Changed: in.Work.Changed}
	return nil
}

func commit(text string) string {
	if len(text) > 64 || strings.Trim(text, "0123456789abcdef") != "" {
		return ""
	}
	return text
}

// ReadBot returns a bot that the server has sent.
func ReadBot(id string, body []byte) (Bot, error) {
	var in SharedBot
	if err := json.Unmarshal(body, &in); err != nil {
		return Bot{}, err
	}
	p, err := in.Profile.Tidy()
	return Bot{ID: id, Profile: p, Created: in.Created}, err
}

// clean returns one line of text that hides nothing.
func clean(text string, most int) string {
	text = strings.Join(strings.Fields(session.DropHidden(strings.Map(func(r rune) rune {
		if r < 0x20 || r >= 0x7f && r <= 0x9f || r == 0x2028 || r == 0x2029 {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(text, "")))), " ")
	if runes := []rune(text); len(runes) > most {
		return strings.TrimSpace(string(runes[:most-1])) + "…"
	}
	return text
}

// ComputerName returns the name of a computer as it is shown.
func ComputerName(name string) string { return clean(name, maxComputer) }

// Body returns an item as the server gets it. One that is too large loses what a tool has returned, and its changes to files.
func (i Item) Body() (json.RawMessage, error) {
	i.Unsent = false
	body, err := json.Marshal(i)
	if err != nil || len(body) <= api.MaxBotItemBody {
		return body, err
	}
	if i.Tool != nil {
		t := *i.Tool
		t.Output, t.Cut, t.Changes = "", true, withoutText(t.Changes)
		i.Tool = &t
	}
	if i.Request != nil {
		r := *i.Request
		r.Changes = withoutText(r.Changes)
		i.Request = &r
	}
	if body, err = json.Marshal(i); err == nil && len(body) > api.MaxBotItemBody {
		// JSON makes a character at most six times as long.
		shorten := func(text *string) {
			if most := api.MaxBotItemBody / 32; utf8.RuneCountInString(*text) > most {
				*text = string([]rune(*text)[:most]) + "…"
			}
		}
		shorten(&i.Text)
		if i.Tool != nil {
			shorten(&i.Tool.Detail)
			shorten(&i.Tool.Message)
		}
		if i.Request != nil {
			shorten(&i.Request.Text)
			shorten(&i.Request.Reason)
		}
		body, err = json.Marshal(i)
	}
	return body, err
}

func withoutText(list []Change) []Change {
	out := slices.Clone(list)
	for i := range out {
		out[i].Diff, out[i].Before, out[i].After = "", "", ""
	}
	return out
}

var errItem = errors.New("FoxTerm does not know this kind of item.")

// ReadItem returns an item that the server has sent. A later version can have sent one of a kind that this one does not know.
func ReadItem(id int, body []byte) (Item, error) {
	var i Item
	if err := json.Unmarshal(body, &i); err != nil {
		return i, err
	}
	i.ID, i.Unsent, i.Computer, i.From = id, false, ComputerName(i.Computer), clean(i.From, 2*maxTitle)
	switch i.Kind {
	case Asked, Said, Heard, Note:
		i.Tool, i.Request = nil, nil
	case Used:
		if i.Tool == nil {
			return i, errItem
		}
		i.Request = nil
	case Permission:
		if i.Request == nil {
			return i, errItem
		}
		r := i.Request.Shown()
		i.Tool, i.Request = nil, &r
	default:
		return i, errItem
	}
	if i.Kind != Heard {
		i.Waiting = false
	}
	return i, nil
}

// Rename gives bots with the same name different ones, and returns the IDs of those that have another name now. Every computer
// comes to the same result: the one that was made first keeps its name.
func Rename(bots []Bot) []string {
	order := make([]*Bot, len(bots))
	names := map[string]bool{}
	for i := range bots {
		order[i] = &bots[i]
		names[bots[i].Name] = true
	}
	slices.SortFunc(order, func(a, b *Bot) int {
		if c := a.Created.Compare(b.Created); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	var renamed []string
	taken := map[string]bool{}
	for _, b := range order {
		if taken[b.Name] {
			b.Name = session.FreeName(b.Name, func(n string) bool { return names[n] })
			names[b.Name] = true
			renamed = append(renamed, b.ID)
		}
		taken[b.Name] = true
	}
	return renamed
}
