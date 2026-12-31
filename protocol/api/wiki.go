package api

import (
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// The wiki of an organization. Every member can read and change all of it. Whoever runs the server can read it too: it is
// not encrypted for the members alone. Nothing in it is ever run or loaded, see docs/wiki.md.
const (
	PathWiki          = "/v1/organizations/{org}/wiki"                               // GET WikiChanges, with ParamAfter
	PathWikiPages     = "/v1/organizations/{org}/wiki/pages"                         // POST NewWikiPages: WikiAdded
	PathWikiPage      = "/v1/organizations/{org}/wiki/pages/{id}"                    // PUT SaveWikiPage: WikiSaved. DELETE: into the trash
	PathWikiMove      = "/v1/organizations/{org}/wiki/pages/{id}/move"               // POST MoveWikiPage
	PathWikiRestore   = "/v1/organizations/{org}/wiki/pages/{id}/restore"            // POST: out of the trash
	PathWikiForever   = "/v1/organizations/{org}/wiki/pages/{id}/forever"            // DELETE: one in the trash, for Owners and Admins
	PathWikiRevisions = "/v1/organizations/{org}/wiki/pages/{id}/revisions"          // GET []WikiRevision, the newest first and without their text, with ParamBefore
	PathWikiRevision  = "/v1/organizations/{org}/wiki/pages/{id}/revisions/{number}" // GET WikiRevision. DELETE: its text, for Owners and Admins
	PathWikiTrash     = "/v1/organizations/{org}/wiki/trash"                         // GET []WikiTrashed
	PathWikiLog       = "/v1/organizations/{org}/wiki/log"                           // POST WikiEvent

	ParamAfter = "after" // only what has changed since this WikiPage.Change
)

const (
	MaxWikiTitle = 200       // characters
	MaxWikiBody  = 256 << 10 // bytes
	MaxWikiDepth = 8
	// MaxWikiPages is for one organization, with the trash.
	MaxWikiPages = 10_000
	// MaxWikiBatch is how many pages can be added at once, and MaxWikiRequest how many bytes a request with pages can have.
	MaxWikiBatch   = 100
	MaxWikiRequest = 2 << 20
	// WikiTrashDays is how long the trash keeps something.
	WikiTrashDays = 30
)

// WikiPage is a page as it is now. Of one that is in the trash or gone, it only has the ID, so that everybody forgets it.
type WikiPage struct {
	ID     string `json:"id"`
	Parent string `json:"parent,omitempty"` // empty at the top
	// Place orders the pages with the same parent.
	Place    float64 `json:"place"`
	Title    string  `json:"title"`
	Body     string  `json:"body"`
	Revision int64   `json:"revision"`
	// Change is higher after each change of anything in this wiki, and no two pages have the same one.
	Change int64     `json:"change"`
	Edited time.Time `json:"edited,omitzero"`
	Editor string    `json:"editor,omitempty"` // their name then
	// Agent is what has written it for them, such as claude, or empty.
	Agent   string `json:"agent,omitempty"`
	Deleted bool   `json:"deleted,omitempty"`
}

// WikiChanges are pages in the order of Change. With More, ask again after the last one.
type WikiChanges struct {
	// Tag is another one after the server was restored from a backup. Then nothing that somebody knows of the wiki is sure.
	Tag   string     `json:"tag"`
	Pages []WikiPage `json:"pages"`
	More  bool       `json:"more,omitempty"`
}

// NewWikiPages adds pages after the ones that there are, a parent before its children. The app chooses the IDs, with
// crypto/rand.Text, so that pages can link to each other. One whose ID is there already is left as it is, so that a request
// can be sent again.
type NewWikiPages struct {
	Pages []NewWikiPage `json:"pages"`
}

type NewWikiPage struct {
	ID     string `json:"id"`
	Parent string `json:"parent,omitempty"`
	Title  string `json:"title"`
	Body   string `json:"body"`
	Agent  string `json:"agent,omitempty"` // see SaveWikiPage
}

type WikiAdded struct {
	Added int `json:"added"`
}

// SaveWikiPage makes a new revision. It is refused with CodeStale if Base is not the newest one, or if the wiki has another
// tag: after a restore, the same number can be another revision.
type SaveWikiPage struct {
	Tag   string `json:"tag"`
	Base  int64  `json:"base"`
	Title string `json:"title"`
	Body  string `json:"body"`
	// Agent is what has written it, if the user has only agreed to it, see WikiAgent. It is what the app says: nobody can prove
	// that something was not written by an agent.
	Agent string `json:"agent,omitempty"`
}

type WikiSaved struct {
	Revision int64 `json:"revision"`
}

// MoveWikiPage puts a page before another one with the same parent, or behind all of them if Before is empty.
type MoveWikiPage struct {
	Parent string `json:"parent,omitempty"`
	Before string `json:"before,omitempty"`
}

type WikiRevision struct {
	Number int64     `json:"number"`
	Time   time.Time `json:"time"`
	Editor string    `json:"editor"`
	Agent  string    `json:"agent,omitempty"`
	Title  string    `json:"title"`
	Body   string    `json:"body,omitempty"`
	// Gone says that somebody has removed its title and text for good.
	Gone bool `json:"gone,omitempty"`
}

// WikiTrashed is a page that was deleted, with the pages below it.
type WikiTrashed struct {
	ID      string    `json:"id"`
	Title   string    `json:"title"`
	Below   int       `json:"below"`
	Deleted time.Time `json:"deleted"`
	By      string    `json:"by"`
}

// WikiEvent is what only the app knows: that somebody has copied the wiki into files, or has added files to it.
type WikiEvent struct {
	Event string `json:"event"` // WikiExport or WikiImport
	Pages int    `json:"pages"`
}

const (
	WikiExport = "wiki-export"
	WikiImport = "wiki-import"
)

// WikiID reports whether this can be the ID of a page: what crypto/rand.Text returns. An app uses it as the name of a file, so
// it must check what a server says.
func WikiID(id string) bool {
	return len(id) == 26 && strings.Trim(id, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") == ""
}

// WikiTitle makes one line of a title. ok is false if nothing is left, or too much.
func WikiTitle(s string) (title string, ok bool) {
	title = strings.Join(strings.FieldsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || !unicode.IsPrint(r) && !joins(r) }), " ")
	n := utf8.RuneCountInString(title)
	return title, utf8.ValidString(s) && strings.Trim(title, "\u200c\u200d ") != "" && n <= MaxWikiTitle
}

// WikiAgent reports whether something can be the name of an agent, such as claude.
func WikiAgent(s string) bool {
	return s != "" && len(s) <= 40 && !strings.ContainsFunc(s, func(r rune) bool { return r != '-' && (r < 'a' || r > 'z') && (r < '0' || r > '9') })
}

// joins says whether a character is needed to write some languages and emoji, although it cannot be seen.
func joins(r rune) bool { return r == '\u200c' || r == '\u200d' }

// WikiBody makes the ends of lines the same. ok is false if it is too long, or no text.
func WikiBody(s string) (body string, ok bool) {
	body = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	control := strings.ContainsFunc(body, func(r rune) bool { return r < ' ' && r != '\n' && r != '\t' || r == 0x7f })
	return body, utf8.ValidString(s) && !control && len(body) <= MaxWikiBody
}
