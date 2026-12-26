package client

import (
	"errors"
	"slices"
	"strings"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/shared"
)

// The host keeps the comments on its sessions. Here, what the app window sends is passed on, and what the
// host says is made safe to show. Agents have no way to any of it.

const (
	// maxCommented is more than a host has terminals, and maxThreads and maxReplies more than it keeps on
	// one of them.
	maxCommented = 1024
	maxThreads   = 1000
	maxReplies   = 1000
)

var errNoComments = errors.New("FoxTerm on the other computer is too old for comments.")

// commenting returns an error unless the host keeps comments.
func (c *Client) commenting() error {
	l, err := c.online()
	if err != nil {
		return err
	}
	if !slices.Contains(l.features, api.FeatureComments) {
		return errNoComments
	}
	return nil
}

// Comments returns the comments of a terminal of the host.
func (c *Client) Comments(terminal string) (api.CommentThreads, error) {
	out := api.CommentThreads{}
	if err := c.commenting(); err != nil {
		return out, err
	}
	if err := c.call(api.CommentList, api.OfTerminal{Terminal: c.own(terminal)}, &out); err != nil {
		return api.CommentThreads{}, err
	}
	return cleanThreads(out), nil
}

// AddComment starts a thread on a terminal of the host, or replies to one.
func (c *Client) AddComment(a api.CommentAddArgs) error {
	// The host would end the connection.
	quote, text, err := shared.CheckComment(a.Thread, a.Quote, a.Text)
	if err != nil {
		return err
	}
	if err := c.commenting(); err != nil {
		return err
	}
	a.Terminal, a.Quote, a.Text = c.own(a.Terminal), quote, text
	return c.call(api.CommentAdd, a, nil)
}

// ResolveComment marks a thread as done, or takes that back.
func (c *Client) ResolveComment(a api.CommentResolveArgs) error {
	if err := c.commenting(); err != nil {
		return err
	}
	a.Terminal = c.own(a.Terminal)
	return c.call(api.CommentResolve, a, nil)
}

// DeleteComment removes a comment.
func (c *Client) DeleteComment(a api.CommentDeleteArgs) error {
	if err := c.commenting(); err != nil {
		return err
	}
	a.Terminal = c.own(a.Terminal)
	return c.call(api.CommentDelete, a, nil)
}

// CommentCounts returns the terminals of the host that have comments. ok is false while there is no
// connection, before the host has said, and for a host without comments.
func (c *Client) CommentCounts() (list []api.CommentCount, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.comments == nil {
		return nil, false
	}
	list = slices.Clone(c.comments)
	for i := range list {
		list[i].Terminal = c.prefix + list[i].Terminal
	}
	return list, true
}

func (c *Client) setComments(list []api.CommentCount) {
	c.mu.Lock()
	changed := c.comments != nil || list != nil
	c.comments = list
	c.mu.Unlock()
	if changed && c.cfg.OnComments != nil {
		c.cfg.OnComments()
	}
}

// cleanComments makes the counts of another computer safe to show. It is never nil.
func cleanComments(list []api.CommentCount) []api.CommentCount {
	out := []api.CommentCount{}
	for _, n := range list[:min(len(list), maxCommented)] {
		n.Terminal = access.CleanName(n.Terminal)
		n.Open = min(max(n.Open, 0), maxThreads)
		if n.Terminal != "" && n.Version != 0 {
			out = append(out, n)
		}
	}
	return out
}

// cleanThreads limits what another computer says, and makes the names safe to show. The texts and quotes
// stay as they are, apart from their length: the window shows them as text, and marks what cannot be seen.
func cleanThreads(t api.CommentThreads) api.CommentThreads {
	// Also the IDs: the window only gives them back.
	writer := func(w *api.CommentWriter) {
		w.Person, w.Device = cleanPerson(w.Person), access.CleanName(w.Device)
	}
	short := func(s string, max int) string {
		if len(s) <= max {
			return s
		}
		runes := []rune(s)
		return string(runes[:min(len(runes), max)])
	}
	t.Threads = t.Threads[:min(len(t.Threads), maxThreads)]
	out := api.CommentThreads{Threads: []api.CommentThread{}}
	for _, one := range t.Threads {
		one.ID = access.CleanName(one.ID)
		one.Quote = short(strings.ToValidUTF8(one.Quote, ""), shared.MaxQuoteRunes)
		if one.ResolvedBy != nil {
			writer(one.ResolvedBy)
		}
		one.Comments = one.Comments[:min(len(one.Comments), maxReplies)]
		if one.Comments == nil {
			one.Comments = []api.Comment{}
		}
		for i := range one.Comments {
			c := &one.Comments[i]
			c.ID, c.Text = access.CleanName(c.ID), short(c.Text, shared.MaxCommentRunes)
			writer(&c.Author)
		}
		out.Threads = append(out.Threads, one)
	}
	return out
}

// CommentCounts returns the terminals that have comments of each computer that keeps them, by its ID.
func (c *Computers) CommentCounts() map[string][]api.CommentCount {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := map[string][]api.CommentCount{}
	for id, one := range c.clients {
		if list, ok := one.CommentCounts(); ok {
			out[id] = list
		}
	}
	return out
}
