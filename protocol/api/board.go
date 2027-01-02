package api

import (
	"bytes"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// The boards of an organization, with issues. Every member can read all of them. Whoever runs the server can read them too,
// as with the wiki. An app chooses the IDs of all that it adds, with crypto/rand.Text, and something whose ID is there already
// is left as it is, so that a request can be sent again. See docs/board.md.
const (
	PathBoards       = "/v1/organizations/{org}/boards"                         // GET BoardChanges, with ParamAfter. POST NewBoard, for Owners and Admins
	PathBoard        = "/v1/organizations/{org}/boards/{id}"                    // PUT SaveBoard. DELETE: for good, with all issues. Both for Owners and Admins
	PathBoardLabels  = "/v1/organizations/{org}/boards/{id}/labels"             // POST BoardLabel
	PathBoardIssues  = "/v1/organizations/{org}/boards/{id}/issues"             // POST NewIssue: IssueAdded
	PathBoardMove    = "/v1/organizations/{org}/boards/{id}/move"               // POST MoveIssues
	PathBoardImages  = "/v1/organizations/{org}/boards/{id}/images"             // POST NewImage
	PathBoardTrash   = "/v1/organizations/{org}/boards/trash"                   // GET []IssueTrashed
	PathBoardLog     = "/v1/organizations/{org}/boards/log"                     // POST BoardEvent
	PathIssue        = "/v1/organizations/{org}/issues/{id}"                    // PATCH ChangeIssue: IssueSaved. DELETE: into the trash
	PathIssueRestore = "/v1/organizations/{org}/issues/{id}/restore"            // POST: out of the trash
	PathIssueForever = "/v1/organizations/{org}/issues/{id}/forever"            // DELETE: one in the trash, for Owners and Admins
	PathIssueEvents  = "/v1/organizations/{org}/issues/{id}/events"             // GET []IssueEvent, the newest first and without their text, with ParamBefore
	PathIssueEvent   = "/v1/organizations/{org}/issues/{id}/events/{number}"    // GET IssueEvent
	PathComments     = "/v1/organizations/{org}/issues/{id}/comments"           // POST NewComment
	PathComment      = "/v1/organizations/{org}/issues/{id}/comments/{comment}" // PUT SaveComment, for who has written it. DELETE: also for Owners and Admins
	PathImage        = "/v1/organizations/{org}/images/{id}"                    // GET ImageData. DELETE: for good, for Owners and Admins
)

const (
	MaxBoards        = 50     // in one organization
	MaxIssues        = 20_000 // in one organization, with the trash
	MinBoardColumns  = 2
	MaxBoardColumns  = 10
	MaxBoardLabels   = 100
	MaxColumnLimit   = 999
	MaxIssueLabels   = 10
	MaxBoardName     = 40        // characters, also of a column and a label
	MaxIssueBody     = 32 << 10  // bytes
	MaxComment       = 16 << 10  // bytes
	MaxComments      = 500       // of one issue
	MaxIssueImages   = 20        // of one issue, with those in its comments
	MaxImage         = 2_500_000 // bytes, so that an answer with it stays below 4 MB
	MaxImageSide     = 8192      // pixels
	MaxImagePixels   = 20_000_000
	MaxMoveIssues    = 100
	MaxIssueRequest  = 256 << 10 // bytes: JSON can make a text six times as large
	MaxImageRequest  = 3_500_000
	IssueTrashDays   = 30
	ImageUnusedHours = 24 // how long an image stays that no text has
)

// The kinds of a column. Reports only look at those, so a column can have any name.
const (
	ColumnTodo  = "todo"
	ColumnDoing = "doing"
	ColumnDone  = "done"
)

const (
	Epic  = "epic"
	Story = "story"
	Task  = "task"
	Bug   = "bug"
)

// Board is a board as it is now. Of one that is gone, it only has the ID.
type Board struct {
	ID      string        `json:"id"`
	Key     string        `json:"key"` // such as SHOP. It never changes: branches and commits have it
	Name    string        `json:"name"`
	Columns []BoardColumn `json:"columns"` // from left to right
	Labels  []BoardLabel  `json:"labels"`
	Change  int64         `json:"change"` // see BoardChanges
	Gone    bool          `json:"gone,omitempty"`
}

type BoardColumn struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"` // ColumnTodo, ColumnDoing, or ColumnDone
	// Limit is how many issues should be in it, or 0. More of them are only shown as too many.
	Limit int `json:"limit,omitempty"`
}

