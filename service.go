package main

import (
	"os"

	"github.com/wailsapp/wails/v3/pkg/application"

	"foxterm/internal/session"
)

// SessionService is the API used by the UI.
type SessionService struct {
	manager *session.Manager
	window  *session.Window
}

func (s *SessionService) Projects() []session.Project { return s.manager.Projects() }

// CreateProject registers a folder. An empty name is derived from the folder name.
func (s *SessionService) CreateProject(name, path string) (session.Project, error) {
	return s.manager.CreateProject(name, path)
}

// RenameProject also changes the full names of the project's terminals in MCP.
func (s *SessionService) RenameProject(id, name string) (session.Project, error) {
	return s.manager.RenameProject(id, name)
}

// ChangeProjectFolder moves no files. Terminals only follow if the old folder is gone.
func (s *SessionService) ChangeProjectFolder(id, path string) (session.Project, error) {
	return s.manager.ChangeProjectFolder(id, path)
}

// MoveProject pins or unpins a project and puts it before another one of that group, or at its end.
func (s *SessionService) MoveProject(id, before string, pinned bool) error {
	return s.manager.MoveProject(id, before, pinned)
}

// OpenProjectFolder shows the folder of a project in the file manager.
func (s *SessionService) OpenProjectFolder(id string) error {
	path, err := s.manager.ProjectFolder(id)
	if err != nil {
		return err
	}
	return application.Get().Env.OpenFileManager(path, false)
}

// SetLayout saves how the terminals are arranged on screen.
func (s *SessionService) SetLayout(projectID string, rows []session.Row) error {
	return s.manager.SetLayout(projectID, rows)
}

// RemoveProject closes all terminals of a project without touching its folder.
func (s *SessionService) RemoveProject(id string) error { return s.manager.RemoveProject(id) }

func (s *SessionService) Start(o session.StartOptions) (session.Info, error) {
	return s.manager.Start(o)
}

// Open restarts a saved or ended terminal. Its ID changes.
func (s *SessionService) Open(id string) (session.Info, error) { return s.manager.Open(id) }

func (s *SessionService) Remove(id string) error { return s.manager.Remove(id) }

// Attach returns the session's screen contents and starts sending "output" events for it. They have
// the ID of the viewer that is returned, and so does Detach.
func (s *SessionService) Attach(id string) (session.Attached, error) { return s.window.Attach(id) }

func (s *SessionService) Detach(viewer string) { s.window.Detach(viewer) }

// Input forwards what the user types to the session's terminal. confirmID is the one of the question
// that was shown meanwhile, if any.
func (s *SessionService) Input(id, data, confirmID string) error {
	return s.manager.Input(id, data, confirmID)
}

// Confirm answers an agent that asks to press Enter in the session.
func (s *SessionService) Confirm(id, confirmID string, ok bool) error {
	return s.manager.Confirm(id, confirmID, ok)
}

// Resize returns false if another viewer has control of the size.
func (s *SessionService) Resize(id, viewer string, cols, rows int) (bool, error) {
	return s.manager.Resize(id, viewer, cols, rows)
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
