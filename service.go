package main

import (
	"context"
	"errors"
	"os"
	"slices"

	"github.com/wailsapp/wails/v3/pkg/application"

	"foxterm/internal/files"
	"foxterm/internal/notify"
	"foxterm/internal/remote/client"
	"foxterm/internal/session"
)

// SessionService is the API used by the UI. The IDs of projects, terminals, and viewers also tell
// which computer they belong to.
type SessionService struct {
	manager   *session.Manager
	terminals *client.Terminals
	visible   *notify.Visible
	// looked is told when what the user sees has changed.
	looked chan<- struct{}
	// watcher looks at what the files panel shows.
	watcher files.Watcher
}

// FileChanges is the data of the "files-changed" event.
type FileChanges struct {
	ProjectID string         `json:"projectId"`
	Changes   []files.Change `json:"changes"`
}

// Projects returns the projects of this computer. RemoteComputersService has the ones of others.
func (s *SessionService) Projects() []session.Project { return s.manager.Projects() }

// CreateProject registers a folder of a computer, or of this one if computer is empty. An empty name
// is derived from the folder name.
func (s *SessionService) CreateProject(computer, name, path string) (session.Project, error) {
	b, err := s.terminals.On(computer)
	if err != nil {
		return session.Project{}, err
	}
	return b.CreateProject(name, path)
}

// RenameProject also changes the full names of the project's terminals in MCP.
func (s *SessionService) RenameProject(id, name string) (session.Project, error) {
	b, err := s.terminals.Of(id)
	if err != nil {
		return session.Project{}, err
	}
	return b.RenameProject(id, name)
}

// ChangeProjectFolder moves no files. Terminals only follow if the old folder is gone.
func (s *SessionService) ChangeProjectFolder(id, path string) (session.Project, error) {
	b, err := s.terminals.Of(id)
	if err != nil {
		return session.Project{}, err
	}
	return b.ChangeProjectFolder(id, path)
}

// MoveProject pins or unpins a project and puts it before another one of that group, or at its end.
func (s *SessionService) MoveProject(id, before string, pinned bool) error {
	b, err := s.terminals.Of(id)
	if err != nil {
		return err
	}
	return b.MoveProject(id, before, pinned)
}

// OpenProjectFolder shows the folder of a project of this computer in the file manager.
func (s *SessionService) OpenProjectFolder(id string) error {
	path, err := s.manager.ProjectFolder(id)
	if err != nil {
		return err
	}
	return application.Get().Env.OpenFileManager(path, false)
}

// ListFolder returns the content of one folder of a project. path is relative to the folder of the
// project and separated by "/", and is empty for that folder itself. For a project of another computer
// it can take a while, and the UI can cancel the call.
func (s *SessionService) ListFolder(ctx context.Context, projectID, path string) (files.Listing, error) {
	b, err := s.terminals.Of(projectID)
	if err != nil {
		return files.Listing{}, err
	}
	list, err := b.ListFiles(ctx, projectID, path)
	return list, unlessCancelled(ctx, err)
}

// ReadFile returns one file of a project. A file with a secret name has no text unless reveal is true,
// which the UI may only send after the user asked to see the file.
func (s *SessionService) ReadFile(ctx context.Context, projectID, path string, reveal bool) (files.File, error) {
	b, err := s.terminals.Of(projectID)
	if err != nil {
		return files.File{}, err
	}
	file, err := b.ReadFile(ctx, projectID, path, reveal)
	return file, unlessCancelled(ctx, err)
}

// FilesExist tells for each path, as for ReadFile, whether it is a file of a project. The UI asks about
// paths that a terminal shows, so they can be anything. Those after the first 16 get no answer but
// false.
func (s *SessionService) FilesExist(ctx context.Context, projectID string, paths []string) ([]bool, error) {
	b, err := s.terminals.Of(projectID)
	if err != nil {
		return nil, err
	}
	there, err := b.FilesExist(ctx, projectID, paths)
	return there, unlessCancelled(ctx, err)
}

// unlessCancelled returns no error if the UI cancelled the call: it does not wait for the answer
// anymore, and the runtime of the page would report the error as one that nothing handles.
func unlessCancelled(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return nil
	}
	return err
}

// FindFiles returns the files of a project of this computer, to search them by name. It can take
// seconds in a large project, and stops when the UI cancels the call.
func (s *SessionService) FindFiles(ctx context.Context, projectID string) (files.Found, error) {
	dir, err := s.manager.ProjectFolder(projectID)
	if err != nil {
		return files.Found{}, err
	}
	found, err := files.Find(ctx, dir)
	return found, unlessCancelled(ctx, err)
}

