package files

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"foxterm/internal/domain/files"
)

func TestHidden(t *testing.T) {
	// The home folder as a project, with the folder of the profiles in it.
	home := t.TempDir()
	folder := filepath.Join(home, ".config", "app", "browser")
	outside := t.TempDir()
	before := hidden
	t.Cleanup(func() { hidden = before })
	Hide(folder)

	write := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Nothing is hidden before the folder exists.
	write(filepath.Join(home, ".config", "app", "settings.json"), "{}")
	if _, err := List(home, ".config/app"); err != nil {
		t.Fatal(err)
	}

	write(filepath.Join(folder, "profiles.json"), "[]")
	write(filepath.Join(folder, "profiles", "0123", "Cookies"), "secret")

	listing, err := List(home, ".config/app")
	if err != nil {
		t.Fatal(err)
	}
	if len(listing.Entries) != 2 || listing.Entries[0] != (files.Entry{Name: "browser", Dir: true}) {
		t.Errorf("the folder above: %+v", listing.Entries)
	}

	hiddenList := func(dir, name string) {
		t.Helper()
		if got, err := List(dir, name); !errors.Is(err, files.ErrHidden) {
			t.Errorf("List(%q): %+v %v", name, got, err)
		}
	}
	hiddenRead := func(dir, name string) {
		t.Helper()
		for _, reveal := range []bool{false, true} {
			if got, err := Read(dir, name, reveal); !errors.Is(err, files.ErrHidden) {
				t.Errorf("Read(%q): %+v %v", name, got, err)
			}
		}
	}
	hiddenList(home, ".config/app/browser")
	hiddenList(home, ".config/app/browser/profiles/0123")
	hiddenRead(home, ".config/app/browser/profiles.json")
	hiddenRead(home, ".config/app/browser/profiles/0123/Cookies")
	// A project in the folder itself.
	hiddenList(folder, "")
	hiddenList(filepath.Join(folder, "profiles"), "0123")
	hiddenRead(filepath.Join(folder, "profiles", "0123"), "Cookies")

	// The watcher does not look into it either.
	if s, ok := look(home, ".config/app/browser", true); !ok || !s.gone || s.entries != 0 {
		t.Errorf("watched folder: %+v %v", s, ok)
	}
	if s, ok := look(home, ".config/app/browser/profiles.json", false); !ok || !s.gone || s.info != nil {
		t.Errorf("watched file: %+v %v", s, ok)
	}

	// A folder with a similar name is not hidden.
	write(filepath.Join(home, ".config", "app", "browser-notes", "a.txt"), "a")
	if _, err := Read(home, ".config/app/browser-notes/a.txt", false); err != nil {
		t.Error(err)
	}

	// Links, where the system lets us make them.
	link := filepath.Join(home, "shortcut")
	if err := os.Symlink(filepath.Join(".config", "app", "browser", "profiles"), link); err != nil {
		t.Skipf("no links here: %v", err)
	}
	hiddenList(home, "shortcut")
	hiddenRead(home, "shortcut/0123/Cookies")
	if err := os.Symlink(filepath.Join(".config", "app", "browser", "profiles.json"), filepath.Join(home, "list")); err != nil {
		t.Fatal(err)
	}
	hiddenRead(home, "list")
	// A link to a folder of the profiles as the project.
	project := filepath.Join(outside, "project")
	if err := os.Symlink(filepath.Join(folder, "profiles"), project); err != nil {
		t.Fatal(err)
	}
	hiddenList(project, "")
	hiddenRead(project, "0123/Cookies")
}
