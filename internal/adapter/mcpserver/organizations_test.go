package mcpserver

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"foxterm/internal/adapter/control"
	"foxterm/internal/domain/session"
	choice "foxterm/internal/domain/shown" // window_test.go has a shown of its own
	"foxterm/internal/infra/socket"
)

type fakeOrganizations struct {
	shown string
	homes map[string]string
	// full makes placing a project fail, as when it cannot be saved.
	full bool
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

func (f *fakeOrganizations) FindOrganization(name string) (choice.Organization, error) {
	all, _ := f.Organizations()
	for _, o := range all {
		if strings.EqualFold(o.Name, name) {
			return o, nil
		}
	}
	return choice.Organization{}, errors.New("There is no organization like that.")
}

func (f *fakeOrganizations) OrganizationOf(projectID string) string { return f.homes[projectID] }

func (f *fakeOrganizations) PlaceProject(projectID, organization string) error {
	if f.full {
		return errors.New("The disk is full.")
	}
	if f.homes != nil {
		f.homes[projectID] = organization
	}
	return nil
}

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
	go control.Serve(l, h.manager, nil, nil, window, nil, nil, func() { t.Error("the window came to the front") })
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
	go control.Serve(l, h.manager, nil, nil, &fakeOrganizations{shown: "Personal", homes: map[string]string{shop.ID: "Acme Inc."}}, nil, nil, func() {})
	h.mcp = connect(t, control.NewClient(address), false)

	h.want(`^Personal\tshown\nAcme Inc\.$`, "list_organizations", nil)
	// The name of an organization is not the name of a session, so it can have any character.
	h.want(`^The window now shows: Acme Inc\.$`, "switch_organization", map[string]any{"name": "Acme Inc."})
	h.want(`^Personal\nAcme Inc\.\tshown$`, "list_organizations", nil)
	h.deny("switch_organization", map[string]any{"name": "Globex"})

	h.want(`^shop\t`+regexp.QuoteMeta(shop.Path)+`\tAcme Inc\.$`, "list_projects", nil)
}

// Whoever creates a project says which organization it belongs to, also if start does it.
func TestNewProjectNeedsOrganization(t *testing.T) {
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
	window := &fakeOrganizations{shown: "Personal", homes: map[string]string{}}
	go control.Serve(l, h.manager, nil, nil, window, nil, everyTool, func() {})
	h.mcp = connectWith(t, control.NewClient(address), false, false, everyTool)
	projects := func(want ...string) {
		t.Helper()
		got := []string{}
		for _, p := range h.manager.Projects() {
			got = append(got, p.Name+" "+window.homes[p.ID])
		}
		if !slices.Equal(got, want) {
			t.Fatalf("%q, want %q", got, want)
		}
	}

	tools, err := h.mcp.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		required, _ := tool.InputSchema.(map[string]any)["required"].([]any)
		if tool.Name == "create_project" && !slices.Contains(required, any("organization")) {
			t.Errorf("%v", required)
		}
	}

	shop, blog, docs := folder(t, "shop"), folder(t, "blog"), folder(t, "docs")
	for tool, a := range map[string]args{"create_project": {"path": shop}, "start": {"name": "a", "cwd": shop}, "shell_start": {"name": "a", "cwd": shop}} {
		a["organization"] = ""
		if text, isErr := h.call(tool, a); !isErr || !strings.Contains(text, `"Personal", "Acme Inc."`) {
			t.Errorf("%s: %s", tool, text)
		}
		a["organization"] = "Globex"
		h.deny(tool, a)
	}
	// As the MCP server of an earlier version, which has no argument for it.
	if _, body := post(t, address, "create-project", fmt.Appendf(nil, `{"cwd":%q}`, shop)); !strings.Contains(string(body), "reconnect") {
		t.Errorf("%s", body)
	}
	window.full = true
	h.deny("create_project", args{"path": shop, "organization": "Personal"})
	h.deny("start", args{"name": "a", "cwd": shop, "organization": "Personal"})
	window.full = false
	projects()

	h.want(`^project: shop\npath: [^\n]*\norganization: Acme Inc\.\n`, "create_project", args{"path": shop, "organization": "acme inc."})
	h.want(`^session: blog/a\n`, "start", args{"name": "a", "cwd": blog, "organization": "Acme Inc."})
	projects("shop Acme Inc.", "blog Acme Inc.")
	// There is a project now, which stays where it is.
	h.want(`^session: shop/a\n`, "start", args{"name": "a", "cwd": shop, "organization": ""})
	h.want(`^session: shop/b\n`, "start", args{"name": "b", "cwd": shop, "organization": "Acme Inc."})
	h.deny("start", args{"name": "c", "cwd": shop, "organization": "Personal"})
	// A session that does not start leaves no project behind.
	if _, err := control.NewClient(address).Start(t.Context(), session.StartOptions{Name: "Bad Name", Cwd: docs}, "Personal"); err == nil {
		t.Error("started with a bad name")
	}
	projects("shop Acme Inc.", "blog Acme Inc.")
}
