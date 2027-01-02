package board

import (
	"cmp"
	"slices"
	"strings"
	"unicode"

	"foxterm/protocol/api"
)

// Index finds issues by their words. It keeps all text in lower case, because making that for each search takes too long.
type Index struct {
	issues   map[string]text
	comments map[string]text // on is the issue
}

type text struct{ on, title, body string }

func fold(s string) string { return strings.Map(unicode.ToLower, strings.ToValidUTF8(s, "")) }

// NewIndex has everything of a copy.
func NewIndex(c Copy) *Index {
	x := &Index{issues: map[string]text{}, comments: map[string]text{}}
	for _, i := range c.Issues {
		x.issues[i.ID] = text{"", fold(i.Title), fold(i.Body)}
	}
	for _, p := range c.Comments {
		if !p.Gone {
			x.comments[p.ID] = text{p.Issue, "", fold(p.Body)}
		}
	}
	return x
}

// Update looks at what has changed. The copy has the changes already.
func (x *Index) Update(c Copy, next api.BoardChanges) {
	for _, i := range next.Issues {
		if delete(x.issues, i.ID); !i.Deleted {
			x.issues[i.ID] = text{"", fold(i.Title), fold(i.Body)}
		}
	}
	for _, p := range next.Comments {
		if delete(x.comments, p.ID); !p.Gone {
			x.comments[p.ID] = text{p.Issue, "", fold(p.Body)}
		}
	}
	if len(x.issues) > len(c.Issues) {
		for id := range x.issues {
			if _, ok := c.Issues[id]; !ok {
				delete(x.issues, id)
			}
		}
	}
	if len(x.comments) > len(c.Comments) {
		for id := range x.comments {
			if _, ok := c.Comments[id]; !ok {
				delete(x.comments, id)
			}
		}
	}
}

// Search returns the issues of a board that have all words of query, in the title, the text, or the comments. An issue that is
// called so, as SHOP-12 or 12, comes first, and then those with the words in the title.
func (x *Index) Search(c Copy, board, query string, most int) []string {
	words := strings.Fields(fold(query))
	if len(words) == 0 {
		return []string{}
	}
	// said has which of the words the comments of an issue have.
	said := map[string][]bool{}
	for _, p := range x.comments {
		if c.Issues[p.on].Board != board {
			continue
		}
		for n, w := range words {
			if strings.Contains(p.body, w) {
				if said[p.on] == nil {
					said[p.on] = make([]bool, len(words))
				}
				said[p.on][n] = true
			}
		}
	}
	whole := strings.Join(words, " ")
	type found struct {
		api.Issue
		rank int
	}
	var list []found
	for id, t := range x.issues {
		i := c.Issues[id]
		if i.Board != board {
			continue
		}
		key := strings.ToLower(c.Key(i))
		rank, all := 2, true
		for n, w := range words {
			switch {
			case strings.Contains(t.title, w):
			case strings.Contains(t.body, w) || said[id] != nil && said[id][n] || key == w:
				rank = 3
			default:
				all = false
			}
		}
		if _, number, _ := strings.Cut(key, "-"); whole == key || whole == number {
			rank, all = 0, true
		} else if t.title == whole {
			rank = 1
		}
		if all {
			list = append(list, found{i, rank})
		}
	}
	slices.SortFunc(list, func(a, b found) int { return cmp.Or(cmp.Compare(a.rank, b.rank), before(a.Issue, b.Issue)) })
	out := []string{}
	for _, f := range list[:min(len(list), most)] {
		out = append(out, f.ID)
	}
	return out
}
