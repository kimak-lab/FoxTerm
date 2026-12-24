package main

import (
	"os"

	"github.com/wailsapp/wails/v3/pkg/application"

	"foxterm/internal/session"
)

// SessionService is the API used by the UI.
type SessionService struct {
	manager *session.Manager
}

func (s *SessionService) Projects() []session.Project { return s.manager.Projects() }

// CreateProject registers a folder. An empty name is derived from the folder name.
func (s *SessionService) CreateProject(name, path string) (session.Project, error) {
	return s.manager.CreateProject(name, path)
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

// Attach returns the session's screen contents and starts sending "output" events for it.
func (s *SessionService) Attach(id string) (session.Screen, error) { return s.manager.Attach(id) }

func (s *SessionService) Detach(id string) { s.manager.Detach(id) }

// Input forwards what the user types to the session's terminal.
func (s *SessionService) Input(id, data string) error { return s.manager.Input(id, data) }

// Confirm answers an agent that asks to press Enter in the session.
func (s *SessionService) Confirm(id string, ok bool) error { return s.manager.Confirm(id, ok) }

func (s *SessionService) Resize(id string, cols, rows int) error {
	return s.manager.Resize(id, cols, rows)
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
