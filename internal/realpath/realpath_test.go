package realpath

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// link makes a folder that leads to another: a junction on Windows, which needs no rights.
func link(t *testing.T, target, path string) {
	t.Helper()
	if runtime.GOOS != "windows" {
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
		return
	}
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", path, target).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestResolve(t *testing.T) {
	real, links := t.TempDir(), t.TempDir()
	file := filepath.Join(real, "sub", "file")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	// The temporary folder itself can be reached through a link, or have a short name.
	want, err := filepath.EvalSymlinks(file)
	if err != nil {
		t.Fatal(err)
	}
	first, second := filepath.Join(links, "first"), filepath.Join(links, "second")
	link(t, real, first)
	link(t, first, second)
	for path, expected := range map[string]string{
		file:                                 want,
		filepath.Join(first, "sub", "file"):  want,
		filepath.Join(second, "sub", "file"): want,
		first:                                filepath.Dir(filepath.Dir(want)),
		second:                               filepath.Dir(filepath.Dir(want)),
	} {
		if got, err := Resolve(path); err != nil || got != expected {
			t.Errorf("%s: %q %v, want %q", path, got, err, expected)
		}
	}
	if got, err := Resolve(filepath.Join(second, "missing")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%q %v", got, err)
	}
}
