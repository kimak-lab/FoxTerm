package session

import (
	"cmp"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
)

// The app makes git worktrees for new sessions, see package worktree. A session in one belongs to the
// project that it was made for, although its folder is outside that project.

// Worktree is one that FoxTerm has made.
type Worktree struct {
	ID        string `json:"id"`
	ProjectID string `json:"projectId"`
	Path      string `json:"path"`
	Branch    string `json:"branch"`
}

// worktreeAt returns the worktree that has a folder. inside is true for every folder in the place where
// worktrees are made, also if it is of no known one.
func (m *Manager) worktreeAt(path string) (w Worktree, inside bool) {
	if m.cfg.Worktree == nil || path == "" {
		return Worktree{}, false
	}
	return m.cfg.Worktree(path)
}

// resolvedWorktreeAt is worktreeAt for a path that someone has named, which can be a link to one.
func (m *Manager) resolvedWorktreeAt(path string) (Worktree, bool) {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	return m.worktreeAt(path)
}

// projectForLocked returns the project that a session in a folder joins, or nil if a new one is made
// for it. A folder in a worktree belongs to the project of the worktree, never to a new one.
func (m *Manager) projectForLocked(cwd string) (*project, error) {
	p := m.projectAtLocked(cwd)
	w, inside := m.resolvedWorktreeAt(cwd)
	if !inside {
		return p, nil
	}
	// Unless the user has made a project of the worktree itself.
	if p != nil {
		if own, _ := m.resolvedWorktreeAt(p.path); own.ID != "" && own.ID == w.ID {
			return p, nil
		}
	}
	if i := slices.IndexFunc(m.projects, func(p *project) bool { return p.id == w.ProjectID }); w.ID != "" && i >= 0 {
		return m.projects[i], nil
	}
	return nil, fmt.Errorf("This folder is in the worktrees of FoxTerm, but its project is not there anymore: %s", cwd)
}

// PrepareStart checks what can be checked before the folder of a new terminal exists, and fills in its
// type and name. It returns the folder of the project.
func (m *Manager) PrepareStart(o StartOptions) (StartOptions, string, error) {
	o.Kind = cmp.Or(o.Kind, Claude)
	if o.Name != "" && !nameRE.MatchString(o.Name) {
		return o, "", errName
	}
	if o.Kind != Shell {
		a, ok := agents[o.Kind]
		if !ok {
			return o, "", fmt.Errorf("Unknown terminal type: %s", o.Kind)
		}
		if err := CheckAgent(o.Kind, o.Model, cmp.Or(o.PermissionMode, a.modes[0])); err != nil {
			return o, "", err
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := m.projectByIDLocked(o.ProjectID)
	if err != nil {
		return o, "", err
	}
	if o.Name == "" {
		o.Name = freeName(string(o.Kind), func(name string) bool { return m.terminalLocked(p, name) != nil })
	} else if m.terminalLocked(p, o.Name) != nil {
		return o, "", errTerminalExists(o.Name, p)
	}
	return o, p.path, nil
}

// TerminalsIn returns the terminals whose folder is in folder, shells too.
func (m *Manager) TerminalsIn(folder string) []Info {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Info{}
	for _, s := range m.sessions {
		if folderHas(folder, s.spec.Cwd) {
			out = append(out, m.infoLocked(s))
		}
	}
	return out
}

// folderHas reports whether path is folder or in it, also through a link.
func folderHas(folder, path string) bool {
	if real, err := filepath.EvalSymlinks(path); err == nil && inFolder(real, folder) {
		return true
	}
	return inFolder(filepath.Clean(path), folder)
}

func (s *session) runsLocked() bool { return s.pty != nil && !s.dead }

// HoldFolder is for removing a folder. It fails while a terminal runs in it, and keeps terminals from
// being opened there until release is called.
func (m *Manager) HoldFolder(folder string) (release func(), err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var running []string
	for _, s := range m.sessions {
		if s.runsLocked() && folderHas(folder, s.spec.Cwd) {
			running = append(running, s.project.name+"/"+s.spec.Name)
		}
	}
	if len(running) > 0 {
		return nil, &RunningError{running}
	}
	m.held = append(m.held, folder)
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if i := slices.Index(m.held, folder); i >= 0 {
			m.held = slices.Delete(m.held, i, i+1)
		}
	}, nil
}

// RunningError means that terminals run in a folder.
type RunningError struct{ Terminals []string }

func (e *RunningError) Error() string {
	return fmt.Sprintf("Close the terminals that run in it first: %s", joinNames(e.Terminals))
}

func joinNames(names []string) string {
	out := ""
	for i, n := range names {
		if i > 0 {
			out += ", "
		}
		out += n
	}
	return out
}

var errHeld = errors.New("The folder is being removed.")

// Relocate gives the terminals in a folder that does not run anymore another one, so that they can be
// reopened after the folder is gone.
func (m *Manager) Relocate(folder string, to func(Info) string) {
	m.mu.Lock()
	moved := false
	for _, s := range m.sessions {
		if !s.runsLocked() && folderHas(folder, s.spec.Cwd) {
			s.spec.Cwd = to(m.infoLocked(s))
			moved = true
		}
	}
	m.mu.Unlock()
	if moved {
		m.changed()
	}
}

// Changed tells that something that Info has from outside this package is different now.
func (m *Manager) Changed() { m.changed() }
