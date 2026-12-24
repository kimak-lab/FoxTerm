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
)

// spec adalah setelan terminal yang disimpan supaya bisa dibuka lagi.
type spec struct {
	Kind           Kind   `json:"kind"`
	Name           string `json:"name"`
	Cwd            string `json:"cwd"`
	Model          string `json:"model,omitempty"`
	PermissionMode string `json:"permissionMode,omitempty"`
	// Conversation adalah ID percakapan Claude yang bisa dilanjutkan.
	Conversation string `json:"conversation,omitempty"`
}

type savedProject struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	Terminals []spec `json:"terminals"`
	Layout    []Row  `json:"layout,omitempty"`
}

type savedFile struct {
	Projects []savedProject `json:"projects"`
}

// load membaca daftar project. Terminalnya berstatus Saved sampai dibuka lagi.
func (m *Manager) load() error {
	if m.cfg.Store == "" {
		return nil
	}
	body, err := os.ReadFile(m.cfg.Store)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return fmt.Errorf("daftar project tidak terbaca: %w", err)
	}
	var file savedFile
	if err := json.Unmarshal(body, &file); err != nil {
		// Berkas rusak disisihkan, bukan ditimpa, supaya masih bisa diperbaiki.
		log.Printf("daftar project rusak, disisihkan ke %s.rusak: %v", m.cfg.Store, err)
		return os.Rename(m.cfg.Store, m.cfg.Store+".rusak")
	}
	for _, sp := range file.Projects {
		p := &project{id: rand.Text(), name: sp.Name, path: sp.Path, layout: sp.Layout}
		m.projects = append(m.projects, p)
		for _, t := range sp.Terminals {
			s := &session{id: rand.Text(), project: p, spec: t, state: newState(t), changed: make(chan struct{})}
			s.state.phase = Saved
			m.sessions = append(m.sessions, s)
		}
	}
	m.stored = body
	return nil
}

// save menulis daftar project bila isinya berubah.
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
		err = writeFile(m.cfg.Store, body)
	}
	if err != nil {
		log.Printf("daftar project gagal disimpan: %v", err)
		return
	}
	m.stored = body
}

func (m *Manager) snapshot() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	file := savedFile{Projects: []savedProject{}}
	for _, p := range m.projects {
		sp := savedProject{Name: p.name, Path: p.path, Terminals: []spec{}, Layout: p.layout}
		for _, s := range m.sessions {
			if s.project == p {
				sp.Terminals = append(sp.Terminals, s.specLocked())
			}
		}
		file.Projects = append(file.Projects, sp)
	}
	return json.MarshalIndent(file, "", "  ")
}

// writeFile mengganti berkas sekaligus, supaya tidak pernah tersimpan setengah jadi.
func writeFile(path string, body []byte) error {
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
