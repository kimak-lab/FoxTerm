package worktree

import (
	"context"

	"foxterm/internal/domain/bot"
)

// State returns which commit is checked out in a folder, and whether there is something that is not committed. Without git, or
// outside of a repository, it returns nothing. It changes nothing, and runs no program of the repository.
func (s *Store) State(ctx context.Context, folder string) bot.Work {
	at := repository(folder)
	commit, err := s.line(ctx, at, "rev-parse", "--verify", "-q", "HEAD")
	if err != nil {
		return bot.Work{}
	}
	// --ignore-submodules=all: see Check.
	out, err := s.git(ctx, at, "--no-optional-locks", "status", "--porcelain", "-z", "--untracked-files=normal", "--ignore-submodules=all")
	return bot.Work{Commit: commit, Changed: err == nil && len(out) > 0}
}