// WatchFiles replaces what is watched for the files panel by folders and files of a project of this
// computer, with paths as for ListFolder. A "files-changed" event tells when they change. An empty
// projectID, or no paths, ends all watching. What is read after it has returned is up to date, or
// will be reported.
func (s *SessionService) WatchFiles(projectID string, folders, names []string) error {
	var dir string
	if projectID != "" {
		// Not ProjectFolder: a folder that is gone is watched until it is there again.
		projects := s.manager.Projects()
		i := slices.IndexFunc(projects, func(p session.Project) bool { return p.ID == projectID })
		if i < 0 {
			s.watcher.Stop()
			return errors.New("There is no such project on this computer.")
		}
		dir = projects[i].Path
	}
	if dir == "" {
		s.watcher.Stop()
		return nil
	}
	s.watcher.Watch(dir, folders, names, func(changes []files.Change) {
		application.Get().Event.Emit("files-changed", FileChanges{ProjectID: projectID, Changes: changes})
	})
	return nil
}

// SetLayout saves how the terminals of a project of this computer are arranged on screen. The window
// keeps the layout for other computers itself, because theirs is for their own window.
func (s *SessionService) SetLayout(projectID string, rows []session.Row) error {
	return s.manager.SetLayout(projectID, rows)
}

// RemoveProject closes all terminals of a project without touching its folder.
func (s *SessionService) RemoveProject(id string) error {
	b, err := s.terminals.Of(id)
	if err != nil {
		return err
	}
	return b.RemoveProject(id)
}

func (s *SessionService) Start(o session.StartOptions) (session.Info, error) {
	b, err := s.terminals.Of(o.ProjectID)
	if err != nil {
		return session.Info{}, err
	}
	return b.Start(o)
}

// Open restarts a saved or ended terminal. Its ID changes.
func (s *SessionService) Open(id string) (session.Info, error) {
	b, err := s.terminals.Of(id)
	if err != nil {
		return session.Info{}, err
	}
	return b.Open(id)
}

func (s *SessionService) Remove(id string) error {
	b, err := s.terminals.Of(id)
	if err != nil {
		return err
	}
	return b.Remove(id)
}

// Attach returns the session's screen contents and starts sending "output" events for it. They have
// the ID of the viewer that is returned, and so does Detach.
func (s *SessionService) Attach(id string) (session.Attached, error) {
	b, err := s.terminals.Of(id)
	if err != nil {
		return session.Attached{}, err
	}
	return b.Attach(id)
}

func (s *SessionService) Detach(viewer string) {
	if b, err := s.terminals.Of(viewer); err == nil {
		b.Detach(viewer)
	}
}

// Input forwards what the user types to the session's terminal. confirmID is the one of the question
// that was shown meanwhile, if any. Typing takes control of the size of the terminal.
func (s *SessionService) Input(id, viewer, data, confirmID string) error {
	b, err := s.terminals.Of(id)
	if err != nil {
		return err
	}
	return b.Input(id, viewer, data, confirmID)
}

// Answer answers an agent that asks to press Enter in the session, or to send a text.
func (s *SessionService) Answer(id, confirmID string, a session.Answer) error {
	b, err := s.terminals.Of(id)
	if err != nil {
		return err
	}
	return b.Answer(id, confirmID, a)
}

// Resize returns false if another viewer has control of the size.
func (s *SessionService) Resize(id, viewer string, cols, rows int) (bool, error) {
	b, err := s.terminals.Of(id)
	if err != nil {
		return false, err
	}
	return b.Resize(id, viewer, cols, rows)
}

// TakeControl gives the size of a terminal back to this window.
func (s *SessionService) TakeControl(id, viewer string) error {
	b, err := s.terminals.Of(id)
	if err != nil {
		return err
	}
	return b.TakeControl(id, viewer)
}

// SetShown records which terminals the page shows, by their IDs. The page calls it when they change.
func (s *SessionService) SetShown(ids []string) {
	if s.visible.SetShown(ids) {
		wake(s.looked)
	}
}

// PickFolder opens a folder picker. The result is empty if it is cancelled.
func (s *SessionService) PickFolder(current string) (string, error) {
	if st, err := os.Stat(current); err != nil || !st.IsDir() {
		current, _ = os.UserHomeDir()
	}
	return application.Get().Dialog.OpenFile().
		CanChooseDirectories(true).
		CanChooseFiles(false).
		CanCreateDirectories(true).
		SetTitle("Choose a project folder").
		SetDirectory(current).
		PromptForSingleSelection()
}
