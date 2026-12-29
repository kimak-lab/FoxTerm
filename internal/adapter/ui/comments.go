package ui

import (
	"strings"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/client"
)

// Comments on sessions are kept by the computer that runs them. These are only for the app window: agents
// have no way to them.

// CommentCounts returns the terminals that have comments, by computer: "" for this one. A computer is only
// in it if it keeps comments and is connected. The "comments" event has the same after every change.
func (s *SessionService) CommentCounts() map[string][]api.CommentCount {
	return s.presence.commentCounts()
}

// Comments returns the comments of a terminal of this computer or another one.
func (s *SessionService) Comments(terminal string) (api.CommentThreads, error) {
	c, err := s.commentComputer(terminal)
	if err != nil {
		return api.CommentThreads{}, err
	}
	if c == nil {
		return s.presence.host.Comments(terminal)
	}
	return c.Comments(terminal)
}

// AddComment starts a thread on a terminal, or replies to one. Nothing of it is typed into the terminal.
func (s *SessionService) AddComment(a api.CommentAddArgs) error {
	c, err := s.commentComputer(a.Terminal)
	if err != nil {
		return err
	}
	if c == nil {
		return s.presence.host.AddComment(a)
	}
	return c.AddComment(a)
}

// ResolveComment marks a thread as done, or takes that back.
func (s *SessionService) ResolveComment(a api.CommentResolveArgs) error {
	c, err := s.commentComputer(a.Terminal)
	if err != nil {
		return err
	}
	if c == nil {
		return s.presence.host.ResolveComment(a)
	}
	return c.ResolveComment(a)
}

// DeleteComment removes a comment.
func (s *SessionService) DeleteComment(a api.CommentDeleteArgs) error {
	c, err := s.commentComputer(a.Terminal)
	if err != nil {
		return err
	}
	if c == nil {
		return s.presence.host.DeleteComment(a)
	}
	return c.DeleteComment(a)
}

// commentComputer returns the computer of a terminal, or nil if it is this one.
func (s *SessionService) commentComputer(terminal string) (*client.Client, error) {
	computer, _, ok := strings.Cut(terminal, ":")
	if !ok {
		return nil, nil
	}
	return s.presence.computers.Get(computer) // not one of somebody else
}

func (p *presence) commentCounts() map[string][]api.CommentCount {
	out := p.computers.CommentCounts()
	out[""] = p.host.CommentCounts()
	return out
}
