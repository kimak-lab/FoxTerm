package mcpserver

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"foxterm/internal/adapter/control"
	choice "foxterm/internal/domain/shown" // window_test.go has a shown of its own
	"foxterm/internal/infra/socket"
)

type fakeOrganizations struct {
	shown string
	homes map[string]string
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
	go control.Serve(l, h.manager, nil, &fakeOrganizations{shown: "Personal", homes: map[string]string{shop.ID: "Acme Inc."}}, func() {})
	h.mcp = connect(t, control.NewClient(address), false)

	h.want(`^Personal\tshown\nAcme Inc\.$`, "list_organizations", nil)
	// The name of an organization is not the name of a session, so it can have any character.
	h.want(`^The window now shows: Acme Inc\.$`, "switch_organization", map[string]any{"name": "Acme Inc."})
	h.want(`^Personal\nAcme Inc\.\tshown$`, "list_organizations", nil)
	h.deny("switch_organization", map[string]any{"name": "Globex"})

	h.want(`^shop\t`+regexp.QuoteMeta(shop.Path)+`\tAcme Inc\.$`, "list_projects", nil)
}
