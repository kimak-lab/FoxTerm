package sessions

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"slices"

	"foxterm/internal/domain/session"
)

// spec holds the terminal settings that are saved so it can be reopened.
type spec struct {
	Kind           session.Kind `json:"kind"`
	Name           string       `json:"name"`
	Cwd            string       `json:"cwd"`
	Model          string       `json:"model,omitempty"`
	PermissionMode string       `json:"permissionMode,omitempty"`
	// Conversation is the ID of the conversation that can be continued.
	Conversation string `json:"conversation,omitempty"`
	// Origin is set if an agent on another computer opened it.
	Origin *session.Origin `json:"origin,omitempty"`
	// ByAgent is set for a shell that an agent on this computer opened, which can read it.
	ByAgent bool `json:"byAgent,omitempty"`
}

type savedProject struct {
	// ID is missing in files from before it was saved.
	ID        string        `json:"id,omitempty"`
	Name      string        `json:"name"`
	Path      string        `json:"path"`
	Pinned    bool          `json:"pinned,omitempty"`
	Terminals []spec        `json:"terminals"`
	Layout    []session.Row `json:"layout,omitempty"`
}

type savedFile struct {
	Projects []savedProject `json:"projects"`
}

// load reads the project list. Its terminals are Saved until they are reopened.
func (m *Manager) load() error {
	if m.cfg.Store == nil {
		return nil
	}
	body, err := m.cfg.Store.Read()
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return fmt.Errorf("cannot read the project list: %w", err)
	}
	var file savedFile
	if err := json.Unmarshal(body, &file); err != nil {
		// A corrupt file is set aside, not overwritten, so that it can still be repaired.
		to, moved := m.cfg.Store.SetAside()
		log.Printf("project list is corrupt, moved to %s: %v", to, err)
		return moved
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
			s := &record{id: rand.Text(), project: p, spec: t, state: session.SavedState(t.Kind, t.Conversation), changed: make(chan struct{})}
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
	if m.cfg.Store == nil {
		return
	}
	m.saving.Lock()
	defer m.saving.Unlock()
	body, err := m.snapshot()
	if err == nil && bytes.Equal(body, m.stored) {
		return
	}
	if err == nil {
		err = m.cfg.Store.Write(body)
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
