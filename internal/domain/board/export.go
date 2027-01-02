package board

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"foxterm/protocol/api"
)

// Exported is all of a board, for people and programs.
type Exported struct {
	Board  api.Board       `json:"board"`
	Issues []ExportedIssue `json:"issues"`
}

type ExportedIssue struct {
	Key     string `json:"key"`
	EpicKey string `json:"epicKey,omitempty"`
	Status  string `json:"status,omitempty"` // the name of the column
	api.Issue
	Comments []api.Comment   `json:"comments"`
	Images   []ExportedImage `json:"images"`
}

type ExportedImage struct {
	api.Image
	File string `json:"file"`
}

// Export returns a board in the order that it has.
func (c *Copy) Export(board string) Exported {
	out := Exported{Board: c.Boards[board], Issues: []ExportedIssue{}}
	columns := map[string]string{}
	for _, k := range out.Board.Columns {
		columns[k.ID] = k.Name
	}
	var list []api.Issue
	comments, images := map[string][]api.Comment{}, map[string][]api.Image{}
	for _, i := range c.Issues {
		if i.Board == board {
			list = append(list, i)
			comments[i.ID], images[i.ID] = []api.Comment{}, []api.Image{}
		}
	}
	for _, p := range c.Comments {
		if l, ok := comments[p.Issue]; ok {
			comments[p.Issue] = append(l, p)
		}
	}
	for _, p := range c.Images {
		if l, ok := images[p.Issue]; ok {
			images[p.Issue] = append(l, p)
		}
	}
	slices.SortFunc(list, before)
	for _, i := range list {
		e := ExportedIssue{Key: c.Key(i), Status: columns[i.Column], Issue: i, Comments: comments[i.ID], Images: []ExportedImage{}}
		if p, ok := c.Issues[i.Epic]; ok && i.Epic != "" {
			e.EpicKey = c.Key(p)
		}
		slices.SortFunc(e.Comments, func(a, b api.Comment) int { return a.Time.Compare(b.Time) })
		for _, p := range images[i.ID] {
			e.Images = append(e.Images, ExportedImage{p, ImageFile(p)})
		}
		slices.SortFunc(e.Images, func(a, b ExportedImage) int { return strings.Compare(a.ID, b.ID) })
		out.Issues = append(out.Issues, e)
	}
	return out
}

// ImageFile is where an image is in the folder of an export.
func ImageFile(p api.Image) string {
	if p.Type == "image/png" {
		return "images/" + p.ID + ".png"
	}
	return "images/" + p.ID + ".jpg"
}

func (e Exported) JSON() ([]byte, error) {
	var b bytes.Buffer
	x := json.NewEncoder(&b)
	x.SetEscapeHTML(false)
	x.SetIndent("", "  ")
	err := x.Encode(e)
	return b.Bytes(), err
}

// cell keeps a spreadsheet from taking what somebody has written for a formula.
func cell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

// CSV has one line for each issue, in UTF-8 with the mark that Excel needs to see that.
func (e Exported) CSV() []byte {
	labels := map[string]string{}
	for _, l := range e.Board.Labels {
		labels[l.ID] = l.Name
	}
	b := bytes.NewBufferString("\ufeff")
	w := csv.NewWriter(b)
	// It writes to memory, so none of this can fail.
	_ = w.Write([]string{"Key", "Type", "Title", "Status", "Assignee", "Priority", "Points", "Epic", "Labels", "Due", "Created", "Creator", "Done", "Comments", "Description"})
	for _, i := range e.Issues {
		points, names, done, said := "", []string{}, "", 0
		if i.Points != nil {
			points = strconv.Itoa(*i.Points)
		}
		for _, l := range i.Labels {
			if n := labels[l]; n != "" {
				names = append(names, n)
			}
		}
		if !i.Done.IsZero() {
			done = i.Done.Format(time.RFC3339)
		}
		for _, p := range i.Comments {
			if !p.Gone {
				said++
			}
		}
		line := []string{i.Key, i.Kind, i.Title, i.Status, i.AssigneeName, i.Priority, points, i.EpicKey, strings.Join(names, ", "), i.Due, i.Created.Format(time.RFC3339), i.Creator, done, strconv.Itoa(said), i.Body}
		for n := range line {
			line[n] = cell(line[n])
		}
		_ = w.Write(line)
	}
	w.Flush()
	return b.Bytes()
}
