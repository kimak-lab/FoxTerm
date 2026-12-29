package client

import (
	"cmp"
	"context"
	"errors"
	"slices"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/files"
	"foxterm/internal/domain/session"
)

// member is what the window can do with the terminals of somebody else, as far as the owner allows it. The other computer
// decides. That it is also looked at here keeps what the user types on this one, unless it is meant for the other.
type member struct{ viewOnly }

var (
	_ Backend = member{}
	_ Drafts  = memberDrafts{}
)

var errNotAllowed = errors.New("The owner has not given you full access to this project.")

// role returns the one in the project of a terminal, or in a project.
func (c *Client) role(id string) access.Role {
	id = c.own(id)
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, p := range c.projects {
		if p.ID == id || slices.ContainsFunc(p.Terminals, func(t session.Info) bool { return t.ID == id }) {
			return c.roles[p.ID]
		}
	}
	return ""
}

func (c *Client) rolesHere() map[string]access.Role {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := map[string]access.Role{}
	for _, p := range c.projects {
		out[c.prefix+p.ID] = c.roles[p.ID]
	}
	return out
}

func (m member) full(id string) error {
	if m.c.role(id) != access.Full {
		return errNotAllowed
	}
	return nil
}

func (m member) Start(o session.StartOptions) (session.Info, error) {
	if err := m.full(o.ProjectID); err != nil {
		return session.Info{}, err
	}
	return m.c.Start(o)
}

func (m member) Open(id string) (session.Info, error) {
	if err := m.full(id); err != nil {
		return session.Info{}, err
	}
	return m.c.Open(id)
}

func (m member) Remove(id string) error {
	if err := m.full(id); err != nil {
		return err
	}
	return m.c.Remove(id)
}

func (m member) Input(id, viewer, data, confirmID string) error {
	if err := m.full(id); err != nil {
		return err
	}
	return m.c.Input(id, viewer, data, confirmID)
}

func (m member) Answer(id, confirmID string, a session.Answer) error {
	if err := m.full(id); err != nil {
		return err
	}
	return m.c.Answer(id, confirmID, a)
}

func (m member) Resize(id, viewer string, cols, rows int) (bool, error) {
	if m.full(id) != nil {
		return false, nil // the window calls it by itself
	}
	return m.c.Resize(id, viewer, cols, rows)
}

func (m member) TakeControl(id, viewer string) error {
	if err := m.full(id); err != nil {
		return err
	}
	return m.c.TakeControl(id, viewer)
}

func (m member) AskControl(id, viewer string) error {
	if err := m.full(id); err != nil {
		return err
	}
	return m.c.AskControl(id, viewer)
}

func (m member) AnswerControl(id, viewer, request string, give bool) error {
	if err := m.full(id); err != nil {
		return err
	}
	return m.c.AnswerControl(id, viewer, request, give)
}

// Drafts has the shared drafts of another computer.
type Drafts interface {
	OpenDraft(api.DraftOpenArgs) (api.DraftState, error)
	PushDraft(api.DraftPushArgs) error
	SendDraft(api.DraftSendArgs) error
	AskDraft(api.DraftAskArgs) error
	CloseDraft(terminal string) error
}

// Drafts returns the ones of a computer, which each check whether the user may write there.
func (c *OrgComputers) Drafts(id string) (Drafts, error) {
	b, err := c.Get(id)
	if err != nil {
		return nil, err
	}
	return memberDrafts{b.(member).c}, nil
}

type memberDrafts struct{ c *Client }

var errNoProposals = errors.New("The owner lets you watch this project, but not write in its drafts.")

func (d memberDrafts) may(terminal string) error {
	if r := d.c.role(terminal); r != access.Proposer && r != access.Full {
		return errNoProposals
	}
	return nil
}

func (d memberDrafts) OpenDraft(a api.DraftOpenArgs) (api.DraftState, error) {
	if err := d.may(a.Terminal); err != nil {
		return api.DraftState{}, err
	}
	return d.c.OpenDraft(a)
}

func (d memberDrafts) PushDraft(a api.DraftPushArgs) error {
	if err := d.may(a.Terminal); err != nil {
		return err
	}
	return d.c.PushDraft(a)
}

func (d memberDrafts) AskDraft(a api.DraftAskArgs) error {
	if err := d.may(a.Terminal); err != nil {
		return err
	}
	return d.c.AskDraft(a)
}

func (d memberDrafts) SendDraft(a api.DraftSendArgs) error {
	if d.c.role(a.Terminal) != access.Full {
		return errNotAllowed
	}
	return d.c.SendDraft(a)
}

func (d memberDrafts) CloseDraft(terminal string) error { return d.c.CloseDraft(terminal) }

// Controls is the one of Computers.
func (c *OrgComputers) Controls() map[string][]api.Control {
	out := map[string][]api.Control{}
	for _, o := range c.all() {
		if o.client == nil {
			continue
		}
		if list := o.client.Controls(); len(list) > 0 {
			out[o.host.id()] = list
		}
	}
	return out
}

// named is cleanPerson, which gives the owner of somebody else's computer their name.
func (c *Client) named(p api.Person) api.Person {
	p = cleanPerson(p)
	if g := c.cfg.guest; g != nil && p.ID == api.OwnerID {
		p.Name = cmp.Or(g.host.Person, g.host.Name)
	}
	return p
}

// viewOnly is what everybody can do who may watch.
type viewOnly struct{ c *Client }

// ErrViewOnly is the answer to everything else.
var ErrViewOnly = errors.New("You cannot do this with what somebody else shares with you.")

func (v viewOnly) Attach(id string) (session.Attached, error) { return v.c.Attach(id) }
func (v viewOnly) Detach(viewer string)                       { v.c.Detach(viewer) }

func (viewOnly) CreateProject(string, string) (session.Project, error) {
	return session.Project{}, ErrViewOnly
}
func (viewOnly) RenameProject(string, string) (session.Project, error) {
	return session.Project{}, ErrViewOnly
}
func (viewOnly) ChangeProjectFolder(string, string) (session.Project, error) {
	return session.Project{}, ErrViewOnly
}
func (viewOnly) MoveProject(string, string, bool) error { return ErrViewOnly }
func (viewOnly) RemoveProject(string) error             { return ErrViewOnly }
func (viewOnly) ListFiles(context.Context, string, string) (files.Listing, error) {
	return files.Listing{}, ErrViewOnly
}
func (viewOnly) ReadFile(context.Context, string, string, bool) (files.File, error) {
	return files.File{}, ErrViewOnly
}
func (viewOnly) FilesExist(_ context.Context, _ string, paths []string) ([]bool, error) {
	return make([]bool, len(paths)), nil
}
