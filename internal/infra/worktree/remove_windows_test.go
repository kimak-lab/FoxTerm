package worktree_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A file that is open keeps Windows from renaming its folder, so nothing is removed.
func TestRemovalOfAFileInUse(t *testing.T) {
	f := newFixture(t)
	repo := f.repo(folder(t))
	w := f.create(repo, "work")
	seen := f.check(w.ID).Seen
	open, err := os.Open(filepath.Join(w.Path, "a.txt"))
	if err != nil {
		t.Fatal(err)
	}
	defer open.Close()
	if _, err := f.Remove(ctx, w.ID, seen); err == nil || !strings.Contains(err.Error(), "Nothing was removed") {
		t.Fatal(err)
	}
	for _, name := range []string{".git", ".gitignore", "a.txt"} {
		if !there(filepath.Join(w.Path, name)) {
			t.Error("removed", name)
		}
	}
	open.Close()
	f.remove(w.ID)
}
