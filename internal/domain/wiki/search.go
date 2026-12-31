package wiki

import (
	"cmp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"foxterm/protocol/api"
)

const (
	before  = 40 // bytes of the text before what was found
	snippet = 160
)

// Hit is a page that was found.
type Hit struct {
	ID    string   `json:"id"`
	Title string   `json:"title"`
	Above []string `json:"above"`
	Text  string   `json:"text"` // from around the first word
}

// Index finds pages by their words. It keeps all text in lower case, because making that for each search takes too long.
type Index struct {
	pages map[string]folded
}

type folded struct{ title, body string }

// fold makes lower case, and never changes how many bytes something has. So a place in the result is the same in the text.
func fold(s string) string {
	return strings.Map(func(r rune) rune {
		if l := unicode.ToLower(r); utf8.RuneLen(l) == utf8.RuneLen(r) {
			return l
		}
		return r
	}, s)
}

func (x *Index) Set(p api.WikiPage) {
	if x.pages == nil {
		x.pages = map[string]folded{}
	}
	x.pages[p.ID] = folded{fold(p.Title), fold(p.Body)}
}

func (x *Index) Remove(id string) { delete(x.pages, id) }

// Search returns the pages that have all words of query, in the title or the text. Those with them in the title come first.
// If below is not empty, it only looks at the pages below that one.
func (x *Index) Search(pages map[string]api.WikiPage, query, below string, most int) []Hit {
	words := strings.Fields(fold(strings.ToValidUTF8(query, "")))
	if len(words) == 0 {
		return []Hit{}
	}
	type found struct {
		id, title string
		rank, at  int
	}
	whole := strings.Join(words, " ")
	var list []found
	for id, p := range x.pages {
		if below != "" && !isBelow(pages, id, below) {
			continue
		}
		f := found{id: id, title: p.title, at: -1}
		inTitle, ok := 0, true
		for _, w := range words {
			if strings.Contains(p.title, w) {
				inTitle++
				continue
			}
			at := strings.Index(p.body, w)
			if at < 0 {
				ok = false
				break
			}
			if f.at < 0 {
				f.at = at
			}
		}
		if !ok {
			continue
		}
		switch {
		case p.title == whole:
			f.rank = 0
		case strings.HasPrefix(p.title, whole):
			f.rank = 1
		case inTitle == len(words):
			f.rank = 2
		case inTitle > 0:
			f.rank = 3
		default:
			f.rank = 4
		}
		list = append(list, f)
	}
	slices.SortFunc(list, func(a, b found) int {
		return cmp.Or(cmp.Compare(a.rank, b.rank), strings.Compare(a.title, b.title), strings.Compare(a.id, b.id))
	})
	out := []Hit{}
	for _, f := range list[:min(len(list), most)] {
		p := pages[f.id]
		if f.at < 0 {
			f.at = max(0, strings.Index(x.pages[f.id].body, words[0]))
		}
		out = append(out, Hit{ID: f.id, Title: p.Title, Above: slices.Concat([]string{}, Above(pages, f.id)), Text: around(p.Body, f.at)})
	}
	return out
}

// around returns one line of text from around a place.
func around(s string, at int) string {
	from := max(0, min(at, len(s))-before)
	to := min(len(s), from+snippet)
	for from > 0 && !utf8.RuneStart(s[from]) {
		from--
	}
	for to < len(s) && !utf8.RuneStart(s[to]) {
		to++
	}
	text := strings.Join(strings.Fields(s[from:to]), " ")
	if from > 0 {
		text = "…" + text
	}
	if to < len(s) {
		text += "…"
	}
	return text
}
