package main

import (
	"context"
	"log"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/updater"

	"ai-cli-interactive/internal/update"
)

const (
	repository    = "kimak-lab/ai-cli-interactive"
	checkInterval = 6 * time.Hour
)

// Update is a newer release that can be installed.
type Update struct {
	Version  string `json:"version"`
	NotesURL string `json:"notesUrl"`
}

// AppInfo describes the running app.
type AppInfo struct {
	Version string `json:"version"`
	// Updatable is false for a build that never updates itself.
	Updatable bool `json:"updatable"`
}

// UpdateService is the update API used by the UI.
type UpdateService struct {
	// enabled reports whether the user lets the app look for updates by itself.
	enabled func() bool

	app      *application.App
	provider *update.Provider

	// busy keeps a check from replacing the release that is being installed.
	busy sync.Mutex

	mu        sync.Mutex
	available *Update
}

// setup must be called before the app runs. Without it there are never any updates.
func (s *UpdateService) setup(app *application.App) error {
	provider, err := update.New(update.Config{Repository: repository, PublicKey: releaseKey})
	if err != nil {
		return err
	}
	s.app, s.provider = app, provider
	return app.Updater.Init(updater.Config{
		CurrentVersion: version,
		Providers:      []updater.Provider{provider},
		Window:         updater.WindowNone,
	})
}

// watch looks for updates now and then until ctx is done. It never downloads them.
func (s *UpdateService) watch(ctx context.Context) {
	tick := time.NewTicker(checkInterval)
	defer tick.Stop()
	for {
		if s.enabled() {
			if err := s.check(ctx); err != nil && ctx.Err() == nil {
				log.Print("cannot check for updates: ", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (s *UpdateService) check(ctx context.Context) error {
	s.busy.Lock()
	defer s.busy.Unlock()
	release, err := s.app.Updater.Check(ctx)
	if err != nil {
		return err
	}
	var available *Update
	if release != nil {
		available = &Update{Version: release.Version, NotesURL: s.provider.NotesURL(release)}
	}
	s.mu.Lock()
	s.available = available
	s.mu.Unlock()
	s.app.Event.Emit("update", available)
	return nil
}

func (s *UpdateService) Info() AppInfo {
	return AppInfo{Version: version, Updatable: version != devVersion}
}

// Check looks for an update right away. It returns nil if there is none.
func (s *UpdateService) Check(ctx context.Context) (*Update, error) {
	if s.app == nil {
		return nil, updater.ErrNotConfigured
	}
	if err := s.check(ctx); err != nil {
		return nil, err
	}
	return s.Available(), nil
}

// Available returns the newer release, or nil if there is none.
func (s *UpdateService) Available() *Update {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.available
}

// Install downloads and verifies the available release, then stops all terminals and restarts
// the app as the new version. Cancelling the call stops the download.
func (s *UpdateService) Install(ctx context.Context) error {
	s.busy.Lock()
	defer s.busy.Unlock()
	if s.app == nil {
		return updater.ErrNotConfigured
	}
	if err := s.app.Updater.DownloadAndInstall(ctx); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return s.app.Updater.Restart(ctx)
}
