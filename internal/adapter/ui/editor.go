package ui

import (
	"context"
	"errors"
	"slices"
	"strings"

	"foxterm/internal/adapter/remote/client"
	"foxterm/internal/domain/editor"
	"foxterm/internal/domain/session"
)

// Editors is what the app needs of the editors on this computer.
type Editors interface {
	// Find returns all editors that the app knows. chosen are the programs that the user has chosen, and none is
	// taken from the folders to avoid.
	Find(chosen map[editor.ID]string, avoid ...string) []editor.Editor
	Open(e editor.Editor, args []string) error
	// Locate returns the whole path of a file or folder in the folder dir, if the files panel could show it.
	Locate(dir, path string, folder bool) (string, error)
}

// EditorService opens projects in the editors of the user. It is only for the window: it runs programs, so nothing
// that agents or other computers reach may call it. For a project of another computer, the editor connects through
// package editorgate.
type EditorService struct {
	editors Editors
	// folder returns the folder of a project of this computer, if it still exists.
	folder func(projectID string) (string, error)
	// avoid returns the folders of all projects of this computer.
	avoid    func() []string
	computer func(id string) (client.State, error)
	// check asks another computer whether it lets editors in, and allow lets one connection of an editor to it pass.
	check func(ctx context.Context, id string) error
	allow func(id string, e editor.ID) (undo func(), err error)
	// chosen are the programs in the settings, and used is told which editor was opened for which computer.
	chosen func() map[editor.ID]string
	used   func(computer string, id editor.ID)
}

// List returns all editors that the app knows. The ones that are not on this computer have no path.
func (s *EditorService) List() []editor.Editor { return s.editors.Find(s.chosen(), s.avoid()...) }

// OpenRequest is what to open in an editor.
type OpenRequest struct {
	Editor    editor.ID `json:"editor"`
	ProjectID string    `json:"projectId"`
	// Path is relative to the folder of the project and separated by "/". It is empty for that folder itself.
	Path string `json:"path"`
	// Folder tells that Path is a folder. A file is opened together with the folder of the project.
	Folder bool `json:"folder"`
	// Line and Column are where to go in a file, counted from 1, or 0.
	Line   int `json:"line"`
	Column int `json:"column"`
}

// Open opens a project, or a folder or file of it, in a new window of an editor. Without an error, the editor was
// started. What goes wrong after that is only shown there.
func (s *EditorService) Open(ctx context.Context, r OpenRequest) error {
	found := s.List()
	i := slices.IndexFunc(found, func(e editor.Editor) bool { return e.ID == r.Editor && e.Path != "" })
	if i < 0 {
		return editor.ErrNone
	}
	computer, _, remote := strings.Cut(r.ProjectID, ":")
	if !remote {
		computer = ""
	}
	target, err := s.target(computer, r)
	if err != nil {
		return err
	}
	args, err := editor.Arguments(r.Editor, target)
	if err != nil {
		return err
	}
	undo := func() {}
	if remote {
		if err := s.check(ctx, computer); err != nil {
			return err
		}
		if undo, err = s.allow(computer, r.Editor); err != nil {
			return err
		}
	}
	if err := s.editors.Open(found[i], args); err != nil {
		undo()
		return err
	}
	s.used(computer, r.Editor)
	return nil
}

func (s *EditorService) target(computer string, r OpenRequest) (t editor.Target, err error) {
	var whole func(path string, folder bool) (string, error)
	if computer == "" {
		dir, err := s.folder(r.ProjectID)
		if err != nil {
			return t, err
		}
		whole = func(path string, folder bool) (string, error) { return s.editors.Locate(dir, path, folder) }
	} else {
		state, err := s.computer(computer)
		if err != nil {
			return t, err
		}
		i := slices.IndexFunc(state.Projects, func(p session.Project) bool { return p.ID == r.ProjectID })
		if i < 0 {
			return t, errors.New("There is no such project on the other computer.")
		}
		if !state.Editors {
			return t, errors.New("Editors are turned off for this computer.")
		}
		t.Computer = computer
		// The other computer tells what is in the project, and the editor finds out by itself what is there now.
		whole = func(path string, _ bool) (string, error) { return editor.RemotePath(state.Projects[i].Path, path) }
	}
	if r.Folder || r.Path == "" {
		t.Folder, err = whole(r.Path, true)
		return t, err
	}
	if t.Folder, err = whole("", true); err != nil {
		return t, err
	}
	t.File, err = whole(r.Path, false)
	t.Line, t.Column = r.Line, r.Column
	return t, err
}
