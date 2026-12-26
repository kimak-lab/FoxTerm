package shared

import (
	"cmp"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"foxterm/internal/session"
)

// Comments are what people write to each other about a session or a quote of it. They are kept until they
// are deleted, or their project is removed. Comments belong to a project and the name of a terminal,
// because a terminal gets another ID each time it is opened. So closing a terminal keeps them, and a new
// terminal with that name in the project shows them. Like the drafts, they are untrusted text.

// The limits. They keep the file and each answer about one terminal small.
const (
	// MaxCommentRunes and MaxQuoteRunes are the length of a comment and of its quote, in code points.
	MaxCommentRunes = 4000
	MaxQuoteRunes   = 2000
	// maxPerPerson is how many comments of one person are kept, on all their devices together, and
	// maxPerTerminal how many of everyone on one terminal, also deleted ones that have replies.
	maxPerPerson   = 500
	maxPerTerminal = 200
	// maxTerminalBytes and maxCommentBytes limit the text and quotes of one terminal, and of all.
	maxTerminalBytes = 256 << 10
	maxCommentBytes  = 2 << 20
)

var (
	// ErrNoComment also means a thread that is not there.
	ErrNoComment   = errors.New("This comment has been deleted.")
	ErrNotYours    = errors.New("Only the writer of a comment, or the owner of the computer, can delete it.")
	ErrCommentSize = errors.New("A comment has 1 to 4,000 characters, and a quote at most 2,000.")

	errManyOfPerson   = fmt.Errorf("You have written %d comments that are kept on this computer. Delete some first.", maxPerPerson)
	errManyOfTerminal = errors.New("This terminal has too many comments. Delete some first.")
	errManyComments   = errors.New("There are too many comments on this computer. Delete some first.")
)

// Author is who has written a comment.
type Author struct {
	// Person is the same on every device of a person, and Name is empty for the owner of the computer.
	Person string `json:"person"`
	Name   string `json:"name,omitempty"`
	// Device and DeviceName are empty for the app window of the computer that keeps the comments.
	Device     string `json:"device,omitempty"`
	DeviceName string `json:"deviceName,omitempty"`
}

// Comment is one text of a thread.
type Comment struct {
	ID     string    `json:"id"`
	Author Author    `json:"author"`
	At     time.Time `json:"at"`
	Text   string    `json:"text"`
	// Deleted is set for a first comment that was deleted while it had replies. It has no text.
	Deleted bool `json:"deleted,omitempty"`
}

// Thread is a comment and its replies.
type Thread struct {
	ID string `json:"id"`
	// Quote is text of the terminal that the thread is about, or empty if it is about the session.
	Quote      string    `json:"quote,omitempty"`
	Resolved   bool      `json:"resolved,omitempty"`
	ResolvedBy *Author   `json:"resolvedBy,omitempty"`
	Comments   []Comment `json:"comments"`
}

// CommentKey says which session comments belong to.
type CommentKey struct {
	// Project is the ID of the project, and Terminal the name of the terminal.
	Project  string `json:"project"`
	Terminal string `json:"terminal"`
}

// Where returns the key of a terminal, or why its comments are not to be had. It is called while the
// comments are locked, so that a rename or removal cannot come in between.
type Where func() (CommentKey, error)

type commented struct {
	CommentKey
	Threads []Thread `json:"threads"`
	version uint64
}

type commentFile struct {
	Terminals []commented `json:"terminals"`
}

// Comments keeps the comments of one computer in a file that only the user can read.
type Comments struct {
	path string

	mu     sync.Mutex
	loaded bool
	list   []commented
	// version counts the changes, so that who shows the comments of a terminal knows when to read them again.
	version uint64
}

// OpenComments keeps comments in the file at path, which is read when it is needed first, and created with
// the first comment. With an empty path, they are only kept in memory.
func OpenComments(path string) *Comments { return &Comments{path: path} }

func (c *Comments) loadLocked() error {
	if c.loaded || c.path == "" {
		c.loaded = true
		return nil
	}
	body, err := os.ReadFile(c.path)
	if errors.Is(err, os.ErrNotExist) {
		c.loaded = true
		return nil
	} else if err != nil {
		// Nothing is written over a file that cannot be read.
		return fmt.Errorf("cannot read the comments: %w", err)
	}
	var file commentFile
	if err := json.Unmarshal(body, &file); err != nil {
		// A corrupt file is set aside, not overwritten, so that it can still be repaired.
		log.Printf("the comments are corrupt, moved to %s.corrupt: %v", c.path, err)
		if err := os.Rename(c.path, c.path+".corrupt"); err != nil {
			return err
		}
		c.loaded = true
		return nil
	}
	c.version++
	for i := range file.Terminals {
		file.Terminals[i].version = c.version
	}
	c.list, c.loaded = file.Terminals, true
	return nil
}