type BoardLabel struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"` // one of LabelColors
}

// LabelColors are the names of colors. The app says what they look like.
var LabelColors = []string{"gray", "red", "orange", "amber", "green", "teal", "blue", "violet", "pink"}

// Issue is an issue as it is now. Of one that is in the trash or gone, it only has the ID.
type Issue struct {
	ID     string `json:"id"`
	Board  string `json:"board,omitempty"`
	Number int64  `json:"number,omitempty"` // no two issues of a board ever have the same one
	Kind   string `json:"kind,omitempty"`   // Epic, Story, Task, or Bug
	Title  string `json:"title,omitempty"`
	Body   string `json:"body,omitempty"`
	Column string `json:"column,omitempty"` // empty for an epic
	// Assignee is the ID of a person, and AssigneeName their name when they got it: they may have left.
	Assignee     string   `json:"assignee,omitempty"`
	AssigneeName string   `json:"assigneeName,omitempty"`
	Priority     string   `json:"priority,omitempty"`
	Points       *int     `json:"points,omitempty"`
	Epic         string   `json:"epic,omitempty"` // the ID of an issue
	Labels       []string `json:"labels,omitempty"`
	Due          string   `json:"due,omitempty"` // as 2027-01-31
	Place        float64  `json:"place,omitempty"`
	// Revision is the number of the title and body.
	Revision int64     `json:"revision,omitempty"`
	Change   int64     `json:"change"` // see BoardChanges
	Created  time.Time `json:"created,omitzero"`
	Creator  string    `json:"creator,omitempty"`
	Edited   time.Time `json:"edited,omitzero"`
	Editor   string    `json:"editor,omitempty"`
	Agent    string    `json:"agent,omitempty"`
	// Done is since when it is in a column of the kind ColumnDone.
	Done    time.Time `json:"done,omitzero"`
	Deleted bool      `json:"deleted,omitempty"`
}

// Comment is one under an issue. Of one that was deleted, it says only that, and by whom.
type Comment struct {
	ID        string    `json:"id"`
	Issue     string    `json:"issue"`
	Time      time.Time `json:"time,omitzero"`
	Person    string    `json:"person,omitempty"`
	Author    string    `json:"author,omitempty"` // their name then
	Agent     string    `json:"agent,omitempty"`
	Body      string    `json:"body,omitempty"`
	Edited    time.Time `json:"edited,omitzero"`
	Change    int64     `json:"change"`
	Gone      bool      `json:"gone,omitempty"`
	DeletedBy string    `json:"deletedBy,omitempty"`
}

// Image is one in the text of an issue or a comment, as ![name](image:ID). ImageData has what it shows.
type Image struct {
	ID      string `json:"id"`
	Issue   string `json:"issue"`
	Comment string `json:"comment,omitempty"`
	Name    string `json:"name,omitempty"`
	Type    string `json:"type,omitempty"` // image/png or image/jpeg
	Size    int    `json:"size,omitempty"`
	Width   int    `json:"width,omitempty"`
	Height  int    `json:"height,omitempty"`
	Change  int64  `json:"change"`
	Gone    bool   `json:"gone,omitempty"`
}

type ImageData struct {
	Type string `json:"type"`
	Data []byte `json:"data"`
}

// BoardChanges is what has changed in all boards, in the order of Change, which is higher after each change of anything in
// them. With More, ask again after Last. Whoever hears that an issue or a board is gone forgets what belongs to it too.
type BoardChanges struct {
	// Tag is another one after the server was restored from a backup, as in WikiChanges.
	Tag      string    `json:"tag"`
	Boards   []Board   `json:"boards,omitempty"`
	Issues   []Issue   `json:"issues,omitempty"`
	Comments []Comment `json:"comments,omitempty"`
	Images   []Image   `json:"images,omitempty"`
	Last     int64     `json:"last"`
	More     bool      `json:"more,omitempty"`
}

type NewBoard struct {
	ID      string        `json:"id"`
	Key     string        `json:"key"`
	Name    string        `json:"name"`
	Columns []BoardColumn `json:"columns"`
}

