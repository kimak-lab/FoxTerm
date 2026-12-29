package orgs

import (
	"testing"

	"foxterm/internal/domain/org"
	"foxterm/protocol/api"
)

func TestShown(t *testing.T) {
	s := &Service{cfg: Config{Refuse: func() error { return nil }}, loaded: true, membershipsLoaded: true}
	s.accounts = []org.Account{{ID: "a", Address: "https://one.example.com"}, {ID: "b", Address: "https://two.example.com"}}
	of := func(account, id, name string) *membership {
		return &membership{Account: account, Org: api.Organization{ID: id, Name: name}}
	}
	s.memberships = []*membership{of("a", "1", "Personal"), of("a", "2", "Acme"), of("b", "1", "Acme")}

	shownName := func() (name string) {
		list, err := s.Choices()
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range list {
			if c.Shown {
				name += c.Name
			}
		}
		return name
	}
	if got := shownName(); got != "Personal" {
		t.Errorf("the first one: %q", got)
	}
	if c, err := s.ShowNamed("acme · TWO.example.com"); err != nil || c.Account != "b" || !c.Shown {
		t.Error(c, err)
	}
	if got := shownName(); got != "Acme · two.example.com" {
		t.Errorf("%q", got)
	}
	// Two have this name.
	if _, err := s.ShowNamed("Acme"); err == nil {
		t.Error("guessed which one")
	}
	if s.Show("a", "9") == nil {
		t.Error("showed one that the user is not in")
	}
	// The user has left it.
	s.memberships = s.memberships[:2]
	if got := shownName(); got != "Personal" {
		t.Errorf("after leaving: %q", got)
	}
}
