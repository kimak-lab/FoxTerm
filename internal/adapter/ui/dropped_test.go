package ui

import (
	"path/filepath"
	"slices"
	"testing"

	"foxterm/internal/domain/session"
)

func TestDropped(t *testing.T) {
	projects := []session.Project{
		{ID: "p1", Terminals: []session.Info{{ID: "idle", Kind: session.Claude, Status: session.Idle}}},
		{ID: "p2", Terminals: []session.Info{
			{ID: "shell", Kind: session.Shell, Status: session.Running},
			{ID: "asks", Kind: session.Codex, Status: session.Permission},
			{ID: "ended", Kind: session.Shell, Status: session.Ended},
		}},
	}
	file := filepath.Join(t.TempDir(), "a.png")
	for _, c := range []struct {
		terminal string
		paths    []string
		ok       bool
	}{
		{"idle", []string{file}, true},
		{"shell", []string{file, file}, true},
		{"shell", []string{file, "a.png"}, false},
		{"shell", nil, false},
		{"asks", []string{file}, false},
		{"ended", []string{file}, false},
		{"gone", []string{file}, false},
		{"", []string{file}, false},
		{"desktop:idle", []string{file}, false},
	} {
		got := dropped(c.terminal, c.paths, projects)
		if got.Terminal != c.terminal {
			t.Errorf("%q: for %q", c.terminal, got.Terminal)
		}
		if (got.Error == "") != c.ok || c.ok && len(got.Texts) != len(c.paths) || !c.ok && got.Texts != nil {
			t.Errorf("%q, %q: %+v", c.terminal, c.paths, got)
		}
	}
	// Another computer can have a terminal with the ID of one here.
	remote := dropped("desktop:idle", []string{file}, append(slices.Clone(projects), session.Project{
		Terminals: []session.Info{{ID: "desktop:idle", Status: session.Idle}},
	}))
	if remote.Error == "" {
		t.Error("a terminal of another computer takes files")
	}
}
