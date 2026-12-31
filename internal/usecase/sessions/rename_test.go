package sessions_test

import (
	"reflect"
	"testing"

	"foxterm/internal/domain/session"
	"foxterm/internal/usecase/sessions"
)

// The user can rename every terminal in the app window, also a shell, which agents cannot even see.
func TestRenameTerminal(t *testing.T) {
	type renamed struct{ project, from, to string }
	var told []renamed
	a := newApp(t, func(c *sessions.Config) {
		c.OnRenamed = func(project, from, to string) { told = append(told, renamed{project, from, to}) }
	})
	shell, agent := a.open(session.Shell), a.open(session.Claude)
	tiles := func(names ...string) []session.Row {
		row := session.Row{Height: 100}
		for _, name := range names {
			row.Tiles = append(row.Tiles, session.Tile{Name: name, Width: 50})
		}
		return []session.Row{row}
	}
	if err := a.SetLayout(shell.ProjectID, tiles(agent.Name, shell.Name)); err != nil {
		t.Fatal(err)
	}

	if _, err := a.Rename(shell.Address(), "server"); err == nil {
		t.Error("an agent renamed a shell")
	}
	got, err := a.RenameTerminal(shell.ID, "server")
	if err != nil || got.ID != shell.ID || got.Name != "server" || got.Status != session.Running {
		t.Fatal(got, err)
	}
	if got, err := a.RenameTerminal(agent.ID, "api"); err != nil || got.Name != "api" {
		t.Fatal(got, err)
	}
	if got := a.Projects()[0].Layout; !reflect.DeepEqual(got, tiles("api", "server")) {
		t.Errorf("layout: %+v", got)
	}
	want := []renamed{{shell.ProjectID, shell.Name, "server"}, {shell.ProjectID, agent.Name, "api"}}
	if !reflect.DeepEqual(told, want) {
		t.Errorf("told: %+v", told)
	}

	for _, name := range []string{"api", "", "Server", "a/b"} {
		if _, err := a.RenameTerminal(shell.ID, name); err == nil {
			t.Errorf("renamed to %q", name)
		}
	}
	if _, err := a.RenameTerminal("missing", "x"); err == nil {
		t.Error("renamed a terminal that is not there")
	}
	a.enter(got, "echo still-here")
}
