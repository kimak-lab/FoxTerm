package files

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"foxterm/internal/domain/files"
)

func TestLocate(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "project")
	for _, folder := range []string{filepath.Join(dir, "a b"), filepath.Join(dir, "profiles"), filepath.Join(base, "outside")} {
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	write(t, dir, "a b/c.txt", "x")
	write(t, dir, ".env", "x")
	link(t, dir, "inside", "a b")
	link(t, dir, "out", filepath.Join("..", "outside"))
	before := hidden
	t.Cleanup(func() { hidden = before })
	Hide(filepath.Join(dir, "profiles"))

	for _, c := range []struct {
		name   string
		folder bool
	}{{"", true}, {"a b", true}, {"inside", true}, {"a b/c.txt", false}, {"inside/c.txt", false}, {".env", false}} {
		got, err := Locate(dir, c.name, c.folder)
		if want := filepath.Join(dir, filepath.FromSlash(c.name)); err != nil || got != want {
			t.Errorf("%q: got %q %v", c.name, got, err)
		}
	}
	for _, c := range []struct {
		name   string
		folder bool
		want   error
	}{
		{"..", true, files.ErrPath}, {"a b/../../outside", true, files.ErrPath}, {"/etc", true, files.ErrPath}, {"out", true, files.ErrPath},
		{"a b", false, files.ErrNotFile}, {"a b/c.txt", true, files.ErrNotFolder}, {"profiles", true, files.ErrHidden},
	} {
		if got, err := Locate(dir, c.name, c.folder); !errors.Is(err, c.want) {
			t.Errorf("%q: got %q %v, want %v", c.name, got, err, c.want)
		}
	}
	if got, err := Locate(dir, "gone", false); err == nil {
		t.Errorf("got %q", got)
	}
}
