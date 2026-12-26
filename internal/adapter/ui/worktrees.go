package ui

import (
	"context"

	"foxterm/internal/domain/session"
	"foxterm/internal/domain/worktree"
	"foxterm/internal/usecase/worktrees"
)

// WorktreeService is the part of the API of the UI for git worktrees. It only serves this computer, and
// neither agents nor other computers have anything like it.
type WorktreeService struct {
	sessions worktrees.Sessions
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
