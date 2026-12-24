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

func (s *SessionService) List() []session.Info { return s.manager.List() }

func (s *SessionService) Start(o session.StartOptions) (session.Info, error) {
	return s.manager.Start(o)
}

func (s *SessionService) Stop(name string) error {
	_, err := s.manager.Stop(name)
	return err
}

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
		SetTitle("Pilih folder kerja").
		SetDirectory(current).
		PromptForSingleSelection()
}
