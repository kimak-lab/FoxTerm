package orgs

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// The window shows the projects of one organization at a time. Which one is kept here, so that an agent can change it
// too. It only hides projects, and never decides about access.

// Choice is an organization that the window can show.
type Choice struct {
	Account string `json:"account"`
	Org     string `json:"org"`
	Name    string `json:"name"` // with the server, if two have the same one
	Shown   bool   `json:"shown"`
}

type shown struct {
	Account string `json:"account"`
	Org     string `json:"org"`
}

// Choices returns the organizations, without asking a server. One of them is shown: the one that was chosen, or else the first.
func (s *Service) Choices() ([]Choice, error) {
	list, err := s.Memberships()
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	chosen := s.shownLocked()
	s.mu.Unlock()
	at := max(0, slices.IndexFunc(list, func(m Membership) bool { return (shown{m.Account, m.Org}) == chosen }))
	out := make([]Choice, len(list))
	for i, m := range list {
		out[i] = Choice{Account: m.Account, Org: m.Org, Name: m.Name, Shown: i == at}
		// Two on different servers can have the same name.
		if slices.ContainsFunc(list, func(o Membership) bool { return o.Name == m.Name && (o.Account != m.Account || o.Org != m.Org) }) {
			out[i].Name += " · " + strings.TrimPrefix(m.Address, "https://") // as the window writes it
		}
	}
	return out, nil
}

// Show keeps which organization the window shows.
func (s *Service) Show(account, org string) error {
	list, err := s.Memberships()
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(list, func(m Membership) bool { return m.Account == account && m.Org == org }) {
		return errors.New("You are not in this organization.")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next := shown{account, org}
	if s.shownLocked() == next {
		return nil
	}
	s.shown = next
	if s.cfg.Shown == nil {
		return nil
	}
	body, err := json.Marshal(next)
	if err != nil {
		return err
	}
	return s.cfg.Shown.Write(body)
}

// ShowNamed is Show for whoever only knows the name, see Named.
func (s *Service) ShowNamed(name string) (Choice, error) {
	c, err := s.Named(name)
	if err != nil {
		return Choice{}, err
	}
	c.Shown = true
	return c, s.Show(c.Account, c.Org)
}

// Named returns the organization with a name, as Choices gives it. Letter case does not matter.
func (s *Service) Named(name string) (Choice, error) {
	list, err := s.Choices()
	if err != nil {
		return Choice{}, err
	}
	var found []Choice
	names := make([]string, len(list))
	for i, c := range list {
		names[i] = fmt.Sprintf("%q", c.Name)
		if strings.EqualFold(c.Name, name) {
			found = append(found, c)
		}
	}
	switch {
	case len(list) == 0:
		return Choice{}, errors.New("There is no organization.")
	case len(found) != 1:
		return Choice{}, fmt.Errorf("There is no organization %q. There are: %s.", name, strings.Join(names, ", "))
	}
	return found[0], nil
}

// shownLocked reads it once. A file that makes no sense counts as none, and then the first one is shown.
func (s *Service) shownLocked() shown {
	if !s.shownLoaded && s.cfg.Shown != nil {
		s.shownLoaded = true
		if body, err := s.cfg.Shown.Read(); err == nil && json.Unmarshal(body, &s.shown) != nil {
			s.shown = shown{}
		}
	}
	return s.shown
}
