package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"

	"foxterm/internal/session"
	"foxterm/internal/worktree"
)

// WorktreeService is the part of the API of the UI for git worktrees. It only serves this computer, and
// neither agents nor other computers have anything like it.
type WorktreeService struct {
	sessions worktree.Sessions
}

// openWorktrees reads the worktrees that FoxTerm has made. Their list is next to the one of projects.
func openWorktrees(store string, env []string) (*worktree.Store, error) {
	data := filepath.Dir(store)
	folder := data
	if local := os.Getenv("LOCALAPPDATA"); runtime.GOOS == "windows" && local != "" {
		// Not in the roaming profile, which a system can copy between computers.
		folder = filepath.Join(local, filepath.Base(data))
	}
	return worktree.Open(worktree.Config{
		Store: filepath.Join(data, "worktrees.json"), Folder: filepath.Join(folder, "worktrees"), Env: env,
	})
}

// Repos returns the repositories that a new worktree of a project can be made from.
func (w *WorktreeService) Repos(ctx context.Context, projectID string) (worktree.Repos, error) {
	return w.sessions.Repos(ctx, projectID)
}

// Start opens a terminal in a new worktree. An empty branch is derived from the name of the terminal.
func (w *WorktreeService) Start(ctx context.Context, o session.StartOptions, repo, branch string) (session.Info, error) {
	// Git goes on if the dialog is closed, so that nothing is left half made.
	return w.sessions.Start(context.WithoutCancel(ctx), o, repo, branch)
}

// List returns the worktrees of a project, and those whose project was removed.
func (w *WorktreeService) List(projectID string) []worktree.Entry { return w.sessions.List(projectID) }

// Check returns what removing a worktree would delete.
func (w *WorktreeService) Check(ctx context.Context, id string) (worktree.Report, error) {
	return w.sessions.Check(ctx, id)
}

// Remove deletes a worktree if it is still as Check returned it: seen is Report.Seen. It returns the
// branch, which is kept, or nil.
func (w *WorktreeService) Remove(id, seen string) (*worktree.Branch, error) {
	return w.sessions.Remove(context.Background(), id, seen)
}

// DeleteBranch deletes the branch of a removed worktree, if the user asks for that. tip is Branch.Tip.
func (w *WorktreeService) DeleteBranch(id, tip string) error {
	return w.sessions.Store.DeleteBranch(context.Background(), id, tip)
}

// Restore makes the folder of a worktree again after it was deleted.
func (w *WorktreeService) Restore(id string) error {
	return w.sessions.Restore(context.Background(), id)
}
