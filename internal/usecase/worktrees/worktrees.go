// Package worktrees brings the git worktrees of FoxTerm together with the terminals that are in them.
//
// Only the user can use it, in the app window: agents and other computers get nothing of this package.
package worktrees

import (
	"context"
	"errors"
	"path/filepath"
	"slices"

	"foxterm/internal/domain/session"
	"foxterm/internal/domain/worktree"
	"foxterm/internal/usecase/sessions"
)

// Store makes and removes the worktrees. Its methods are described in package worktree of infra.
type Store interface {
	Repos(ctx context.Context, folder string) (worktree.Repos, error)
	DefaultBranch(ctx context.Context, repo, terminal string) (string, error)
	Create(ctx context.Context, projectID, projectFolder, repo, branch string) (worktree.Worktree, error)
	Discard(ctx context.Context, w worktree.Worktree)
	List() []worktree.Worktree
	Get(id string) (worktree.Worktree, error)
	Check(ctx context.Context, id string) (worktree.State, error)
	Remove(ctx context.Context, id, seen string) (*worktree.Branch, error)
	DeleteBranch(ctx context.Context, id, tip string) error
	Restore(ctx context.Context, id string) error
	// SessionFolder is where a session of the worktree starts.
	SessionFolder(w worktree.Worktree) string
	// IsFolder reports whether there is a folder at path.
	IsFolder(path string) bool
}

// Sessions brings the worktrees together with the terminals that are in them.
type Sessions struct {
	Store   Store
	Manager *sessions.Manager
}

// Repos finds the repositories that a new worktree of a project of this computer can be made from.
func (s Sessions) Repos(ctx context.Context, projectID string) (worktree.Repos, error) {
	folder, err := s.Manager.ProjectFolder(projectID)
	if err != nil {
		return worktree.Repos{}, err
	}
	return s.Store.Repos(ctx, folder)
}

// Start opens a terminal in a new worktree of a repository of the project. An empty branch is derived
// from the name of the terminal. If the terminal cannot be opened, no worktree or branch stays behind.
func (s Sessions) Start(ctx context.Context, o session.StartOptions, repo, branch string) (session.Info, error) {
	o, folder, err := s.Manager.PrepareStart(o)
	if err != nil {
		return session.Info{}, err
	}
	// Never with a repository that the project does not have.
	if branch == "" {
		found, err := s.Store.Repos(ctx, folder)
		if err != nil {
			return session.Info{}, err
		}
		if found.Problem != "" {
			return session.Info{}, errors.New(found.Problem)
		}
		if !slices.ContainsFunc(found.Repos, func(r worktree.Repo) bool { return r.Path == repo }) {
			return session.Info{}, errors.New("The project has no such repository with a commit.")
		}
		if branch, err = s.Store.DefaultBranch(ctx, repo, o.Name); err != nil {
			return session.Info{}, err
		}
	}
	w, err := s.Store.Create(ctx, o.ProjectID, folder, repo, branch)
	if err != nil {
		return session.Info{}, err
	}
	o.Cwd = s.Store.SessionFolder(w)
	info, err := s.Manager.Start(o)
	if err != nil {
		s.Store.Discard(context.WithoutCancel(ctx), w)
		return session.Info{}, err
	}
	return info, nil
}

// List returns the worktrees of a project, and those whose project was removed.
func (s Sessions) List(projectID string) []worktree.Entry {
	names := map[string]string{}
	for _, p := range s.Manager.Projects() {
		names[p.ID] = p.Name
	}
	out := []worktree.Entry{}
	for _, w := range s.Store.List() {
		name := names[w.ProjectID]
		if w.ProjectID != projectID && name != "" {
			continue
		}
		e := worktree.Entry{Worktree: w, Project: name, Missing: !s.Store.IsFolder(w.Path), Terminals: []string{}, Running: []string{}}
		for _, i := range s.Manager.TerminalsIn(w.Path) {
			e.Terminals = append(e.Terminals, i.Address())
			if i.Status != session.Saved && i.Status != session.Ended {
				e.Running = append(e.Running, i.Address())
			}
		}
		out = append(out, e)
	}
	return out
}

func (s Sessions) Check(ctx context.Context, id string) (worktree.Report, error) {
	st, err := s.Store.Check(ctx, id)
	if err != nil {
		return worktree.Report{}, err
	}
	r := worktree.Report{State: st, Running: []string{}, Closed: []string{}}
	for _, i := range s.Manager.TerminalsIn(st.Worktree.Path) {
		if i.Status != session.Saved && i.Status != session.Ended {
			r.Running = append(r.Running, i.Address())
		} else {
			r.Closed = append(r.Closed, i.Address())
		}
	}
	return r, nil
}

// Remove deletes a worktree that the user was shown, unless a terminal runs in it. See Store.Remove.
func (s Sessions) Remove(ctx context.Context, id, seen string) (*worktree.Branch, error) {
	w, err := s.Store.Get(id)
	if err != nil {
		return nil, err
	}
	release, err := s.Manager.HoldFolder(w.Path)
	if err != nil {
		return nil, err
	}
	defer release()
	projects := map[string]string{}
	for _, p := range s.Manager.Projects() {
		projects[p.ID] = p.Path
	}
	branch, err := s.Store.Remove(ctx, id, seen)
	if err != nil {
		s.Manager.Changed()
		return nil, err
	}
	// Their conversations can continue from the folder of the repository.
	s.Manager.Relocate(w.Path, func(i session.Info) string {
		if dir := filepath.Join(w.Repo, w.Subfolder); s.Store.IsFolder(dir) {
			return dir
		}
		return projects[i.ProjectID]
	})
	s.Manager.Changed()
	return branch, nil
}

// Restore makes a deleted folder of a worktree again.
func (s Sessions) Restore(ctx context.Context, id string) error {
	err := s.Store.Restore(ctx, id)
	s.Manager.Changed()
	return err
}