// changeLocked keeps a new list, only once it is on disk.
func (c *Comments) changeLocked(next []commented) error {
	if c.path != "" {
		body, err := json.Marshal(commentFile{Terminals: next})
		if err == nil {
			err = session.WriteFile(c.path, body)
		}
		if err != nil {
			return fmt.Errorf("cannot save the comments: %w", err)
		}
	}
	c.list = next
	return nil
}

// copyLocked returns a copy of the list in which the threads of key can be changed, and the index of key in
// it, which is added if it is not there.
func (c *Comments) copyLocked(key CommentKey) ([]commented, int) {
	next := slices.Clone(c.list)
	i := indexOf(next, key)
	if i < 0 {
		next = append(next, commented{CommentKey: key})
		i = len(next) - 1
	}
	next[i].Threads = cloneThreads(next[i].Threads)
	c.version++
	next[i].version = c.version
	return next, i
}

func indexOf(list []commented, key CommentKey) int {
	return slices.IndexFunc(list, func(e commented) bool { return e.CommentKey == key })
}

func cloneThreads(threads []Thread) []Thread {
	out := slices.Clone(threads)
	for i := range out {
		out[i].Comments = slices.Clone(out[i].Comments)
	}
	return out
}

// lookLocked loads the list, and returns the key of where and its index, or -1 without any comments.
func (c *Comments) lookLocked(where Where) (CommentKey, int, error) {
	if err := c.loadLocked(); err != nil {
		return CommentKey{}, -1, err
	}
	key, err := where()
	if err != nil {
		return key, -1, err
	}
	return key, indexOf(c.list, key), nil
}

// List returns the threads of a terminal, the oldest first.
func (c *Comments) List(where Where) ([]Thread, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, i, err := c.lookLocked(where)
	if err != nil || i < 0 {
		return []Thread{}, err
	}
	return cloneThreads(c.list[i].Threads), nil
}

// Count returns how many threads of a terminal are not resolved, and a number that changes with every
// change of its comments. The number is 0 if it has none.
func (c *Comments) Count(key CommentKey) (open int, version uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.loadLocked() != nil {
		return 0, 0
	}
	i := indexOf(c.list, key)
	if i < 0 {
		return 0, 0
	}
	for _, t := range c.list[i].Threads {
		if !t.Resolved {
			open++
		}
	}
	return open, c.list[i].version
}

// CheckComment returns a comment and its quote as they are kept, or ErrCommentSize. A quote of a reply is
// dropped.
func CheckComment(thread, quote, text string) (string, string, error) {
	text, quote = cleanComment(text), cleanQuote(quote)
	if thread != "" {
		quote = ""
	}
	if text == "" || utf8.RuneCountInString(text) > MaxCommentRunes || utf8.RuneCountInString(quote) > MaxQuoteRunes {
		return "", "", ErrCommentSize
	}
	return quote, text, nil
}

// Add starts a thread with a quote, which can be empty, or replies to the thread with the ID thread.
func (c *Comments) Add(where Where, thread, quote, text string, by Author) error {
	quote, text, err := CheckComment(thread, quote, text)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	key, _, err := c.lookLocked(where)
	if err != nil {
		return err
	}
	all, ofPerson, here, hereBytes := 0, 0, 0, 0
	for _, e := range c.list {
		for _, t := range e.Threads {
			size := len(t.Quote)
			for _, o := range t.Comments {
				size += len(o.Text)
				if !o.Deleted && o.Author.Person == by.Person {
					ofPerson++
				}
			}
			all += size
			if e.CommentKey == key {
				here += len(t.Comments)
				hereBytes += size
			}
		}
	}
	size := len(text) + len(quote)
	switch {
	case ofPerson >= maxPerPerson:
		return errManyOfPerson
	case here >= maxPerTerminal || hereBytes+size > maxTerminalBytes:
		return errManyOfTerminal
	case all+size > maxCommentBytes:
		return errManyComments
	}
	next, i := c.copyLocked(key)
	one := Comment{ID: rand.Text(), Author: by, At: time.Now().UTC().Truncate(time.Millisecond), Text: text}
	if thread == "" {
		next[i].Threads = append(next[i].Threads, Thread{ID: rand.Text(), Quote: quote, Comments: []Comment{one}})
	} else {
		j := slices.IndexFunc(next[i].Threads, func(t Thread) bool { return t.ID == thread })
		if j < 0 {
			return ErrNoComment
		}
		next[i].Threads[j].Comments = append(next[i].Threads[j].Comments, one)
	}
	return c.changeLocked(next)
}

