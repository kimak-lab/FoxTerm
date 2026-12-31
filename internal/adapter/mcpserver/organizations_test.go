package mcpserver

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"

	"foxterm/internal/adapter/control"
	"foxterm/internal/domain/session"
	choice "foxterm/internal/domain/shown" // window_test.go has a shown of its own
	"foxterm/internal/infra/socket"
)

type fakeOrganizations struct {
	shown string
	homes map[string]string
	// terminals are the ones that agents wanted to show.
	terminals chan string
}

func (f *fakeOrganizations) ShowTerminal(projectID, name string, maximize bool) {
	f.terminals <- fmt.Sprintf("%s %s %t", projectID, name, maximize)
}

func (f *fakeOrganizations) Organizations() ([]choice.Organization, error) {
	return []choice.Organization{{Name: "Personal", Shown: f.shown == "Personal"}, {Name: "Acme Inc.", Shown: f.shown == "Acme Inc."}}, nil
}

func (f *fakeOrganizations) ShowOrganization(name string) (choice.Organization, error) {
	if name != "Acme Inc." {
		return choice.Organization{}, errors.New("There is no organization like that.")
	}
	f.shown = name
	return choice.Organization{Name: name, Shown: true}, nil
}

func (f *fakeOrganizations) OrganizationOf(projectID string) string { return f.homes[projectID] }

// Only sessions of an AI CLI can be shown: an agent does not even learn that there is a shell.
func TestShow(t *testing.T) {
	h := newHarness(t)
	dir, err := os.MkdirTemp("", "aci") // short, as in newHarness
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	address := filepath.Join(dir, "s")
	l, ok, err := socket.Listen(address)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	t.Cleanup(func() { l.Close() })
	window := &fakeOrganizations{terminals: make(chan string, 10)}
	go control.Serve(l, h.manager, nil, window, nil, nil, func() { t.Error("the window came to the front") })
	h.mcp = connect(t, control.NewClient(address), false)

	h.want(`status: idle`, "start", args{"name": "a", "cwd": folder(t, "shop")})
	id := h.manager.Projects()[0].ID
	if _, err := h.manager.Start(session.StartOptions{ProjectID: id, Kind: session.Shell}); err != nil {
		t.Fatal(err)
	}
	h.want(`^session: shop/a\nstatus: idle\n`, "show", args{"name": "shop/a"})
	h.want(`^session: shop/a\n`, "show", args{"name": "shop/a", "maximize": true})
	h.deny("show", args{"name": "shop/shell"})
	h.deny("show", args{"name": "shop/missing"})
	close(window.terminals)
	var got []string
	for s := range window.terminals {
		got = append(got, s)
	}
	if want := []string{id + " a false", id + " a true"}; !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
}

func TestOrganizations(t *testing.T) {
	h := newHarness(t)
	dir, err := os.MkdirTemp("", "aci") // short, as in newHarness
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	address := filepath.Join(dir, "s")
	l, ok, err := socket.Listen(address)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	t.Cleanup(func() { l.Close() })
	path := t.TempDir()
	shop, err := h.manager.CreateProject("shop", path)
	if err != nil {
		t.Fatal(err)
	}
	go control.Serve(l, h.manager, nil, &fakeOrganizations{shown: "Personal", homes: map[string]string{shop.ID: "Acme Inc."}}, nil, nil, func() {})
	h.mcp = connect(t, control.NewClient(address), false)

	h.want(`^Personal\tshown\nAcme Inc\.$`, "list_organizations", nil)
	// The name of an organization is not the name of a session, so it can have any character.
	h.want(`^The window now shows: Acme Inc\.$`, "switch_organization", map[string]any{"name": "Acme Inc."})
	h.want(`^Personal\nAcme Inc\.\tshown$`, "list_organizations", nil)
	h.deny("switch_organization", map[string]any{"name": "Globex"})

	h.want(`^shop\t`+regexp.QuoteMeta(shop.Path)+`\tAcme Inc\.$`, "list_projects", nil)
}
