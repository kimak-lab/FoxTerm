// Package wiki has the pages of an organization as this computer knows them. They come from other people, and from a server
// that can be broken: nothing here trusts that they make sense.
package wiki

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"foxterm/protocol/api"
)

// Place is one wiki.
type Place struct{ Account, Org string }

// Copy is what this computer has of a wiki. Pages never has one that was deleted.
type Copy struct {
	Tag  string // see api.WikiChanges
	Last int64  // the highest api.WikiPage.Change
	// Checked is when the server has last said that this is all.
	Checked time.Time
	Pages   map[string]api.WikiPage
}

// Version is what the server calls it in api.Versions.
func (c Copy) Version(last string) string { return c.Tag + "." + last }

// Draft is what somebody has written on this computer, and not saved yet. Tag and Base say what it started from.
type Draft struct {
	Page  string    `json:"page"`
	Tag   string    `json:"tag"`
	Base  int64     `json:"base"`
	Title string    `json:"title"`
	Body  string    `json:"body"`
	Time  time.Time `json:"time"`
}

// Store keeps copies and drafts on this computer.
type Store interface {
	// Load returns an empty copy if there is none, or if it makes no sense: the server has everything.
	Load(Place) (Copy, error)
	// Write keeps the pages that have changed, and removes the deleted ones. Of c, it only looks at the rest.
	Write(p Place, c Copy, changed []api.WikiPage) error
	// SetAside keeps a copy as an old one, before another one takes its place.
	SetAside(Place) error
	// Old returns what was set aside, or nothing.
	Old(Place) (map[string]api.WikiPage, error)
	DropOld(Place) error

	Drafts(Place) (map[string]Draft, error)
	WriteDraft(Place, Draft) error
	RemoveDraft(p Place, page string) error

	// Keep removes all of an account but these organizations, and Only all but these accounts.
	Keep(account string, orgs ...string) error
	Only(accounts ...string) error
	// Rename gives everything of an account to another one.
	Rename(from, to string) error
}

// Folders reads and writes folders that the user has chosen.
type Folders interface {
	// Read returns the Markdown files below a folder, and how many others there are. A file with a Problem has no body.
	Read(folder string) (files []File, others int, err error)
	// Write makes a new folder in another one, and returns where it is. It never writes into one that exists.
	Write(in, name string, files []File) (string, error)
}

// File is one of a folder. Path has slashes on every system.
type File struct {
	Path    string
	Body    string
	Problem Problem
}

// Problem is why a file is left out.
type Problem string

const (
	TooLarge Problem = "large"
	NoText   Problem = "text"
	TooDeep  Problem = "deep"
	BadName  Problem = "name"
	IsLink   Problem = "link"
	TooMany  Problem = "many"
)

// Entry is a page in the tree.
type Entry struct {
	api.WikiPage
	Depth int
}

// Tree returns all pages, each with those below it right behind it. One whose parent is not there is at the top, and so is one
// of a circle, so that no page is ever hidden.
func Tree(pages map[string]api.WikiPage) []Entry {
	below := map[string][]api.WikiPage{}
	for _, p := range pages {
		parent := p.Parent
		if _, ok := pages[parent]; !ok {
			parent = ""
		}
		p.Parent = parent
		below[parent] = append(below[parent], p)
	}
	for _, list := range below {
		slices.SortFunc(list, func(a, b api.WikiPage) int { return cmp.Or(cmp.Compare(a.Place, b.Place), strings.Compare(a.ID, b.ID)) })
	}
	out := make([]Entry, 0, len(pages))
	seen := map[string]bool{}
	var add func(p api.WikiPage, depth int)
	add = func(p api.WikiPage, depth int) {
		if seen[p.ID] {
			return
		}
		seen[p.ID] = true
		out = append(out, Entry{p, depth})
		for _, c := range below[p.ID] {
			add(c, depth+1)
		}
	}
	for _, p := range below[""] {
		add(p, 0)
	}
	if len(out) < len(pages) {
		var rest []string
		for id := range pages {
			if !seen[id] {
				rest = append(rest, id)
			}
		}
		slices.Sort(rest)
		for _, id := range rest {
			p := pages[id]
			p.Parent = ""
			add(p, 0)
		}
	}
	return out
}

// Above returns the titles of the pages above one, the top first.
func Above(pages map[string]api.WikiPage, id string) (titles []string) {
	at := pages[id].Parent
	for range api.MaxWikiDepth {
		p, ok := pages[at]
		if !ok {
			break
		}
		titles = append(titles, p.Title)
		at = p.Parent
	}
	slices.Reverse(titles)
	return titles
}

// Newer returns the pages of an old copy that are not in the one of now, or say something else there.
func Newer(old, now map[string]api.WikiPage) map[string]api.WikiPage {
	out := map[string]api.WikiPage{}
	for id, p := range old {
		if q, ok := now[id]; !ok || q.Title != p.Title || q.Body != p.Body {
			out[id] = p
		}
	}
	return out
}
