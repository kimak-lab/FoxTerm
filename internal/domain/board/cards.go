package board

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"foxterm/protocol/api"
)

func Key(board string, number int64) string { return board + "-" + strconv.FormatInt(number, 10) }

// DoneFor is how long an issue stays on a board after it was done. A search still finds it.
const DoneFor = 14 * 24 * time.Hour

// Card is an issue without its text.
type Card struct {
	ID           string    `json:"id"`
	Number       int64     `json:"number"`
	Kind         string    `json:"kind"`
	Title        string    `json:"title"`
	Column       string    `json:"column"`
	Assignee     string    `json:"assignee"`
	AssigneeName string    `json:"assigneeName"`
	Priority     string    `json:"priority"`
	Points       *int      `json:"points"`
	Epic         string    `json:"epic"`
	Labels       []string  `json:"labels"`
	Due          string    `json:"due"`
	Done         bool      `json:"done"`
	Comments     int       `json:"comments"`
	Images       int       `json:"images"`
	Change       int64     `json:"change"`
	Edited       time.Time `json:"edited"`
	// Draft says that the user has something here that was not sent.
	Draft bool `json:"draft"`
	// Inside is how many issues an epic has, and InsideDone how many of them are done.
	Inside     int `json:"inside"`
	InsideDone int `json:"insideDone"`
}

// before is the order of a board. It is the same on every computer.
func before(a, b api.Issue) int {
	return cmp.Or(cmp.Compare(a.Place, b.Place), strings.Compare(a.ID, b.ID))
}

// Cards returns the issues of a board in their order, and how many are left out because they were done before a time. Which
// may be nil, for all. Drafts has the issues with a draft.
func (c *Copy) Cards(board string, since time.Time, which func(api.Issue) bool, drafts map[string]bool) (out []Card, left int) {
	var list []api.Issue
	inside, done := map[string]int{}, map[string]int{}
	for _, i := range c.Issues {
		if i.Board != board {
			continue
		}
		if i.Epic != "" {
			if inside[i.Epic]++; !i.Done.IsZero() {
				done[i.Epic]++
			}
		}
		if which != nil && !which(i) {
			continue
		}
		if !i.Done.IsZero() && i.Done.Before(since) {
			left++
			continue
		}
		list = append(list, i)
	}
	comments, images := map[string]int{}, map[string]int{}
	for _, p := range c.Comments {
		if !p.Gone {
			comments[p.Issue]++
		}
	}
	for _, p := range c.Images {
		images[p.Issue]++
	}
	slices.SortFunc(list, before)
	columns := map[string]bool{}
	first := ""
	for n, k := range c.Boards[board].Columns {
		if columns[k.ID] = true; n == 0 {
			first = k.ID
		}
	}
	out = make([]Card, 0, len(list))
	for _, i := range list {
		// An issue never hides because of a server that makes no sense.
		if i.Kind != api.Epic && !columns[i.Column] {
			i.Column = first
		}
		if c.Issues[i.Epic].Kind != api.Epic {
			i.Epic = ""
		}
		out = append(out, Card{ID: i.ID, Number: i.Number, Kind: i.Kind, Title: i.Title, Column: i.Column, Assignee: i.Assignee, AssigneeName: i.AssigneeName,
			Priority: i.Priority, Points: i.Points, Epic: i.Epic, Labels: slices.Concat([]string{}, i.Labels), Due: i.Due, Done: !i.Done.IsZero(),
			Comments: comments[i.ID], Images: images[i.ID], Change: i.Change, Edited: i.Edited, Draft: drafts[i.ID], Inside: inside[i.ID], InsideDone: done[i.ID]})
	}
	return out, left
}

// CommentsOf returns the comments of an issue, the oldest first.
func (c *Copy) CommentsOf(issue string) []api.Comment {
	out := []api.Comment{}
	for _, p := range c.Comments {
		if p.Issue == issue {
			out = append(out, p)
		}
	}
	slices.SortFunc(out, func(a, b api.Comment) int { return cmp.Or(a.Time.Compare(b.Time), strings.Compare(a.ID, b.ID)) })
	return out
}

// ImagesOf returns the images of an issue and its comments.
func (c *Copy) ImagesOf(issue string) []api.Image {
	out := []api.Image{}
	for _, p := range c.Images {
		if p.Issue == issue {
			out = append(out, p)
		}
	}
	slices.SortFunc(out, func(a, b api.Image) int { return strings.Compare(a.ID, b.ID) })
	return out
}
