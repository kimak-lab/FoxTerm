package client

import (
	"context"
	"slices"
	"strings"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/domain/files"
	"foxterm/internal/domain/session"
	"foxterm/internal/usecase/sessions"
)

// Backend has the terminals and project files of one computer, for the app window. Agents never get one: over MCP, they
// reach the sessions.Manager of this computer, and other computers only through Agents.
type Backend interface {
	CreateProject(name, path string) (session.Project, error)
	RenameProject(id, name string) (session.Project, error)
	ChangeProjectFolder(id, path string) (session.Project, error)
	MoveProject(id, before string, pinned bool) error
	RemoveProject(id string) error
	Start(session.StartOptions) (session.Info, error)
	Open(id string) (session.Info, error)
	Remove(id string) error
	Attach(id string) (session.Attached, error)
	Detach(viewer string)
	Input(id, viewer, data, confirmID string) error
	Answer(id, confirmID string, a session.Answer) error
	Resize(id, viewer string, cols, rows int) (bool, error)
	TakeControl(id, viewer string) error
	AskControl(id, viewer string) error
	AnswerControl(id, viewer, request string, give bool) error
	ListFiles(ctx context.Context, projectID, path string) (files.Listing, error)
	ReadFile(ctx context.Context, projectID, path string, reveal bool) (files.File, error)
	FilesExist(ctx context.Context, projectID string, paths []string) ([]bool, error)
}

var (
	_ Backend = (*Client)(nil)
	_ Backend = local{}
)

// Terminals finds the computer that a project, a terminal, or a viewer belongs to.
type Terminals struct {
	local     local
	computers *Computers
	others    *OrgComputers // of other members of an organization, or nil
}

// NewTerminals uses f for the files of this computer.
func NewTerminals(m *sessions.Manager, w *sessions.Window, f files.Reader, c *Computers, others *OrgComputers) *Terminals {
	return &Terminals{local: local{m, w, f}, computers: c, others: others}
}

// Of returns the backend for an ID. The IDs of other computers start with the ID of the computer.
func (t *Terminals) Of(id string) (Backend, error) {
	computer, _, ok := strings.Cut(id, ":")
	if !ok {
		computer = ""
	}
	return t.On(computer)
}

// On returns the backend of a computer, or of this one if the ID is empty.
func (t *Terminals) On(computer string) (Backend, error) {
	if computer == "" {
		return t.local, nil
	}
	if t.others != nil && strings.HasPrefix(computer, orgPrefix) {
		return t.others.Get(computer)
	}
	c, err := t.computers.Get(computer)
	if err != nil {
		return nil, err // not c, which would be a Backend that is not nil
	}
	return c, nil
}

// Waiting counts the terminals that wait for the user: the ones on this computer, and the ones that
// agents have opened on others.
func (t *Terminals) Waiting() int {
	if t.local.Locked() != nil {
		return 0 // the user cannot answer
	}
	here := t.local.List()
	for _, s := range t.local.AgentShells() {
		here = append(here, s.Info)
	}
	return waiting(here, t.computers.List())
}

func waiting(local []session.Info, others []State) int {
	n := 0
	count := func(i session.Info) {
		if slices.Contains([]session.Status{session.Permission, session.Question, session.Confirm}, i.Status) {
			n++
		}
	}
	for _, i := range local {
		count(i)
	}
	for _, c := range others {
		if c.Status != Online {
			continue // this may have changed since, and the user cannot answer now
		}
		for _, p := range c.Projects {
			for _, i := range p.Terminals {
				if i.Origin != nil {
					count(i)
				}
			}
		}
	}
	return n
}

// local is this computer.
type local struct {
	*sessions.Manager
	*sessions.Window
	files files.Reader
}

// Input also takes back control of the size, which typing on another computer does not take. It is refused
// while another person has control of the terminal.
func (l local) Input(id, viewer, data, confirmID string) error {
	return l.InputFrom(id, session.Seat{}, viewer, data, confirmID)
}

func (l local) AskControl(id, viewer string) error { return l.Manager.AskControl(id, viewer) }

// AnswerControl answers as the owner in the app window.
func (l local) AnswerControl(id, _, request string, give bool) error {
	return l.Manager.AnswerControl(id, session.Seat{}, request, give)
}

// The files of this computer are read right away, so there is nothing to cancel.

func (l local) ListFiles(_ context.Context, projectID, path string) (files.Listing, error) {
	dir, err := l.ProjectFolder(projectID)
	if err != nil {
		return files.Listing{}, err
	}
	return l.files.List(dir, path)
}

func (l local) ReadFile(_ context.Context, projectID, path string, reveal bool) (files.File, error) {
	dir, err := l.ProjectFolder(projectID)
	if err != nil {
		return files.File{}, err
	}
	return l.files.Read(dir, path, reveal)
}

// FilesExist looks at the first api.MaxFilesExist paths, as another computer does.
func (l local) FilesExist(_ context.Context, projectID string, paths []string) ([]bool, error) {
	dir, err := l.ProjectFolder(projectID)
	if err != nil {
		return nil, err
	}
	out := make([]bool, len(paths))
	for i, path := range paths[:min(len(paths), api.MaxFilesExist)] {
		out[i] = l.files.IsFile(dir, path)
	}
	return out, nil
}
