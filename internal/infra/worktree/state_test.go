package worktree_test

import (
	"path/filepath"
	"testing"

	"foxterm/internal/domain/bot"
)

func TestState(t *testing.T) {
	f := newFixture(t)
	repo := f.repo(t.TempDir())
	commit := f.git(repo, "rev-parse", "HEAD")
	if got := f.State(ctx, repo); got != (bot.Work{Commit: commit}) {
		t.Errorf("%+v", got)
	}
	write(t, filepath.Join(repo, "new.txt"), "x")
	if got := f.State(ctx, repo); got != (bot.Work{Commit: commit, Changed: true}) {
		t.Errorf("%+v", got)
	}
	for _, dir := range []string{t.TempDir(), filepath.Join(repo, "missing")} {
		if got := f.State(ctx, dir); got != (bot.Work{}) {
			t.Errorf("%s: %+v", dir, got)
		}
	}
}
