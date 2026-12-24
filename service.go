package main

import (
	"os"

	"github.com/wailsapp/wails/v3/pkg/application"

	"ai-cli-interactive/internal/session"
)

// SessionService adalah API yang dipakai UI.
type SessionService struct {
	manager *session.Manager
}

func (s *SessionService) Projects() []session.Project { return s.manager.Projects() }

// CreateProject mendaftarkan folder. Nama kosong diambil dari nama folder.
func (s *SessionService) CreateProject(name, path string) (session.Project, error) {
	return s.manager.CreateProject(name, path)
}

// SetLayout menyimpan susunan terminal di layar.
func (s *SessionService) SetLayout(projectID string, rows []session.Row) error {
	return s.manager.SetLayout(projectID, rows)
}

// RemoveProject menutup semua terminal project tanpa menyentuh foldernya.
func (s *SessionService) RemoveProject(id string) error { return s.manager.RemoveProject(id) }

func (s *SessionService) Start(o session.StartOptions) (session.Info, error) {
	return s.manager.Start(o)
}

// Open menjalankan lagi terminal yang tersimpan atau sudah berakhir. ID-nya berganti.
func (s *SessionService) Open(id string) (session.Info, error) { return s.manager.Open(id) }

func (s *SessionService) Remove(id string) error { return s.manager.Remove(id) }

// Attach mengembalikan isi layar sesi dan mulai mengirim event "output" untuknya.
func (s *SessionService) Attach(id string) (session.Screen, error) { return s.manager.Attach(id) }

func (s *SessionService) Detach(id string) { s.manager.Detach(id) }

// Input meneruskan ketikan pengguna ke terminal sesi.
func (s *SessionService) Input(id, data string) error { return s.manager.Input(id, data) }

func (s *SessionService) Resize(id string, cols, rows int) error {
	return s.manager.Resize(id, cols, rows)
}

// PickFolder membuka dialog pemilih folder. Hasilnya kosong bila dibatalkan.
func (s *SessionService) PickFolder(current string) (string, error) {
	if st, err := os.Stat(current); err != nil || !st.IsDir() {
		current, _ = os.UserHomeDir()
	}
	return application.Get().Dialog.OpenFile().
		CanChooseDirectories(true).
		CanChooseFiles(false).
		CanCreateDirectories(true).
		SetTitle("Pilih folder project").
		SetDirectory(current).
		PromptForSingleSelection()
}
