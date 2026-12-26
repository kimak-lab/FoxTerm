package client

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"foxterm/internal/remote/access"
)

// Port is a port of another computer that the user wants to use on this one. Whether it is on is not
// kept: after a restart, the list is there and no port is on.
type Port struct {
	// Remote is the number on the other computer.
	Remote int `json:"remote"`
	// Local is the number on this computer that the user has chosen, or 0.
	Local int `json:"local,omitempty"`
}

// savedPort is a port in the file. Its IDs are the one of the computer here, and the one that the
// computer has for the project.
type savedPort struct {
	Computer string `json:"computer"`
	Project  string `json:"project"`
	Port
}

func (p savedPort) sameProject(o savedPort) bool {
	return p.Computer == o.Computer && p.Project == o.Project
}

// Ports is the list of ports that the user has added, for each project of another computer.
type Ports struct {
	path string
	mu   sync.Mutex
	list []savedPort
}

// OpenPorts reads the list in a folder of package access.
func OpenPorts(folder string) (*Ports, error) {
	p := &Ports{path: filepath.Join(folder, "ports.json")}
	body, err := os.ReadFile(p.path)
	if errors.Is(err, os.ErrNotExist) {
		return p, nil
	} else if err != nil {
		return nil, fmt.Errorf("cannot read the list of ports: %w", err)
	}
	var list []savedPort
	err = json.Unmarshal(body, &list)
	for i := 0; err == nil && i < len(list); i++ {
		if list[i].Computer == "" || list[i].Project == "" {
			err = errors.New("a port has no computer or project")
		} else {
			err = checkPort(list[:i], list[i])
		}
	}
	if err != nil {
		// A corrupt file is set aside, not overwritten, so that it can still be repaired.
		log.Printf("list of ports is corrupt, moved to %s.corrupt: %v", p.path, err)
		return p, os.Rename(p.path, p.path+".corrupt")
	}
	p.list = list
	return p, nil
}

// checkPort reports whether port can be added to list.
func checkPort(list []savedPort, port savedPort) error {
	if port.Remote < 1 || port.Remote > 65535 || port.Local < 0 || port.Local > 65535 {
		return errors.New("Enter a port number from 1 to 65535.")
	}
	for _, o := range list {
		switch {
		case !o.sameProject(port):
		case o.Remote == port.Remote:
			return fmt.Errorf("Port %d is already in the list of this project.", port.Remote)
		case port.Local != 0 && o.Local == port.Local:
			return fmt.Errorf("Port %d on this computer is already chosen for port %d.", port.Local, o.Remote)
		}
	}
	return nil
}

// List returns the ports of a project, in the order in which they were added.
func (p *Ports) List(computer, project string) []Port {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := []Port{}
	for _, o := range p.list {
		if o.sameProject(savedPort{Computer: computer, Project: project}) {
			out = append(out, o.Port)
		}
	}
	return out
}

// Add puts a port at the end of the list of a project.
func (p *Ports) Add(computer, project string, port Port) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	added := savedPort{computer, project, port}
	if err := checkPort(p.list, added); err != nil {
		return err
	}
	return p.saveLocked(append(slices.Clone(p.list), added))
}

// Change replaces the port that has the same number on the other computer.
func (p *Ports) Change(computer, project string, port Port) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	changed := savedPort{computer, project, port}
	i := slices.IndexFunc(p.list, func(o savedPort) bool { return o.sameProject(changed) && o.Remote == port.Remote })
	if i < 0 {
		return fmt.Errorf("Port %d is not in the list of this project.", port.Remote)
	}
	if err := checkPort(slices.Delete(slices.Clone(p.list), i, i+1), changed); err != nil {
		return err
	}
	next := slices.Clone(p.list)
	next[i] = changed
	return p.saveLocked(next)
}

// Remove takes a port out of the list of a project.
func (p *Ports) Remove(computer, project string, remote int) error {
	gone := savedPort{Computer: computer, Project: project}
	return p.delete(func(o savedPort) bool { return o.sameProject(gone) && o.Remote == remote })
}

// removeComputer forgets the ports of a computer.
func (p *Ports) removeComputer(computer string) error {
	return p.delete(func(o savedPort) bool { return o.Computer == computer })
}

// keepProjects forgets the ports of the projects that a computer does not have anymore.
func (p *Ports) keepProjects(computer string, projects []string) error {
	return p.delete(func(o savedPort) bool { return o.Computer == computer && !slices.Contains(projects, o.Project) })
}

// delete writes nothing if there is nothing to delete.
func (p *Ports) delete(gone func(savedPort) bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	next := slices.DeleteFunc(slices.Clone(p.list), gone)
	if len(next) == len(p.list) {
		return nil
	}
	return p.saveLocked(next)
}

func (p *Ports) saveLocked(next []savedPort) error {
	body, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	if err := access.WriteFile(p.path, body); err != nil {
		return err
	}
	p.list = next
	return nil
}