// Resolve marks a thread as done, or takes that back. changed is false if it was so already.
func (c *Comments) Resolve(where Where, thread string, resolved bool, by Author) (changed bool, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	key, i, err := c.lookLocked(where)
	if err != nil {
		return false, err
	}
	if i < 0 {
		return false, ErrNoComment
	}
	j := slices.IndexFunc(c.list[i].Threads, func(t Thread) bool { return t.ID == thread })
	if j < 0 {
		return false, ErrNoComment
	}
	if c.list[i].Threads[j].Resolved == resolved {
		return false, nil
	}
	next, i := c.copyLocked(key)
	t := &next[i].Threads[j]
	t.Resolved, t.ResolvedBy = resolved, nil
	if resolved {
		t.ResolvedBy = &by
	}
	return true, c.changeLocked(next)
}

// Delete removes a comment. Only the person who has written it can, unless owner is set. A first comment
// with replies leaves its place, without its text and quote, so that nobody else loses theirs.
func (c *Comments) Delete(where Where, thread, comment string, by Author, owner bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	key, i, err := c.lookLocked(where)
	if err != nil {
		return err
	}
	if i < 0 {
		return ErrNoComment
	}
	j := slices.IndexFunc(c.list[i].Threads, func(t Thread) bool { return t.ID == thread })
	if j < 0 {
		return ErrNoComment
	}
	k := slices.IndexFunc(c.list[i].Threads[j].Comments, func(o Comment) bool { return o.ID == comment && !o.Deleted })
	if k < 0 {
		return ErrNoComment
	}
	if !owner && c.list[i].Threads[j].Comments[k].Author.Person != by.Person {
		return ErrNotYours
	}
	next, i := c.copyLocked(key)
	t := &next[i].Threads[j]
	if k == 0 {
		t.Comments[0].Text, t.Comments[0].Deleted, t.Quote = "", true, ""
	} else {
		t.Comments = slices.Delete(t.Comments, k, k+1)
	}
	if !slices.ContainsFunc(t.Comments, func(o Comment) bool { return !o.Deleted }) {
		next[i].Threads = slices.Delete(next[i].Threads, j, j+1)
	}
	if len(next[i].Threads) == 0 {
		next = slices.Delete(next, i, i+1)
	}
	return c.changeLocked(next)
}

// Rename follows a terminal that has another name now. If there are comments under that name already, of a
// terminal that was closed, they are shown together.
func (c *Comments) Rename(project, from, to string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.loadLocked(); err != nil {
		return err
	}
	if from == to || indexOf(c.list, CommentKey{project, from}) < 0 {
		return nil
	}
	next, i := c.copyLocked(CommentKey{project, to})
	j := indexOf(next, CommentKey{project, from})
	next[i].Threads = append(next[i].Threads, cloneThreads(next[j].Threads)...)
	slices.SortStableFunc(next[i].Threads, func(a, b Thread) int { return cmp.Compare(started(a), started(b)) })
	return c.changeLocked(slices.Delete(next, j, j+1))
}

func started(t Thread) int64 {
	if len(t.Comments) == 0 {
		return 0
	}
	return t.Comments[0].At.UnixMilli()
}

// RemoveProject deletes all comments of a project, and returns the names of the terminals that had some.
func (c *Comments) RemoveProject(project string) (terminals []string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.loadLocked(); err != nil {
		return nil, err
	}
	for _, e := range c.list {
		if e.Project == project {
			terminals = append(terminals, e.Terminal)
		}
	}
	if terminals == nil {
		return nil, nil
	}
	return terminals, c.changeLocked(slices.DeleteFunc(slices.Clone(c.list), func(e commented) bool { return e.Project == project }))
}

// cleanComment makes line ends the same, and removes blank lines around the text. What cannot be seen in
// it stays, and is marked where it is shown.
func cleanComment(s string) string {
	s = strings.ToValidUTF8(strings.ReplaceAll(s, "\r\n", "\n"), "\uFFFD")
	return strings.TrimSpace(s)
}

// cleanQuote is like cleanComment, but keeps the indentation of the first line.
func cleanQuote(s string) string {
	s = strings.ToValidUTF8(strings.ReplaceAll(s, "\r\n", "\n"), "\uFFFD")
	if strings.TrimSpace(s) == "" {
		return ""
	}
	return strings.Trim(s, "\n")
}
