// Package board has the boards of an organization as this computer knows them. They come from other people, and from a server
// that can be broken: nothing here trusts that they make sense.
package board

import (
	"cmp"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"time"

	"foxterm/protocol/api"
)

// Place is all boards of one organization.
type Place struct{ Account, Org string }

// Copy is what this computer has of them. It never has anything that is gone, except for a comment: it says who has deleted it.
type Copy struct {
	Tag  string // see api.BoardChanges
	Last int64
	// Checked is when the server has last said that this is all.
	Checked  time.Time
	Boards   map[string]api.Board
	Issues   map[string]api.Issue
	Comments map[string]api.Comment
	Images   map[string]api.Image
}

func NewCopy() Copy {
	return Copy{Boards: map[string]api.Board{}, Issues: map[string]api.Issue{}, Comments: map[string]api.Comment{}, Images: map[string]api.Image{}}
}

var errOrder = errors.New("The server sent the boards in the wrong order.")

// Check makes what a server has sent right, or returns why nobody can use it.
func (c *Copy) Check(next *api.BoardChanges) error {
	count := len(next.Boards) + len(next.Issues) + len(next.Comments) + len(next.Images)
	if next.Tag == "" || next.More && (count == 0 || next.Last <= c.Last) || next.Last < c.Last {
		return errOrder
	}
	ok := func(id string, change int64) bool { return api.BoardID(id) && change > c.Last && change <= next.Last }
	name := func(s string) string {
		if s, ok := api.BoardName(s); ok {
			return s
		}
		return "?"
	}
	for i := range next.Boards {
		b := &next.Boards[i]
		if !ok(b.ID, b.Change) || !b.Gone && !api.BoardKey(b.Key) {
			return errOrder
		}
		b.Name = name(b.Name)
		for i := range b.Columns {
			b.Columns[i].Name = name(b.Columns[i].Name)
		}
		for i := range b.Labels {
			b.Labels[i].Name = name(b.Labels[i].Name)
		}
	}
	for i := range next.Issues {
		p := &next.Issues[i]
		if !ok(p.ID, p.Change) {
			return errOrder
		}
		if title, ok := api.IssueTitle(p.Title); ok {
			p.Title = title
		} else {
			p.Title = "?"
		}
	}
	for _, p := range next.Comments {
		if !ok(p.ID, p.Change) {
			return errOrder
		}
	}
	for _, p := range next.Images {
		if !ok(p.ID, p.Change) {
			return errOrder
		}
	}
	return nil
}

// Apply takes over changes. What belongs to something that is gone goes too.
func (c *Copy) Apply(next api.BoardChanges) {
	boards, issues := map[string]bool{}, map[string]bool{}
	for _, b := range next.Boards {
		if delete(c.Boards, b.ID); b.Gone {
			boards[b.ID] = true
		} else {
			c.Boards[b.ID] = b
		}
	}
	for _, i := range next.Issues {
		if delete(c.Issues, i.ID); i.Deleted {
			issues[i.ID] = true
		} else {
			c.Issues[i.ID] = i
		}
	}
	if len(boards) > 0 {
		for id, i := range c.Issues {
			if boards[i.Board] {
				delete(c.Issues, id)
				issues[id] = true
			}
		}
	}
	if len(issues) > 0 {
		for id, p := range c.Comments {
			if issues[p.Issue] {
				delete(c.Comments, id)
			}
		}
		for id, p := range c.Images {
			if issues[p.Issue] {
				delete(c.Images, id)
			}
		}
	}
	for _, p := range next.Comments {
		c.Comments[p.ID] = p
	}
	for _, p := range next.Images {
		if delete(c.Images, p.ID); !p.Gone {
			c.Images[p.ID] = p
		}
	}
	c.Tag, c.Last = next.Tag, next.Last
}

// Key is how people call an issue, such as SHOP-12.
func (c *Copy) Key(i api.Issue) string { return Key(c.Boards[i.Board].Key, i.Number) }

// The kinds of a draft.
const (
	DraftText    = "text"    // the title and text of an issue
	DraftComment = "comment" // a new one
	DraftEdit    = "edit"    // another text for a comment
	DraftIssue   = "issue"   // a new one
)

// Draft is what somebody has written on this computer, and not sent yet.
type Draft struct {
	Kind string `json:"kind"`
	// On is an issue for DraftText and DraftComment, a comment for DraftEdit, and a board for DraftIssue.
	On string `json:"on"`
	// Tag and Base say what DraftText started from.
	Tag   string    `json:"tag"`
	Base  int64     `json:"base"`
	Title string    `json:"title"`
	Body  string    `json:"body"`
	Time  time.Time `json:"time"`
	// Issue has all of a DraftIssue, which uses neither Title nor Body.
	Issue *api.NewIssue `json:"issue,omitempty"`
	// Sent is the ID that it had when it was sent without an answer. The server can have it.
	Sent string `json:"sent,omitempty"`
}

