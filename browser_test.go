package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"foxterm/internal/files"
)

// browserData returns the data folder of an instance that keeps everything in a temporary folder.
func browserData(t *testing.T) string {
	base := t.TempDir()
	// What os.UserCacheDir reads on Windows.
	t.Setenv("LocalAppData", filepath.Join(base, "local"))
	return filepath.Join(base, "foxterm-test")
}

func TestBrowserFolder(t *testing.T) {
	data := browserData(t)
	got, err := browserFolder(data)
	want := filepath.Join(data, "browser")
	if runtime.GOOS == "windows" {
		// Not in the data folder, which can travel to other computers.
		want = filepath.Join(os.Getenv("LocalAppData"), "foxterm-test", "browser")
	}
	if err != nil || got != want {
		t.Errorf("%q %v, want %q", got, err, want)
	}
}

func TestBrowserService(t *testing.T) {
	s := newBrowserService(browserData(t))
	list, err := s.Profiles()
	if err != nil || len(list) != 0 {
		t.Fatalf("%v %v", list, err)
	}
	work, err := s.Create(" <b>Work</b> ")
	if err != nil {
		t.Fatal(err)
	}
	if work.Name != "<b>Work</b>" || work.CanAllowAgents() {
		t.Errorf("%+v", work)
	}
	if _, err := s.Create(""); err == nil {
		t.Error("a profile without a name")
	}
	if err := s.Rename(work.ID, "Play"); err != nil {
		t.Fatal(err)
	}
	// The same folder, as after a restart.
	again := &BrowserService{folder: s.folder}
	list, err = again.Profiles()
	if err != nil || len(list) != 1 || list[0].Name != "Play" {
		t.Fatalf("%v %v", list, err)
	}
	if warning, err := s.Delete(work.ID); err != nil || warning != "" {
		t.Fatalf("%q %v", warning, err)
	}
	if list, err = s.Profiles(); err != nil || len(list) != 0 {
		t.Errorf("%v %v", list, err)
	}
	if _, err := s.Delete(work.ID); err == nil {
		t.Error("deleted twice")
	}
}

func TestBrowserServiceKeepsACorruptList(t *testing.T) {
	s := newBrowserService(browserData(t))
	path := filepath.Join(s.folder, "profiles.json")
	if err := os.MkdirAll(s.folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("not a list"), 0o600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := s.Profiles(); err == nil || !strings.Contains(err.Error(), "corrupt") {
			t.Errorf("%v", err)
		}
		if _, err := s.Create("Work"); err == nil {
			t.Error("a new list over a corrupt one")
		}
	}
	if body, err := os.ReadFile(path); err != nil || string(body) != "not a list" {
		t.Errorf("%q %v", body, err)
	}
	// Once the user has repaired it, it works without a restart.
	if err := os.WriteFile(path, []byte("[]"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create("Work"); err != nil {
		t.Error(err)
	}
}

func TestFilesPanelDoesNotShowTheProfiles(t *testing.T) {
	data := browserData(t)
	s := newBrowserService(data)
	if _, err := s.Create("Work"); err != nil {
		t.Fatal(err)
	}
	// A project that has the profiles in it, such as the home folder.
	project := filepath.Dir(s.folder)
	if _, err := files.List(project, "browser"); !errors.Is(err, files.ErrHidden) {
		t.Errorf("the folder is listed: %v", err)
	}
	if _, err := files.Read(project, "browser/profiles.json", true); !errors.Is(err, files.ErrHidden) {
		t.Errorf("the list is read: %v", err)
	}
}

func TestCheckChosenBrowser(t *testing.T) {
	s := &BrowserService{}
	if err := s.Check(""); err != nil {
		t.Error(err)
	}
	if err := s.Check(filepath.Join(t.TempDir(), "gone.exe")); err == nil {
		t.Error("a browser that is gone")
	}
}
