// Package comments keeps what people write to each other about a session, see shared.Comment.
package comments

import (
	"cmp"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"slices"
	"sync"
	"time"

	"foxterm/internal/domain/shared"
	"foxterm/internal/domain/store"
)

const (
	// maxPerPerson is how many comments of one person are kept, on all their devices together, and
	// maxPerTerminal how many of everyone on one terminal, also deleted ones that have replies.
	maxPerPerson   = 500
	maxPerTerminal = 200
	// maxTerminalBytes and maxCommentBytes limit the text and quotes of one terminal, and of all.
	maxTerminalBytes = 256 << 10
	maxCommentBytes  = 2 << 20
)

var (
	errManyOfPerson   = fmt.Errorf("You have written %d comments that are kept on this computer. Delete some first.", maxPerPerson)
	errManyOfTerminal = errors.New("This terminal has too many comments. Delete some first.")
	errManyComments   = errors.New("There are too many comments on this computer. Delete some first.")
)

type commented struct {
	shared.CommentKey
	Threads []shared.Thread `json:"threads"`
	version uint64
}

type commentFile struct {
	Terminals []commented `json:"terminals"`
}

// Store keeps the comments of one computer.
type Store struct {
	file store.File

	mu     sync.Mutex
	loaded bool
	list   []commented
	// version counts the changes, so that who shows the comments of a terminal knows when to read them again.
	version uint64
}

// Open keeps comments in a file, which is read when it is needed first, and created with the first comment.
// Without a file, they are only kept in memory.
func Open(file store.File) *Store { return &Store{file: file} }

func (c *Store) loadLocked() error {
	if c.loaded || c.file == nil {
		c.loaded = true
		return nil
	}
	body, err := c.file.Read()
	if errors.Is(err, fs.ErrNotExist) {
		c.loaded = true
		return nil
	} else if err != nil {
		// Nothing is written over a file that cannot be read.
		return fmt.Errorf("cannot read the comments: %w", err)
	}
	var file commentFile
	if err := json.Unmarshal(body, &file); err != nil {
		// A corrupt file is set aside, not overwritten, so that it can still be repaired.
		moved, failed := c.file.SetAside()
		log.Printf("the comments are corrupt, moved to %s: %v", moved, err)
		if failed != nil {
			return failed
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
func (c *Store) changeLocked(next []commented) error {
	if c.file != nil {
		body, err := json.Marshal(commentFile{Terminals: next})
		if err == nil {
			err = c.file.Write(body)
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
func (c *Store) copyLocked(key shared.CommentKey) ([]commented, int) {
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

func indexOf(list []commented, key shared.CommentKey) int {
	return slices.IndexFunc(list, func(e commented) bool { return e.CommentKey == key })
}

func cloneThreads(threads []shared.Thread) []shared.Thread {
	out := slices.Clone(threads)
	for i := range out {
		out[i].Comments = slices.Clone(out[i].Comments)
	}
	return out
}

// lookLocked loads the list, and returns the key of where and its index, or -1 without any comments.
func (c *Store) lookLocked(where shared.Where) (shared.CommentKey, int, error) {
	if err := c.loadLocked(); err != nil {
		return shared.CommentKey{}, -1, err
	}
	key, err := where()
	if err != nil {
		return key, -1, err
	}
	return key, indexOf(c.list, key), nil
}

// List returns the threads of a terminal, the oldest first.
func (c *Store) List(where shared.Where) ([]shared.Thread, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, i, err := c.lookLocked(where)
	if err != nil || i < 0 {
		return []shared.Thread{}, err
	}
	return cloneThreads(c.list[i].Threads), nil
}

// Count returns how many threads of a terminal are not resolved, and a number that changes with every
// change of its comments. The number is 0 if it has none.
func (c *Store) Count(key shared.CommentKey) (open int, version uint64) {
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

// Add starts a thread with a quote, which can be empty, or replies to the thread with the ID thread.
func (c *Store) Add(where shared.Where, thread, quote, text string, by shared.Author) error {
	quote, text, err := shared.CheckComment(thread, quote, text)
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
	one := shared.Comment{ID: rand.Text(), Author: by, At: time.Now().UTC().Truncate(time.Millisecond), Text: text}
	if thread == "" {
		next[i].Threads = append(next[i].Threads, shared.Thread{ID: rand.Text(), Quote: quote, Comments: []shared.Comment{one}})
	} else {
		j := slices.IndexFunc(next[i].Threads, func(t shared.Thread) bool { return t.ID == thread })
		if j < 0 {
			return shared.ErrNoComment
		}
		next[i].Threads[j].Comments = append(next[i].Threads[j].Comments, one)
	}
	return c.changeLocked(next)
}

// Resolve marks a thread as done, or takes that back. changed is false if it was so already.
func (c *Store) Resolve(where shared.Where, thread string, resolved bool, by shared.Author) (changed bool, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	key, i, err := c.lookLocked(where)
	if err != nil {
		return false, err
	}
	if i < 0 {
		return false, shared.ErrNoComment
	}
	j := slices.IndexFunc(c.list[i].Threads, func(t shared.Thread) bool { return t.ID == thread })
	if j < 0 {
		return false, shared.ErrNoComment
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
func (c *Store) Delete(where shared.Where, thread, comment string, by shared.Author, owner bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	key, i, err := c.lookLocked(where)
	if err != nil {
		return err
	}
	if i < 0 {
		return shared.ErrNoComment
	}
	j := slices.IndexFunc(c.list[i].Threads, func(t shared.Thread) bool { return t.ID == thread })
	if j < 0 {
		return shared.ErrNoComment
	}
	k := slices.IndexFunc(c.list[i].Threads[j].Comments, func(o shared.Comment) bool { return o.ID == comment && !o.Deleted })
	if k < 0 {
		return shared.ErrNoComment
	}
	if !owner && c.list[i].Threads[j].Comments[k].Author.Person != by.Person {
		return shared.ErrNotYours
	}
	next, i := c.copyLocked(key)
	t := &next[i].Threads[j]
	if k == 0 {
		t.Comments[0].Text, t.Comments[0].Deleted, t.Quote = "", true, ""
	} else {
		t.Comments = slices.Delete(t.Comments, k, k+1)
	}
	if !slices.ContainsFunc(t.Comments, func(o shared.Comment) bool { return !o.Deleted }) {
		next[i].Threads = slices.Delete(next[i].Threads, j, j+1)
	}
	if len(next[i].Threads) == 0 {
		next = slices.Delete(next, i, i+1)
	}
	return c.changeLocked(next)
}

// Rename follows a terminal that has another name now. If there are comments under that name already, of a
// terminal that was closed, they are shown together.
func (c *Store) Rename(project, from, to string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.loadLocked(); err != nil {
		return err
	}
	if from == to || indexOf(c.list, shared.CommentKey{Project: project, Terminal: from}) < 0 {
		return nil
	}
	next, i := c.copyLocked(shared.CommentKey{Project: project, Terminal: to})
	j := indexOf(next, shared.CommentKey{Project: project, Terminal: from})
	next[i].Threads = append(next[i].Threads, cloneThreads(next[j].Threads)...)
	slices.SortStableFunc(next[i].Threads, func(a, b shared.Thread) int { return cmp.Compare(started(a), started(b)) })
	return c.changeLocked(slices.Delete(next, j, j+1))
}

func started(t shared.Thread) int64 {
	if len(t.Comments) == 0 {
		return 0
	}
	return t.Comments[0].At.UnixMilli()
}

// RemoveProject deletes all comments of a project, and returns the names of the terminals that had some.
func (c *Store) RemoveProject(project string) (terminals []string, err error) {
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
