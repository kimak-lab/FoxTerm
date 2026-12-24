package host

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"foxterm/internal/remote/api"
)

func TestListFolder(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"b", "A", ".hidden", filepath.Join("b", "deep")} {
		if err := os.MkdirAll(filepath.Join(root, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "secret.txt"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	want := []string{"A", "b"}
	if os.Symlink(filepath.Join(root, "b"), filepath.Join(root, "link")) == nil { // Windows can refuse this
		_ = os.Symlink(filepath.Join(root, "secret.txt"), filepath.Join(root, "link-to-file"))
		want = append(want, "link")
	}

	got, err := listFolder(api.FolderArgs{Path: root})
	if err != nil || got.Path != root || got.Parent != filepath.Dir(root) || got.More || !slices.Equal(got.Folders, want) {
		t.Errorf("%+v %v", got, err)
	}
	if got, err := listFolder(api.FolderArgs{Path: root, Child: "b"}); err != nil || got.Path != filepath.Join(root, "b") || got.Parent != root || !slices.Equal(got.Folders, []string{"deep"}) {
		t.Errorf("%+v %v", got, err)
	}
	if home, err := os.UserHomeDir(); err == nil {
		if got, err := listFolder(api.FolderArgs{}); err != nil || got.Path != filepath.Clean(home) {
			t.Errorf("%+v %v", got, err)
		}
	}
	for _, bad := range []string{"relative", filepath.Join(root, "missing"), filepath.Join(root, "secret.txt")} {
		if got, err := listFolder(api.FolderArgs{Path: bad}); err == nil {
			t.Errorf("%s: %+v", bad, got)
		}
	}

	// The way up ends, on Windows at the list of drives.
	top, steps := root, 0
	for ; steps < 100; steps++ {
		got, err := listFolder(api.FolderArgs{Path: top})
		if err != nil {
			t.Fatal(top, err)
		}
		if got.Parent == "" {
			break
		}
		top = got.Parent
	}
	if top != "/" {
		t.Error("the top is", top)
	}
	if runtime.GOOS == "windows" {
		got, err := listFolder(api.FolderArgs{Path: "/", Child: `C:\`})
		if err != nil || got.Path != `C:\` || got.Parent != "/" {
			t.Errorf("%+v %v", got, err)
		}
	}
}

func TestListLargeFolder(t *testing.T) {
	root := t.TempDir()
	for i := range maxFolders + 1 {
		if err := os.Mkdir(filepath.Join(root, fmt.Sprint(i)), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	got, err := listFolder(api.FolderArgs{Path: root})
	if err != nil || !got.More || len(got.Folders) != maxFolders {
		t.Error(len(got.Folders), got.More, err)
	}
}
