package guests

import (
	"encoding/json"
	"errors"
	"io/fs"
	"slices"

	"foxterm/internal/domain/access"
)

// A project of this computer belongs to at most one organization, its home. It keeps the user from sharing a project with
// the wrong one, and lets the window show only the projects of one. It is no boundary: agents see all projects.
//
// It is kept here and not in session.Project, which also goes to other computers of the user: they may not know which
// projects belong to which. Agents on this computer only get the names, see shown.Window. They choose one for a
// project that they create, and cannot move it after that. No server hears of it.

// Home says which organization a project belongs to.
type Home struct {
	Place
	Project string `json:"project"`
}

var (
	errHome  = errors.New("This project belongs to another organization. Move it to this one first.")
	errPlace = errors.New("This is not an organization.")
)

// loadHomes reads the homes. Before there was a file, a project could be shared with several organizations: one that is
// shared with a single one belongs there. A project without a home counts as one of the first organization, so none is
// lost if the file makes no sense: it counts as an empty one.
func (s *Store) loadHomes() {
	if s.cfg.Homes == nil {
		return
	}
	body, err := s.cfg.Homes.Read()
	if !errors.Is(err, fs.ErrNotExist) {
		if err != nil || json.Unmarshal(body, &s.homes) != nil {
			s.homes = nil
		}
		return
	}
	places := map[string][]Place{}
	for _, g := range s.grants {
		if p := (Place{g.Account, g.Org}); g.Expires.After(s.cfg.Now()) && !slices.Contains(places[g.Project], p) {
			places[g.Project] = append(places[g.Project], p)
		}
	}
	var homes []Home
	for _, g := range s.grants {
		if h := (Home{Place{g.Account, g.Org}, g.Project}); len(places[g.Project]) == 1 && places[g.Project][0] == h.Place && !slices.Contains(homes, h) {
			homes = append(homes, h)
		}
	}
	if s.keepHomesLocked(homes) != nil {
		s.homes = homes // the next start tries it again
	}
}

func (s *Store) keepHomesLocked(next []Home) error {
	if s.cfg.Homes == nil || slices.Equal(next, s.homes) {
		return nil
	}
	if next == nil {
		next = []Home{}
	}
	if err := write(s.cfg.Homes, next); err != nil {
		return err
	}
	s.homes = next
	return nil
}

func (s *Store) homeLocked(project string) Place {
	for _, h := range s.homes {
		if h.Project == project {
			return h.Place
		}
	}
	return Place{}
}

// setHomeLocked takes the home away if to is empty.
func (s *Store) setHomeLocked(project string, to Place) error {
	next := slices.DeleteFunc(slices.Clone(s.homes), func(h Home) bool { return h.Project == project })
	if to != (Place{}) {
		next = append(next, Home{to, project})
	}
	return s.keepHomesLocked(next)
}

// Homes returns the projects that belong to an organization.
func (s *Store) Homes() []Home {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Home{}, s.homes...)
}

// Home returns the organization that a project belongs to, or an empty Place.
func (s *Store) Home(project string) Place {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.homeLocked(project)
}

// SetHome moves a project to an organization, or to none if to is empty. That ends what is shared of it anywhere else.
func (s *Store) SetHome(project string, to Place) error {
	if project == "" || (to.Account == "") != (to.Org == "") {
		return errPlace
	}
	if s.cfg.Homes == nil {
		return errors.New("Nothing can be shared from this FoxTerm.")
	}
	if s.Home(project) == to {
		return nil
	}
	// The grants go first: a crash after that leaves the project where it was, without them.
	if err := s.Take(func(g access.Grant) bool { return g.Project == project && (Place{g.Account, g.Org}) != to }); err != nil {
		return err
	}
	s.mu.Lock()
	err := s.setHomeLocked(project, to)
	s.mu.Unlock()
	if err == nil {
		s.cfg.OnChange()
	}
	return err
}

// ForgetProject ends all that is shared of a project that is gone.
func (s *Store) ForgetProject(project string) error {
	if err := s.Take(func(g access.Grant) bool { return g.Project == project }); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.setHomeLocked(project, Place{})
}

func (s *Store) forgetHomes(gone func(account, org string) bool) error {
	s.mu.Lock()
	next := slices.DeleteFunc(slices.Clone(s.homes), func(h Home) bool { return gone(h.Account, h.Org) })
	same := len(next) == len(s.homes)
	err := s.keepHomesLocked(next)
	s.mu.Unlock()
	if !same && err == nil {
		s.cfg.OnChange()
	}
	return err
}
