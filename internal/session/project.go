package session

import (
	"cmp"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
)

const maxName = 32

var notSlug = regexp.MustCompile(`[^a-z0-9]+`)

// Project is one folder and the terminals in it.
type Project struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Path      string `json:"path"`
	Terminals []Info `json:"terminals"`
	// Layout is how the terminals are arranged on screen. The UI adds any terminals missing from it.
	Layout []Row `json:"layout"`
}

// Row is one grid row. Row heights and tile widths are percentages.
type Row struct {
	Height float64 `json:"height"`
	Tiles  []Tile  `json:"tiles"`
}

type Tile struct {
	Name  string  `json:"name"`
	Width float64 `json:"width"`
}

type project struct {
	id, name, path string
	layout         []Row
}

func (m *Manager) Projects() []Project {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Project, len(m.projects))
	for i, p := range m.projects {
		out[i] = Project{ID: p.id, Name: p.name, Path: p.path, Terminals: []Info{}, Layout: p.layout}
		for _, s := range m.sessions {
			if s.project == p {
				out[i].Terminals = append(out[i].Terminals, m.infoLocked(s))
			}
		}
	}
	return out
}

// CreateProject registers a folder as a project. An empty name is derived from the folder name.
func (m *Manager) CreateProject(name, path string) (Project, error) {
	if err := checkFolder(path); err != nil {
		return Project{}, err
	}
	if name != "" && !nameRE.MatchString(name) {
		return Project{}, errName
	}
	path = filepath.Clean(path)

	m.mu.Lock()
	for _, p := range m.projects {
		if p.path == path || p.name == name {
			m.mu.Unlock()
			if p.path == path {
				return Project{}, fmt.Errorf("This folder is already project %q.", p.name)
			}
			return Project{}, fmt.Errorf("Project %q already exists.", name)
		}
	}
	p := &project{id: rand.Text(), name: cmp.Or(name, m.projectNameLocked(path)), path: path}
	m.projects = append(m.projects, p)
	m.mu.Unlock()
	m.changed()
	return Project{ID: p.id, Name: p.name, Path: p.path, Terminals: []Info{}}, nil
}

// SetLayout saves the terminal layout arranged by the user.
func (m *Manager) SetLayout(id string, rows []Row) error {
	m.mu.Lock()
	i := slices.IndexFunc(m.projects, func(p *project) bool { return p.id == id })
	if i < 0 {
		m.mu.Unlock()
		return errNoProject
	}
	m.projects[i].layout = rows
	m.mu.Unlock()
	m.changed()
	return nil
}

// RemoveProject closes all terminals of a project, then removes it from the list. Its folder is not touched.
func (m *Manager) RemoveProject(id string) error {
	for {
		m.mu.Lock()
		i := slices.IndexFunc(m.projects, func(p *project) bool { return p.id == id })
		if i < 0 {
			m.mu.Unlock()
			return errNoProject
		}
		var open []*session
		for _, s := range m.sessions {
			if s.project == m.projects[i] {
				open = append(open, s)
			}
		}
		if len(open) == 0 {
			m.projects = slices.Delete(m.projects, i, i+1)
			m.mu.Unlock()
			m.changed()
			return nil
		}
		m.mu.Unlock()
		// MCP can open a new terminal while this runs, so the list is checked again.
		each(open, func(s *session) { m.remove(s) })
	}
}

// projectAtLocked finds the closest project whose folder contains path.
func (m *Manager) projectAtLocked(path string) *project {
	path = filepath.Clean(path)
	var best *project
	for _, p := range m.projects {
		inside := path == p.path || strings.HasPrefix(path, strings.TrimSuffix(p.path, "/")+"/")
		if inside && (best == nil || len(p.path) > len(best.path)) {
			best = p
		}
	}
	return best
}

func (m *Manager) projectNameLocked(path string) string {
	base := strings.Trim(notSlug.ReplaceAllString(strings.ToLower(filepath.Base(path)), "-"), "-")
	base = strings.TrimRight(base[:min(len(base), maxName)], "-")
	return freeName(cmp.Or(base, "project"), func(name string) bool {
		return slices.ContainsFunc(m.projects, func(p *project) bool { return p.name == name })
	})
}

// freeName appends a number to base if the name is already taken.
func freeName(base string, taken func(string) bool) string {
	name := base
	for n := 2; taken(name); n++ {
		suffix := "-" + strconv.Itoa(n)
		name = strings.TrimRight(base[:min(len(base), maxName-len(suffix))], "-") + suffix
	}
	return name
}

var (
	errName      = errors.New("Names may only contain lowercase letters, digits, and hyphens, up to 32 characters.")
	errNoProject = errors.New("The project has been removed.")
)

func checkFolder(path string) error {
	if st, err := os.Stat(path); !filepath.IsAbs(path) || err != nil || !st.IsDir() {
		return fmt.Errorf("The working folder must be an absolute path to an existing folder: %s", path)
	}
	return nil
}

func each(list []*session, fn func(*session)) {
	var wg sync.WaitGroup
	for _, s := range list {
		wg.Go(func() { fn(s) })
	}
	wg.Wait()
}
