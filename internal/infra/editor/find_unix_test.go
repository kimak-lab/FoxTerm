//go:build !windows

package editor

import (
	"path/filepath"
	"testing"

	"foxterm/internal/domain/editor"
)

func TestZedIsNotTheDaemonOfZFS(t *testing.T) {
	before := zfs
	t.Cleanup(func() { zfs = before })
	for _, c := range []struct {
		id        editor.ID
		path      string
		with, not bool
	}{
		{editor.Zed, "/usr/sbin/zed", true, true},
		{editor.Zed, "/usr/bin/zed", true, false},
		{editor.Zed, "/usr/bin/zeditor", false, false},
		{editor.Zed, "/home/me/.local/bin/zed", false, false},
		{editor.VSCode, "/usr/bin/code", false, false},
	} {
		zfs = t.TempDir()
		if got := isOther(c.id, c.path); got != c.with {
			t.Errorf("%s with ZFS: %t", c.path, got)
		}
		zfs = filepath.Join(zfs, "none")
		if got := isOther(c.id, c.path); got != c.not {
			t.Errorf("%s without ZFS: %t", c.path, got)
		}
	}
}

func TestUsualPlaces(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	list := func() map[editor.ID]string {
		out := map[editor.ID]string{}
		for _, e := range find(candidates(root, func(name string) string { return map[string]string{"HOME": home}[name] }), nil, "", nil) {
			out[e.ID] = e.Path
		}
		return out
	}
	if got := list(); got[editor.VSCode] != "" || got[editor.Cursor] != "" || got[editor.Zed] != "" {
		t.Errorf("got %q", got)
	}
	code := program(t, filepath.Join(root, "usr", "bin", "code"))
	cursor := program(t, filepath.Join(root, "Applications", "Cursor.app", "Contents", "Resources", "app", "bin", "cursor"))
	zed := program(t, filepath.Join(home, ".local", "bin", "zed"))
	if got := list(); got[editor.VSCode] != code || got[editor.Cursor] != cursor || got[editor.Zed] != zed {
		t.Errorf("got %q", got)
	}
}