// SaveBoard is refused with CodeStale if Base is not Board.Change. A column that is missing is removed, and its issues go into
// the one that Moves has for it. A label that is missing is taken from all issues.
type SaveBoard struct {
	Tag     string            `json:"tag"`
	Base    int64             `json:"base"`
	Name    string            `json:"name"`
	Columns []BoardColumn     `json:"columns"`
	Labels  []BoardLabel      `json:"labels"`
	Moves   map[string]string `json:"moves,omitempty"`
}

// NewIssue comes behind all others.
type NewIssue struct {
	ID       string   `json:"id"`
	Kind     string   `json:"kind"`
	Title    string   `json:"title"`
	Body     string   `json:"body,omitempty"`
	Column   string   `json:"column,omitempty"`
	Assignee string   `json:"assignee,omitempty"`
	Priority string   `json:"priority,omitempty"` // "" is medium
	Points   *int     `json:"points,omitempty"`
	Epic     string   `json:"epic,omitempty"`
	Labels   []string `json:"labels,omitempty"`
	Due      string   `json:"due,omitempty"`
	Agent    string   `json:"agent,omitempty"` // see SaveWikiPage
}

type IssueAdded struct {
	Number int64 `json:"number"`
}

// The parts of an issue in IssuePart. The value of PartPoints is a number. Any of them can be "", except for PartKind,
// PartColumn, and PartPriority.
const (
	PartKind     = "kind"
	PartColumn   = "column"
	PartAssignee = "assignee"
	PartPriority = "priority"
	PartPoints   = "points"
	PartEpic     = "epic"
	PartDue      = "due"

	// The rest is only in IssueEvent.
	PartCreated  = "created"
	PartText     = "text"
	PartLabel    = "label"
	PartDeleted  = "deleted"
	PartRestored = "restored"
)

// IssuePart changes one thing. It is refused with CodeStale if it is not Old anymore, unless it is New already. So two people
// who change different things never get in the way of each other.
type IssuePart struct {
	Part string `json:"part"`
	Old  string `json:"old"`
	New  string `json:"new"`
}

// IssueText is refused with CodeStale if Base is not Issue.Revision.
type IssueText struct {
	Base  int64  `json:"base"`
	Title string `json:"title"`
	Body  string `json:"body"`
}

// ChangeIssue changes all of it, or nothing.
type ChangeIssue struct {
	Tag    string      `json:"tag"`
	Parts  []IssuePart `json:"parts,omitempty"`
	Add    []string    `json:"add,omitempty"`    // labels
	Remove []string    `json:"remove,omitempty"` // labels
	Text   *IssueText  `json:"text,omitempty"`
	Agent  string      `json:"agent,omitempty"`
}

type IssueSaved struct {
	Revision int64 `json:"revision"`
}

// MoveIssues moves all of them, or nothing. Without To, they stay in their columns. They come before or after another issue, in
// the order that they have here. Without both, they keep their places.
type MoveIssues struct {
	Issues []MovedIssue `json:"issues"`
	To     string       `json:"to,omitempty"` // a column
	Before string       `json:"before,omitempty"`
	After  string       `json:"after,omitempty"`
	Agent  string       `json:"agent,omitempty"`
}

type MovedIssue struct {
	ID string `json:"id"`
	// From is the column that it was in, as Old in IssuePart.
	From string `json:"from,omitempty"`
}

type NewComment struct {
	ID    string `json:"id"`
	Body  string `json:"body"`
	Agent string `json:"agent,omitempty"`
}

type SaveComment struct {
	Body string `json:"body"`
}

// NewImage is sent before the text that has it. What no text has after ImageUnusedHours is removed.
type NewImage struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Data []byte `json:"data"`
}

// IssueEvent is one thing that somebody has changed. Old and New are for people: the name of a column, not its ID.
type IssueEvent struct {
	Number int64     `json:"number"`
	Time   time.Time `json:"time"`
	Person string    `json:"person"` // their name then
	Agent  string    `json:"agent,omitempty"`
	Part   string    `json:"part"`
	Old    string    `json:"old,omitempty"`
	New    string    `json:"new,omitempty"`
	// Revision, Title, and Body are what the text was after PartCreated or PartText.
	Revision int64  `json:"revision,omitempty"`
	Title    string `json:"title,omitempty"`
	Body     string `json:"body,omitempty"`
}

type IssueTrashed struct {
	ID      string    `json:"id"`
	Board   string    `json:"board"`
	Number  int64     `json:"number"`
	Title   string    `json:"title"`
	Deleted time.Time `json:"deleted"`
	By      string    `json:"by"`
}

