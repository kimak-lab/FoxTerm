package session

import (
	"cmp"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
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

// renameTile returns a copy, because the UI may still be reading the old layout. A tile that already
// has the new name is left over from a closed terminal, so it is dropped.
func renameTile(rows []Row, from, to string) []Row {
	out := slices.Clone(rows)
	for i, r := range out {
		out[i].Tiles = slices.DeleteFunc(slices.Clone(r.Tiles), func(t Tile) bool { return t.Name == to })
		for j := range out[i].Tiles {
			if out[i].Tiles[j].Name == from {
				out[i].Tiles[j].Name = to
			}
		}
	}
	return out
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
		out[i] = m.projectLocked(p)
	}
	return out
}

func (m *Manager) projectLocked(p *project) Project {
	out := Project{ID: p.id, Name: p.name, Path: p.path, Terminals: []Info{}, Layout: p.layout}
	for _, s := range m.sessions {
		if s.project == p {
			out.Terminals = append(out.Terminals, m.infoLocked(s))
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
	if err := m.takenLocked(nil, name, path); err != nil {
		m.mu.Unlock()
		return Project{}, err
	}
	p := &project{id: rand.Text(), name: cmp.Or(name, m.projectNameLocked(path)), path: path}
	m.projects = append(m.projects, p)
	m.mu.Unlock()
	m.changed()
	return Project{ID: p.id, Name: p.name, Path: p.path, Terminals: []Info{}}, nil
}

// takenLocked rejects a name or folder that belongs to a project other than self.
func (m *Manager) takenLocked(self *project, name, path string) error {
	for _, p := range m.projects {
		switch {
		case p == self:
		case samePath(p.path, path):
			return fmt.Errorf("This folder is already project %q.", p.name)
		case p.name == name:
			return fmt.Errorf("Project %q already exists.", name)
		}
	}
	return nil
}

// UpdateProject changes the name, the folder, or both; an empty value is left as it is. Terminals
// keep running, in the working folder they already have.
func (m *Manager) UpdateProject(name, newName, path string) (Project, error) {
	if newName == "" && path == "" {
		return Project{}, errors.New("Give a new name, a new folder, or both.")
	}
	if newName != "" && !nameRE.MatchString(newName) {
		return Project{}, errName
	}
	if path != "" {
		if err := checkFolder(path); err != nil {
			return Project{}, err
		}
		path = filepath.Clean(path)
	}

	m.mu.Lock()
	i, err := m.projectIndexLocked(name)
	if err != nil {
		m.mu.Unlock()
		return Project{}, err
	}
	p := m.projects[i]
	newName, path = cmp.Or(newName, p.name), cmp.Or(path, p.path)
	if err := m.takenLocked(p, newName, path); err != nil {
		m.mu.Unlock()
		return Project{}, err
	}
	p.name, p.path = newName, path
	out := m.projectLocked(p)
	m.mu.Unlock()
	m.changed()
	return out, nil
}

// DeleteProject removes a project without terminals on behalf of MCP. Unlike RemoveProject, it
// never closes a terminal, because that could be a shell the user is working in.
func (m *Manager) DeleteProject(name string) error {
	m.mu.Lock()
	i, err := m.projectIndexLocked(name)
	if err == nil {
		if n := len(m.projectLocked(m.projects[i]).Terminals); n > 0 {
			err = fmt.Errorf("Project %q still has terminals (%d). Close its sessions with stop first. "+
				"Shells are not in the session list: only the user can close them, in the app window.", name, n)
		}
	}
	if err != nil {
		m.mu.Unlock()
		return err
	}
	m.projects = slices.Delete(m.projects, i, i+1)
	m.mu.Unlock()
	m.changed()
	return nil
}

func (m *Manager) projectIndexLocked(name string) (int, error) {
	i := slices.IndexFunc(m.projects, func(p *project) bool { return p.name == name })
	if i < 0 {
		return i, fmt.Errorf("Project %q does not exist. Use a name from the list_projects tool.", name)
	}
	return i, nil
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
		if inFolder(path, p.path) && (best == nil || len(p.path) > len(best.path)) {
			best = p
		}
	}
	return best
}

// samePath compares clean paths. Windows ignores the case of letters. macOS usually does too, but
// that depends on the disk.
func samePath(a, b string) bool {
	return a == b || runtime.GOOS == "windows" && strings.EqualFold(a, b)
}

// inFolder reports whether path is folder or something in it.
func inFolder(path, folder string) bool {
	const separator = string(filepath.Separator)
	prefix := strings.TrimSuffix(folder, separator) + separator
	return samePath(path, folder) || len(path) > len(prefix) && samePath(path[:len(prefix)], prefix)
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
