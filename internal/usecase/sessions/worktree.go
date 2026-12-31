package sessions

import (
	"cmp"
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"foxterm/internal/domain/session"
)

// The app makes git worktrees for new sessions, see package worktree. A session in one belongs to the
// project that it was made for, although its folder is outside that project.

// worktreeAt returns the worktree that has a folder. inside is true for every folder in the place where
// worktrees are made, also if it is of no known one.
func (m *Manager) worktreeAt(path string) (w session.Worktree, inside bool) {
	if m.cfg.Worktree == nil || path == "" {
		return session.Worktree{}, false
	}
	return m.cfg.Worktree(path)
}

// resolvedWorktreeAt is worktreeAt for a path that someone has named, which can be a link to one.
func (m *Manager) resolvedWorktreeAt(path string) (session.Worktree, bool) {
	if real, err := m.cfg.Folders.Resolve(path); err == nil {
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

// ProjectFor returns the project that a new terminal in a folder joins, and false if one would be created for it.
func (m *Manager) ProjectFor(cwd string) (session.Project, bool, error) {
	if err := m.Locked(); err != nil {
		return session.Project{}, false, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	p, err := m.projectForLocked(cwd)
	if err != nil || p == nil {
		return session.Project{}, false, err
	}
	return m.projectLocked(p), true, nil
}

// ProjectAt returns the project that a folder belongs to, for an agent that runs there outside of FoxTerm.
func (m *Manager) ProjectAt(folder string) (session.Project, error) {
	if err := m.Locked(); err != nil {
		return session.Project{}, err
	}
	places := []string{folder}
	if real, err := m.cfg.Folders.Resolve(folder); err == nil && real != folder {
		places = append(places, real)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, place := range places {
		if p, err := m.projectForLocked(place); err != nil {
			return session.Project{}, err
		} else if p != nil {
			return m.projectLocked(p), nil
		}
	}
	return session.Project{}, fmt.Errorf("This folder belongs to no project of FoxTerm: %s", folder)
}

// PrepareStart checks what can be checked before the folder of a new terminal exists, and fills in its
// type and name. It returns the folder of the project.
func (m *Manager) PrepareStart(o session.StartOptions) (session.StartOptions, string, error) {
	if err := m.Locked(); err != nil {
		return o, "", err
	}
	o.Kind = cmp.Or(o.Kind, session.Claude)
	if o.Name != "" {
		if err := session.CheckName(o.Name); err != nil {
			return o, "", err
		}
	}
	if o.Kind != session.Shell {
		if err := session.CheckAgent(o.Kind, o.Model, cmp.Or(o.PermissionMode, o.Kind.StrictestMode())); err != nil {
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
		o.Name = session.FreeName(string(o.Kind), func(name string) bool { return m.terminalLocked(p, name) != nil })
	} else if m.terminalLocked(p, o.Name) != nil {
		return o, "", errTerminalExists(o.Name, p)
	}
	return o, p.path, nil
}

// TerminalsIn returns the terminals whose folder is in folder, shells too.
func (m *Manager) TerminalsIn(folder string) []session.Info {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []session.Info{}
	for _, s := range m.sessions {
		if m.folderHas(folder, s.spec.Cwd) {
			out = append(out, m.infoLocked(s))
		}
	}
	return out
}

// folderHas reports whether path is folder or in it, also through a link.
func (m *Manager) folderHas(folder, path string) bool {
	if real, err := m.cfg.Folders.Resolve(path); err == nil && session.InFolder(real, folder) {
		return true
	}
	return session.InFolder(filepath.Clean(path), folder)
}

func (s *record) runsLocked() bool { return s.pty != nil && !s.dead }

// HoldFolder is for removing a folder. It fails while a terminal runs in it, and keeps terminals from
// being opened there until release is called.
func (m *Manager) HoldFolder(folder string) (release func(), err error) {
	if err := m.Locked(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var running []string
	for _, s := range m.sessions {
		if s.runsLocked() && m.folderHas(folder, s.spec.Cwd) {
			running = append(running, s.project.name+"/"+s.spec.Name)
		}
	}
	if len(running) > 0 {
		return nil, &session.RunningError{Terminals: running}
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

var errHeld = errors.New("The folder is being removed.")

// Relocate gives the terminals in a folder that does not run anymore another one, so that they can be
// reopened after the folder is gone.
func (m *Manager) Relocate(folder string, to func(session.Info) string) {
	m.mu.Lock()
	moved := false
	for _, s := range m.sessions {
		if !s.runsLocked() && m.folderHas(folder, s.spec.Cwd) {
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
