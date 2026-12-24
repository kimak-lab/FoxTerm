package session

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
)

// spec holds the terminal settings that are saved so it can be reopened.
type spec struct {
	Kind           Kind   `json:"kind"`
	Name           string `json:"name"`
	Cwd            string `json:"cwd"`
	Model          string `json:"model,omitempty"`
	PermissionMode string `json:"permissionMode,omitempty"`
	// Conversation is the ID of the conversation that can be continued.
	Conversation string `json:"conversation,omitempty"`
	// Origin is set if an agent on another computer opened it.
	Origin *Origin `json:"origin,omitempty"`
}

type savedProject struct {
	// ID is missing in files from before it was saved.
	ID        string `json:"id,omitempty"`
	Name      string `json:"name"`
	Path      string `json:"path"`
	Pinned    bool   `json:"pinned,omitempty"`
	Terminals []spec `json:"terminals"`
	Layout    []Row  `json:"layout,omitempty"`
}

type savedFile struct {
	Projects []savedProject `json:"projects"`
}

// load reads the project list. Its terminals are Saved until they are reopened.
func (m *Manager) load() error {
	if m.cfg.Store == "" {
		return nil
	}
	body, err := os.ReadFile(m.cfg.Store)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return fmt.Errorf("cannot read the project list: %w", err)
	}
	var file savedFile
	if err := json.Unmarshal(body, &file); err != nil {
		// A corrupt file is set aside, not overwritten, so that it can still be repaired.
		log.Printf("project list is corrupt, moved to %s.corrupt: %v", m.cfg.Store, err)
		return os.Rename(m.cfg.Store, m.cfg.Store+".corrupt")
	}
	m.stored = body
	ids, missing := map[string]bool{}, false
	for _, sp := range file.Projects {
		// Two projects must never share an ID, also not in a file edited by hand.
		if sp.ID == "" || ids[sp.ID] {
			sp.ID, missing = rand.Text(), true
		}
		ids[sp.ID] = true
		p := &project{id: sp.ID, name: sp.Name, path: sp.Path, pinned: sp.Pinned, layout: sp.Layout}
		m.projects = append(m.projects, p)
		for _, t := range sp.Terminals {
			s := &session{id: rand.Text(), project: p, spec: t, state: newState(t), changed: make(chan struct{})}
			s.state.phase = Saved
			m.sessions = append(m.sessions, s)
		}
	}
	// Only a file edited by hand can have them mixed.
	slices.SortStableFunc(m.projects, func(a, b *project) int {
		switch {
		case a.pinned == b.pinned:
			return 0
		case a.pinned:
			return -1
		}
		return 1
	})
	if missing {
		m.save()
	}
	return nil
}

// save writes the project list if its contents changed.
func (m *Manager) save() {
	if m.cfg.Store == "" {
		return
	}
	m.saving.Lock()
	defer m.saving.Unlock()
	body, err := m.snapshot()
	if err == nil && bytes.Equal(body, m.stored) {
		return
	}
	if err == nil {
		err = WriteFile(m.cfg.Store, body)
	}
	if err != nil {
		log.Printf("cannot save the project list: %v", err)
		return
	}
	m.stored = body
}

func (m *Manager) snapshot() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	file := savedFile{Projects: []savedProject{}}
	for _, p := range m.projects {
		sp := savedProject{ID: p.id, Name: p.name, Path: p.path, Pinned: p.pinned, Terminals: []spec{}, Layout: p.layout}
		for _, s := range m.sessions {
			if s.project == p {
				sp.Terminals = append(sp.Terminals, s.specLocked())
			}
		}
		file.Projects = append(file.Projects, sp)
	}
	return json.MarshalIndent(file, "", "  ")
}

// WriteFile replaces the file atomically, so that it is never left half-written.
func WriteFile(path string, body []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(body)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
