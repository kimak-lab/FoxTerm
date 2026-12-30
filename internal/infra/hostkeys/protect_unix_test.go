//go:build !windows

package hostkeys

import (
	"crypto/ed25519"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"foxterm/internal/domain/access"
	"foxterm/internal/usecase/devices"
)

func TestOnlyTheOwnerCanRead(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "remote")
	if err := os.Mkdir(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	s, err := devices.Open(Vault(folder))
	if err != nil {
		t.Fatal(err)
	}
	key, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Add(key, "Laptop"); err != nil {
		t.Fatal(err)
	}
	if _, err := Vault(folder).DeviceKey(); err != nil {
		t.Fatal(err)
	}
	if _, err := Vault(folder).NewAccountKey("a"); err != nil {
		t.Fatal(err)
	}
	s.Log.Add(access.Event{Event: "x"})
	log := s.Log.(*Log)
	if err := log.pruneLocked(log.pruned.Add(maxLogAge * 2)); err != nil {
		t.Fatal(err)
	}
	n := 0
	err = filepath.WalkDir(folder, func(path string, d fs.DirEntry, err error) error {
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
	if err != nil || n != 7 { // with the list of removed devices
		t.Error(n, err)
	}
}
