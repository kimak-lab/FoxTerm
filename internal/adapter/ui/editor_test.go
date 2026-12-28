package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"foxterm/internal/adapter/remote/client"
	"foxterm/internal/domain/editor"
	"foxterm/internal/domain/files"
	"foxterm/internal/domain/session"
	"foxterm/internal/domain/settings"
	localfiles "foxterm/internal/infra/files"
	localsettings "foxterm/internal/infra/settings"
)

// fakeEditors has Zed and Cursor, and records what is opened.
type fakeEditors struct {
	opened []string
	fails  error
}

func (f *fakeEditors) Find(map[editor.ID]string, ...string) []editor.Editor {
	return []editor.Editor{{ID: editor.VSCode}, {ID: editor.Cursor, Path: "/bin/cursor"}, {ID: editor.Zed, Path: "/bin/zed"}}
}

func (f *fakeEditors) Open(e editor.Editor, args []string) error {
	f.opened = append([]string{e.Path}, args...)
	return f.fails
}

func (f *fakeEditors) Locate(dir, path string, folder bool) (string, error) {
	return localfiles.Locate(dir, path, folder)
}

func TestOpenInEditor(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "lib"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lib", "a.go"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	fake := &fakeEditors{}
	last := map[string]editor.ID{}
	errGone := errors.New("gone")
	var refused error
	var allowed []string
	s := &EditorService{
		editors: fake, avoid: func() []string { return []string{dir} }, chosen: func() map[editor.ID]string { return nil },
		folder: func(id string) (string, error) {
			if id != "shop" {
				return "", errGone
			}
			return dir, nil
		},
		computer: func(id string) (client.State, error) {
			switch id {
			case "pc":
				return client.State{Editors: true, Projects: []session.Project{{ID: "pc:api", Path: "/src/api"}, {ID: "pc:bad", Path: "~/x"}}}, nil
			case "odd":
				return client.State{Projects: []session.Project{{ID: "odd:api", Path: "/src/api"}}}, nil
			}
			return client.State{}, errGone
		},
		check: func(context.Context, string) error { return refused },
		allow: func(id string, e editor.ID) (func(), error) {
			allowed = append(allowed, id+" "+string(e))
			return func() { allowed = nil }, nil
		},
		used: func(computer string, id editor.ID) { last[computer] = id },
	}

	for name, c := range map[string]struct {
		request OpenRequest
		want    []string
	}{
		"project":        {OpenRequest{Editor: editor.Zed, ProjectID: "shop"}, []string{"/bin/zed", "-n", dir}},
		"folder":         {OpenRequest{Editor: editor.Zed, ProjectID: "shop", Path: "lib", Folder: true}, []string{"/bin/zed", "-n", filepath.Join(dir, "lib")}},
		"file":           {OpenRequest{Editor: editor.Zed, ProjectID: "shop", Path: "lib/a.go", Line: 4}, []string{"/bin/zed", "-n", dir, filepath.Join(dir, "lib", "a.go") + ":4:1"}},
		"remote project": {OpenRequest{Editor: editor.Zed, ProjectID: "pc:api"}, []string{"/bin/zed", "-n", "ssh://foxterm-pc/src/api"}},
		"remote folder":  {OpenRequest{Editor: editor.Zed, ProjectID: "pc:api", Path: "lib", Folder: true}, []string{"/bin/zed", "-n", "ssh://foxterm-pc/src/api/lib"}},
		"remote file":    {OpenRequest{Editor: editor.Zed, ProjectID: "pc:api", Path: "lib/a.go", Line: 4, Column: 2}, []string{"/bin/zed", "-n", "ssh://foxterm-pc/src/api", "ssh://foxterm-pc/src/api/lib/a.go:4:2"}},
	} {
		if err := s.Open(t.Context(), c.request); err != nil || !slices.Equal(fake.opened, c.want) {
			t.Errorf("%s:\n got %q %v\nwant %q", name, fake.opened, err, c.want)
		}
	}
	if len(allowed) != 3 || allowed[0] != "pc zed" {
		t.Errorf("allowed %q", allowed)
	}
	if len(last) != 2 || last[""] != editor.Zed || last["pc"] != editor.Zed {
		t.Errorf("remembered %q", last)
	}

	clear(last)
	for name, c := range map[string]struct {
		request OpenRequest
		want    error
	}{
		"not installed":         {OpenRequest{Editor: editor.VSCode, ProjectID: "shop"}, editor.ErrNone},
		"unknown editor":        {OpenRequest{Editor: "/bin/sh", ProjectID: "shop"}, editor.ErrNone},
		"project that is gone":  {OpenRequest{Editor: editor.Zed, ProjectID: "old"}, errGone},
		"outside":               {OpenRequest{Editor: editor.Zed, ProjectID: "shop", Path: "../x", Folder: true}, files.ErrPath},
		"computer that is gone": {OpenRequest{Editor: editor.Zed, ProjectID: "old:api"}, errGone},
		"no such project there": {OpenRequest{Editor: editor.Zed, ProjectID: "pc:old"}, nil},
		"outside there":         {OpenRequest{Editor: editor.Zed, ProjectID: "pc:api", Path: "a/../../x"}, nil},
		"bad folder there":      {OpenRequest{Editor: editor.Zed, ProjectID: "pc:bad"}, nil},
		"editors are off":       {OpenRequest{Editor: editor.Zed, ProjectID: "odd:api"}, nil},
	} {
		fake.opened = nil
		if err := s.Open(t.Context(), c.request); err == nil || c.want != nil && !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
		if fake.opened != nil {
			t.Errorf("%s: opened %q", name, fake.opened)
		}
	}
	if len(allowed) != 3 {
		t.Errorf("allowed %q", allowed)
	}
	refused = errGone
	if err := s.Open(t.Context(), OpenRequest{Editor: editor.Zed, ProjectID: "pc:api"}); !errors.Is(err, errGone) || len(allowed) != 3 {
		t.Error("opened although the other computer refuses", err)
	}
	refused, fake.fails = nil, errGone
	if err := s.Open(t.Context(), OpenRequest{Editor: editor.Zed, ProjectID: "pc:api"}); !errors.Is(err, errGone) || allowed != nil {
		t.Error("the editor may still connect", err, allowed)
	}
	if err := s.Open(t.Context(), OpenRequest{Editor: editor.Zed, ProjectID: "shop"}); !errors.Is(err, errGone) {
		t.Error(err)
	}
	if len(last) != 0 {
		t.Errorf("remembered what did not open: %q", last)
	}
}

func TestKeepEditor(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	prefs := loadSettings(localsettings.System(path))
	told := 0
	prefs.changed = func() { told++ }
	shown := prefs.get()
	prefs.keepEditor("", editor.Zed)
	prefs.keepEditor("pc", editor.Cursor)
	prefs.keepEditor("pc", editor.Cursor)
	if told != 2 {
		t.Errorf("told %d times", told)
	}
	if len(shown.Editors.Last) != 0 {
		t.Error("the settings that the page has were changed")
	}
	saved, err := localsettings.Load(path)
	want := map[string]editor.ID{"": editor.Zed, "pc": editor.Cursor}
	for _, s := range []settings.Settings{saved, prefs.get()} {
		if err != nil || len(s.Editors.Last) != 2 || s.Editors.Last[""] != want[""] || s.Editors.Last["pc"] != want["pc"] {
			t.Errorf("got %q %v", s.Editors.Last, err)
		}
	}
}