// Text is all that can have images.
func (d Draft) Text() string {
	if d.Issue != nil {
		return d.Body + "\n" + d.Issue.Body
	}
	return d.Body
}

func DraftKind(s string) bool {
	return s == DraftText || s == DraftComment || s == DraftEdit || s == DraftIssue
}

// Name tells drafts apart.
func (d Draft) Name() string { return d.Kind + "-" + d.On }

// Store keeps copies, drafts, and images on this computer.
type Store interface {
	// Load returns an empty copy if there is none, or if it makes no sense: the server has everything.
	Load(Place) (Copy, error)
	// Write keeps changes after they were applied to a copy.
	Write(p Place, c *Copy, changes api.BoardChanges) error
	// SetAside keeps a copy as an old one, before another one takes its place.
	SetAside(Place) error
	// Old returns what was set aside, or an empty copy.
	Old(Place) (Copy, error)
	DropOld(Place) error

	Drafts(Place) (map[string]Draft, error) // by their names
	WriteDraft(Place, Draft) error
	RemoveDraft(p Place, name string) error

	// Waiting has the images that the server does not have yet, and Image also those that it has sent. Image returns nil if
	// there is none.
	Wait(p Place, id string, data []byte) error
	Waiting(p Place, id string) ([]byte, error)
	Arrived(p Place, id string) error
	// Tidy removes the images that have waited since before a time, unless somebody needs them.
	Tidy(p Place, before time.Time, needed func(id string) bool) error
	Image(p Place, id string) ([]byte, error)
	WriteImage(p Place, id string, data []byte) error
	RemoveImage(p Place, id string) error

	// Keep removes all of an account but these organizations, and Only all but these accounts.
	Keep(account string, orgs ...string) error
	Only(accounts ...string) error
	// Rename gives everything of an account to another one.
	Rename(from, to string) error
}

// Folders writes folders that the user has chosen.
type Folders interface {
	// Make makes a new folder in another one. It never uses one that exists.
	Make(in, name string) (Folder, error)
}

type Folder interface {
	Path() string
	Write(name string, body []byte) error
	Close() error
}

// Newer returns what is in an old copy but not in the one of now, or says something else there: issues and comments.
func Newer(old, now Copy) Copy {
	out := NewCopy()
	for id, i := range old.Issues {
		if n, ok := now.Issues[id]; !ok || n.Title != i.Title || n.Body != i.Body {
			out.Issues[id] = i
		}
	}
	for id, p := range old.Comments {
		if n, ok := now.Comments[id]; !p.Gone && (!ok || !n.Gone && n.Body != p.Body) {
			out.Comments[id] = p
			if i, ok := old.Issues[p.Issue]; ok {
				out.Issues[i.ID] = i // what it is about
			}
		}
	}
	for _, i := range out.Issues {
		if b, ok := old.Boards[i.Board]; ok {
			out.Boards[b.ID] = b
		}
	}
	return out
}

var named = regexp.MustCompile(`!\[([^\]\n]*)\]\(image:([A-Z2-7]{26})\)`)

// ImageName returns what a text calls an image.
func ImageName(text, id string) string {
	for _, m := range named.FindAllStringSubmatch(text, -1) {
		if name, ok := api.IssueTitle(m[1]); ok && m[2] == id {
			return name
		}
	}
	return "image"
}

// Changed returns how to make an issue that the server has into the one that the user has sent last.
func Changed(now api.Issue, next api.NewIssue, tag string) (c api.ChangeIssue, changed bool) {
	c.Tag = tag
	part := func(name, a, b string) {
		if a != b {
			c.Parts = append(c.Parts, api.IssuePart{Part: name, Old: a, New: b})
		}
	}
	points := func(p *int) string {
		if p == nil {
			return ""
		}
		return strconv.Itoa(*p)
	}
	part(api.PartKind, now.Kind, next.Kind)
	part(api.PartColumn, now.Column, next.Column)
	part(api.PartAssignee, now.Assignee, next.Assignee)
	part(api.PartPriority, now.Priority, cmp.Or(next.Priority, "medium"))
	part(api.PartPoints, points(now.Points), points(next.Points))
	part(api.PartEpic, now.Epic, next.Epic)
	part(api.PartDue, now.Due, next.Due)
	for _, l := range next.Labels {
		if !slices.Contains(now.Labels, l) {
			c.Add = append(c.Add, l)
		}
	}
	for _, l := range now.Labels {
		if !slices.Contains(next.Labels, l) {
			c.Remove = append(c.Remove, l)
		}
	}
	if now.Title != next.Title || now.Body != next.Body {
		c.Text = &api.IssueText{Base: now.Revision, Title: next.Title, Body: next.Body}
	}
	return c, len(c.Parts)+len(c.Add)+len(c.Remove) > 0 || c.Text != nil
}
