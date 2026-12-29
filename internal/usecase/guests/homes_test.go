package guests

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"foxterm/internal/domain/access"
)

// two returns a store that knows two organizations of one account.
func two(t *testing.T, folder string) *Store {
	t.Helper()
	s := open(t, folder)
	for _, id := range []string{"acme", "globex"} {
		o := newTeam(id)
		check(t, s.Learn("work", id, o.root.Raw, nil, o.list(1, 1, nil)))
	}
	return s
}

func TestHome(t *testing.T) {
	folder := t.TempDir()
	s := two(t, folder)
	acme, globex := Place{"work", "acme"}, Place{"work", "globex"}
	if s.Home("shop") != (Place{}) || len(s.Homes()) != 0 {
		t.Error("a project that nobody has moved belongs to an organization")
	}
	// Sharing decides for a project that belongs to none.
	check(t, s.Give(shop("work", "acme", "rani")))
	if s.Home("shop") != acme {
		t.Error("after sharing:", s.Home("shop"))
	}
	if err := s.Give(shop("work", "globex", "budi")); !errors.Is(err, errHome) {
		t.Error("shared with another organization:", err)
	}
	if again := open(t, folder); again.Home("shop") != acme {
		t.Error("after a restart:", again.Home("shop"))
	}

	// Moving it ends what was shared of it, and of no other project.
	other := shop("work", "acme", "rani")
	other.Project = "docs"
	check(t, s.Give(other))
	changes := 0
	s.cfg.OnChange = func() { changes++ }
	check(t, s.SetHome("shop", acme))
	if len(s.Grants()) != 2 || changes != 0 {
		t.Error("moving it to where it is has changed something")
	}
	check(t, s.SetHome("shop", globex))
	if g := s.Grants(); s.Home("shop") != globex || len(g) != 1 || g[0].Project != "docs" || changes == 0 {
		t.Error("after moving:", s.Home("shop"), g, changes)
	}
	check(t, s.Give(shop("work", "globex", "budi")))
	check(t, s.SetHome("shop", Place{}))
	if s.Home("shop") != (Place{}) || len(s.Shared("shop", "/src/shop")) != 0 {
		t.Error("it still belongs to one, or is shared")
	}
	for _, p := range []Place{{Account: "work"}, {Org: "acme"}} {
		if s.SetHome("shop", p) == nil {
			t.Error("moved to", p)
		}
	}
	if s.SetHome("", acme) == nil {
		t.Error("moved no project")
	}

	check(t, s.ForgetProject("docs"))
	if s.Home("docs") != (Place{}) || len(s.Grants()) != 0 {
		t.Error("a project that is gone:", s.Home("docs"), s.Grants())
	}
}

// Who is not in an organization anymore keeps the projects, which then belong to none.
func TestHomeEndsWithTheOrganization(t *testing.T) {
	folder := t.TempDir()
	s := two(t, folder)
	check(t, s.SetHome("shop", Place{"work", "acme"}))
	check(t, s.SetHome("docs", Place{"work", "globex"}))
	check(t, s.Forget("work", "globex"))
	if h := open(t, folder).Homes(); !slices.Equal(h, []Home{{Place{"work", "globex"}, "docs"}}) {
		t.Error("after leaving one:", h)
	}
	// Nothing else is left of the account.
	check(t, s.SetHome("shop", Place{"old", "acme"}))
	check(t, s.Only("work"))
	if h := s.Homes(); len(h) != 1 || h[0].Project != "docs" {
		t.Error("after an account is gone:", h)
	}
}

// Before projects had a home, one could be shared with several organizations.
func TestHomesOfAnOlderVersion(t *testing.T) {
	folder := t.TempDir()
	s := two(t, folder)
	// As that version did it.
	s.homes, s.cfg.Homes = nil, nil
	give := func(org, project string, left time.Duration) {
		g := shop("work", org, "rani")
		g.Project, g.Expires = project, time.Now().Add(left)
		check(t, s.change(false, func(list access.Grants) (access.Grants, error) { return append(list, g), nil }))
	}
	give("acme", "one", time.Hour)
	give("globex", "one", -time.Hour)
	give("acme", "both", time.Hour)
	give("globex", "both", time.Hour)
	give("globex", "over", -time.Hour)

	now := open(t, folder)
	if h := now.Homes(); !slices.Equal(h, []Home{{Place{"work", "acme"}, "one"}}) {
		t.Error(h)
	}
	if len(now.Grants()) != 5 {
		t.Error("something is not shared anymore")
	}
	// The user can still choose one for the others, and then only that one is left.
	check(t, now.SetHome("both", Place{"work", "globex"}))
	if g := now.Shared("both", "/src/shop"); len(g) != 1 || g[0].Org != "globex" {
		t.Error(g)
	}
	// This happens once: later, it is the user who decides.
	check(t, now.SetHome("one", Place{}))
	if again := open(t, folder); again.Home("one") != (Place{}) {
		t.Error("it came back")
	}
}

func TestHomesThatCannotBeKept(t *testing.T) {
	folder := t.TempDir()
	s := two(t, folder)
	check(t, s.SetHome("shop", Place{"work", "acme"}))
	file := filepath.Join(folder, "homes.json")
	check(t, os.WriteFile(file, []byte("{"), 0o600))
	s = open(t, folder)
	if len(s.Homes()) != 0 {
		t.Error("read from a file that makes no sense:", s.Homes())
	}
	// Without the home, nothing is shared.
	check(t, os.Remove(file))
	check(t, os.Mkdir(file, 0o700))
	check(t, os.WriteFile(filepath.Join(file, "x"), nil, 0o600))
	if s.Give(shop("work", "acme", "rani")) == nil || len(s.Grants()) != 0 || s.Home("shop") != (Place{}) {
		t.Error("shared a project whose organization cannot be kept")
	}
}