// BoardEvent is what only the app knows: that somebody has copied a board into files.
type BoardEvent struct {
	Event  string `json:"event"` // BoardExport
	Issues int    `json:"issues"`
}

const BoardExport = "board-export"

// BoardID reports whether this can be the ID of anything in a board, as WikiID.
func BoardID(id string) bool { return WikiID(id) }

// BoardKey reports whether this can be the key of a board.
func BoardKey(key string) bool {
	return len(key) >= 2 && len(key) <= 6 && strings.Trim(key, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") == ""
}

// BoardName makes one line of the name of a board, a column, or a label, as WikiTitle.
func BoardName(s string) (name string, ok bool) {
	name, ok = WikiTitle(s)
	return name, ok && utf8.RuneCountInString(name) <= MaxBoardName
}

// IssueTitle is WikiTitle, and IssueBody and CommentBody are WikiBody with other limits. A comment says something.
func IssueTitle(s string) (title string, ok bool) { return WikiTitle(s) }

func IssueBody(s string) (body string, ok bool) {
	body, ok = WikiBody(s)
	return body, ok && len(body) <= MaxIssueBody
}

func CommentBody(s string) (body string, ok bool) {
	body, ok = WikiBody(s)
	body = strings.TrimSpace(body)
	return body, ok && body != "" && len(body) <= MaxComment
}

func IssueKind(s string) bool { return s == Epic || s == Story || s == Task || s == Bug }

func ColumnKind(s string) bool { return s == ColumnTodo || s == ColumnDoing || s == ColumnDone }

// Priorities begin with the most important one.
var Priorities = []string{"urgent", "high", "medium", "low"}

// Points are what an issue can have, besides none.
var Points = []int{0, 1, 2, 3, 5, 8, 13, 21}

func IssuePriority(s string) bool { return slices.Contains(Priorities, s) }

// IssueDue reports whether this is a day, as 2027-01-31.
func IssueDue(s string) bool {
	t, err := time.Parse(time.DateOnly, s)
	return err == nil && t.Year() >= 2000
}

// BoardColumns makes the names of columns right, and reports whether a board can have them.
func BoardColumns(list []BoardColumn) ([]BoardColumn, bool) {
	out := slices.Clone(list)
	kinds, ids := map[string]bool{}, map[string]bool{}
	for i := range out {
		c := &out[i]
		var ok bool
		if c.Name, ok = BoardName(c.Name); !ok || !BoardID(c.ID) || ids[c.ID] || !ColumnKind(c.Kind) || c.Limit < 0 || c.Limit > MaxColumnLimit {
			return nil, false
		}
		kinds[c.Kind], ids[c.ID] = true, true
	}
	return out, len(out) >= MinBoardColumns && len(out) <= MaxBoardColumns && kinds[ColumnTodo] && kinds[ColumnDone]
}

// BoardLabels does the same for labels.
func BoardLabels(list []BoardLabel) ([]BoardLabel, bool) {
	out := slices.Clone(list)
	ids := map[string]bool{}
	for i := range out {
		l := &out[i]
		var ok bool
		if l.Name, ok = BoardName(l.Name); !ok || !BoardID(l.ID) || ids[l.ID] || !slices.Contains(LabelColors, l.Color) {
			return nil, false
		}
		ids[l.ID] = true
	}
	return out, len(out) <= MaxBoardLabels
}

var imageLink = regexp.MustCompile(`\]\(image:([A-Z2-7]{26})\)`)

// ImagesIn returns the IDs of the images that a text has, each once.
func ImagesIn(text string) []string {
	out := []string{}
	for _, m := range imageLink.FindAllStringSubmatch(text, -1) {
		if !slices.Contains(out, m[1]) {
			out = append(out, m[1])
		}
	}
	return out
}

// CheckImage says what an image is from what is in it, whatever somebody calls it. ok is false if it is not a PNG or JPEG, or
// too large. It only reads how large it is, and not all of it.
func CheckImage(data []byte) (kind string, width, height int, ok bool) {
	if len(data) > MaxImage {
		return "", 0, 0, false
	}
	c, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || format != "png" && format != "jpeg" || c.Width < 1 || c.Height < 1 || c.Width > MaxImageSide || c.Height > MaxImageSide || c.Width*c.Height > MaxImagePixels {
		return "", 0, 0, false
	}
	return "image/" + format, c.Width, c.Height, true
}
