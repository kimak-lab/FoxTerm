package wiki

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"foxterm/protocol/api"
)

// Agent is who asks. The app finds out the project by itself, so that an agent cannot choose another
type Agent struct {
	Name    string // what the history of a page says, such as claude
	Project string // its ID
	Session string // the full name of the session in FoxTerm, or empty for an agent outside of it
	Bot     string // the name of the bot, or empty for an agent that is none
	// Key is the same for all that can have only one question at a time.
	Key string
	// Process is the MCP server that asks. Once that is gone, nobody waits for an answer.
	Process string
}

// State is how sure an answer for an agent is.
type State struct {
	Organization string `json:"organization"`
	// Silent says that the server does not answer, so that this is from Checked.
	Silent  bool      `json:"silent,omitempty"`
	Checked time.Time `json:"checked,omitzero"`
}

// Found is what an agent gets for a search. Without a query, it has Lines.
type Found struct {
	State
	All   int    `json:"all"` // pages in the wiki, or below the one that was asked for
	Lines []Line `json:"lines,omitempty"`
	Hits  []Hit  `json:"hits,omitempty"`
	More  bool   `json:"more,omitempty"` // there are more hits
}

// Text is a part of a page. Next is where the rest begins, or 0.
type Text struct {
	State
	ID       string    `json:"id"`
	Title    string    `json:"title"`
	Above    []string  `json:"above,omitempty"`
	Revision int64     `json:"revision"`
	Edited   time.Time `json:"edited"`
	Editor   string    `json:"editor"`
	Agent    string    `json:"agent,omitempty"`
	Text     string    `json:"text"`
	From     int       `json:"from,omitempty"`
	Next     int       `json:"next,omitempty"`
	Size     int       `json:"size"`
}

// Proposal is a page that an agent wants to add, or to change if it has Page. Then Revision is the one that it has read, and
// either Body or Edits say what is different.
type Proposal struct {
	Page     string  `json:"page,omitempty"`
	Revision int64   `json:"revision,omitempty"`
	Title    string  `json:"title,omitempty"`
	Parent   string  `json:"parent,omitempty"`
	Body     *string `json:"body,omitempty"`
	Edits    []Edit  `json:"edits,omitempty"`
}

// Outcome is what the user has decided. Without Saved and Declined, they have not yet.
type Outcome struct {
	Organization string `json:"organization"`
	Saved        bool   `json:"saved,omitempty"`
	Declined     bool   `json:"declined,omitempty"`
	Page         string `json:"page,omitempty"`
	Revision     int64  `json:"revision,omitempty"`
}

// Agents is all that an agent can do with a wiki. What they write, the user decides about.
type Agents interface {
	// Find searches, or lists the pages if query is empty. below is a page, or empty for all of the wiki.
	Find(a Agent, query, below string) (Found, error)
	// Read returns a page from a place in its text on.
	Read(a Agent, page string, from int) (Text, error)
	// Write asks the user about a change, and waits for a while until they have decided.
	Write(context.Context, Agent, Proposal) (Outcome, error)
	// Leave is for an MCP server that ends.
	Leave(process string)
}

// Line is a page in an Outline.
type Line struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Depth int    `json:"depth"`
	// Hidden is how many pages below this one the outline leaves out.
	Hidden int `json:"hidden,omitempty"`
}

// Outline returns the pages below one, or all if below is empty, and how many there are. If those are more than most, it leaves
// out the lowest levels, and of the first one what is still too much.
func Outline(pages map[string]api.WikiPage, below string, most int) (lines []Line, all int) {
	tree := Tree(pages)
	if below != "" {
		at := 0
		for at < len(tree) && tree[at].ID != below {
			at++
		}
		if at == len(tree) {
			return nil, 0
		}
		top := tree[at].Depth
		end := at + 1
		for end < len(tree) && tree[end].Depth > top {
			tree[end].Depth -= top + 1
			end++
		}
		tree = tree[at+1 : end]
	}
	var levels []int
	for _, e := range tree {
		for len(levels) <= e.Depth {
			levels = append(levels, 0)
		}
		levels[e.Depth]++
	}
	deepest, n := 0, 0
	for depth, count := range levels {
		if n += count; n > most {
			break
		}
		deepest = depth
	}
	for _, e := range tree {
		if e.Depth <= deepest {
			if len(lines) == most {
				break
			}
			lines = append(lines, Line{ID: e.ID, Title: e.Title, Depth: e.Depth})
		} else {
			lines[len(lines)-1].Hidden++ // the last one of the deepest level is above it
		}
	}
	return lines, len(tree)
}

// isBelow goes up no further than a page can be deep, because a server that is broken can send a circle.
func isBelow(pages map[string]api.WikiPage, id, above string) bool {
	for range api.MaxWikiDepth {
		id = pages[id].Parent
		if id == above {
			return true
		}
	}
	return false
}

// Part returns text from a place on, most bytes of it, and the place where the rest begins, or 0 if there is none. It ends with a
// whole line if it can.
func Part(text string, from, most int) (part string, next int) {
	from = max(0, min(from, len(text)))
	for from > 0 && from < len(text) && !utf8.RuneStart(text[from]) {
		from--
	}
	if len(text)-from <= most {
		return text[from:], 0
	}
	end := from + most
	for !utf8.RuneStart(text[end]) {
		end--
	}
	if line := strings.LastIndexByte(text[from:end], '\n'); line >= 0 {
		end = from + line + 1
	}
	return text[from:end], end
}

// Edit replaces a piece of the text of a page.
type Edit struct {
	Old string `json:"old"`
	New string `json:"new"`
}

// Apply does one edit after the other. Each has to say exactly which piece it means.
func Apply(text string, edits []Edit) (string, error) {
	lines := strings.NewReplacer("\r\n", "\n", "\r", "\n")
	for i, e := range edits {
		old := lines.Replace(e.Old)
		if old == "" {
			return "", fmt.Errorf("Edit %d has no old text.", i+1)
		}
		switch strings.Count(text, old) {
		case 0:
			return "", fmt.Errorf("The old text of edit %d is not in the page. Copy it exactly from wiki_read.", i+1)
		case 1:
			text = strings.Replace(text, old, lines.Replace(e.New), 1)
		default:
			return "", fmt.Errorf("The old text of edit %d is in the page more than once. Give more of what is around it.", i+1)
		}
	}
	if len(edits) == 0 {
		return "", errors.New("There is nothing to change.")
	}
	return text, nil
}

// AgentName makes the name of a program into what the history of a page says, such as claude for claude-code. It is empty if
// nothing is left of it.
func AgentName(program string) string {
	name := strings.ToLower(program)
	for _, known := range []string{"claude", "codex"} {
		if strings.Contains(name, known) {
			return known
		}
	}
	name = strings.Join(strings.FieldsFunc(name, func(r rune) bool { return (r < 'a' || r > 'z') && (r < '0' || r > '9') }), "-")
	return strings.TrimRight(name[:min(len(name), 40)], "-")
}
