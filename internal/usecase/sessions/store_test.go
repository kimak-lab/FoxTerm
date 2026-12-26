package sessions

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"foxterm/internal/infra/storage"
)

func openStore(t *testing.T, store string) *Manager {
	t.Helper()
	m, err := NewManager(Config{Ports: ports, Store: storage.File(store)})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// What the user allows for a project is saved with its ID, so the ID must stay the same, and must
// never be the one of a project that was removed.
func TestProjectKeepsID(t *testing.T) {
	store := filepath.Join(t.TempDir(), "projects.json")
	m := openStore(t, store)
	folder := t.TempDir()
	p, err := m.CreateProject("shop", folder)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.CreateProject("blog", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	m = openStore(t, store)
	if got := m.Projects(); len(got) != 2 || got[0].ID != p.ID || got[1].ID == p.ID {
		t.Fatalf("%+v", got)
	}
	if _, err := m.RenameProject(p.ID, "store"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ChangeProjectFolder(p.ID, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	m = openStore(t, store)
	if got := m.Projects()[0]; got.ID != p.ID || got.Name != "store" {
		t.Fatalf("%+v", got)
	}

	if err := m.RemoveProject(p.ID); err != nil {
		t.Fatal(err)
	}
	again, err := m.CreateProject("shop", folder)
	if err != nil || again.ID == p.ID {
		t.Errorf("a new project has the ID of the removed one: %+v %v", again, err)
	}
}

// Files of earlier versions have no IDs, and one edited by hand can have the same ID twice.
func TestMissingProjectIDs(t *testing.T) {
	store := filepath.Join(t.TempDir(), "projects.json")
	const body = `{"projects": [
		{"name": "a", "path": "/a", "terminals": []},
		{"name": "b", "path": "/b", "terminals": [], "id": "X"},
		{"name": "c", "path": "/c", "terminals": [], "id": "X"}]}`
	if err := os.WriteFile(store, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	first := openStore(t, store).Projects()
	if len(first) != 3 || first[0].ID == "" || first[1].ID != "X" || first[2].ID == "X" || first[2].ID == first[0].ID {
		t.Fatalf("%+v", first)
	}
	// They are saved right away, not only once something else changes.
	var file savedFile
	if saved, err := os.ReadFile(store); err != nil || json.Unmarshal(saved, &file) != nil || file.Projects[0].ID != first[0].ID {
		t.Fatalf("%v %+v", err, file)
	}
	for i, p := range openStore(t, store).Projects() {
		if p.ID != first[i].ID {
			t.Errorf("%s has another ID", p.Name)
		}
	}
}
