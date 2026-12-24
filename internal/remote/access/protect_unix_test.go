//go:build !windows

package access

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestOnlyTheOwnerCanRead(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "remote")
	if err := os.Mkdir(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	s := open(t, folder)
	add(t, s, "Laptop")
	if _, err := DeviceKey(folder); err != nil {
		t.Fatal(err)
	}
	s.Log.Add(Event{Event: "x"})
	if err := s.Log.pruneLocked(s.Log.pruned.Add(maxLogAge * 2)); err != nil {
		t.Fatal(err)
	}
	n := 0
	err := filepath.WalkDir(folder, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		n++
		info, err := d.Info()
		want := fs.FileMode(0o600)
		if d.IsDir() {
			want = 0o700
		}
		if err == nil && info.Mode().Perm() != want {
			t.Errorf("%s has mode %v", path, info.Mode())
		}
		return err
	})
	if err != nil || n != 5 {
		t.Error(n, err)
	}
}
