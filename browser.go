package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"

	"foxterm/internal/browser"
	"foxterm/internal/files"
)

// BrowserService is the API of the UI for the profiles of the browser. It is only for the window:
// the profiles hold the logins of the user, so nothing that agents or other computers reach may call
// it. The choice of the browser itself is one of the settings.
type BrowserService struct {
	folder string
	// noFolder tells why there is no folder to keep profiles in.
	noFolder error

	mu       sync.Mutex
	profiles *browser.Profiles
}

// newBrowserService is for the instance whose data folder is data. It also keeps the files panel out
// of the profiles, which are inside a project if the home folder is one.
func newBrowserService(data string) *BrowserService {
	s := &BrowserService{}
	if s.folder, s.noFolder = browserFolder(data); s.noFolder == nil {
		files.Hide(s.folder)
	}
	return s
}

// browserFolder is where the profiles are kept: in the data folder. On Windows, that one is in
// AppData\Roaming, which a company can copy to every computer where the user signs in. Logins must not
// travel like that, so the folder is in AppData\Local there, where browsers keep their own profiles.
func browserFolder(data string) (string, error) {
	if runtime.GOOS == "windows" {
		local, err := os.UserCacheDir() // %LocalAppData%
		if err != nil {
			return "", fmt.Errorf("Cannot find the folder for the browser profiles: %w", err)
		}
		data = filepath.Join(local, filepath.Base(data))
	}
	return filepath.Join(data, "browser"), nil
}

// open reads the profiles, only once if that works. If it does not, nothing has been changed, so the
// next call can try again, after the user has repaired the list.
func (s *BrowserService) open() (*browser.Profiles, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.profiles != nil {
		return s.profiles, nil
	}
	if s.noFolder != nil {
		return nil, s.noFolder
	}
	profiles, err := browser.OpenProfiles(s.folder)
	if err != nil {
		return nil, err
	}
	s.profiles = profiles
	return profiles, nil
}

// Profiles returns the profiles, the oldest first.
func (s *BrowserService) Profiles() ([]browser.Profile, error) {
	profiles, err := s.open()
	if err != nil {
		return nil, err
	}
	return profiles.List(), nil
}

// Create makes a new, empty profile that only the user uses.
func (s *BrowserService) Create(name string) (browser.Profile, error) {
	profiles, err := s.open()
	if err != nil {
		return browser.Profile{}, err
	}
	return profiles.Create(name, browser.Personal)
}

// Rename changes the name of a profile.
func (s *BrowserService) Rename(id, name string) error {
	profiles, err := s.open()
	if err != nil {
		return err
	}
	return profiles.Rename(id, name)
}

// Delete removes a profile with all of its logins, and is refused while its browser is open. The text
// that it returns is a warning about a profile that is gone, although not all of its files are.
func (s *BrowserService) Delete(id string) (string, error) {
	profiles, err := s.open()
	if err != nil {
		return "", err
	}
	if err := profiles.Delete(id); errors.Is(err, browser.ErrLeftovers) {
		return err.Error(), nil
	} else if err != nil {
		return "", err
	}
	return "", nil
}

// Check reports why the browser that the user has chosen cannot be used any more. It is empty if the
// app chooses one.
func (s *BrowserService) Check(path string) error {
	if path == "" {
		return nil
	}
	return browser.Check(path)
}
