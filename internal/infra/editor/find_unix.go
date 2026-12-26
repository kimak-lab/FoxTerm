//go:build !windows

package editor

import (
	"os"
	"path/filepath"
	"strings"

	"foxterm/internal/domain/editor"
)

// candidates are the editors of Linux and macOS. root stands in for / in tests.
func candidates(root string, getenv func(string) string) []candidate {
	one := func(id editor.ID, app string, commands ...string) candidate {
		c := candidate{id: id, commands: commands}
		if folder := home(getenv); folder != "" {
			for _, command := range commands {
				c.paths = append(c.paths, filepath.Join(folder, ".local", "bin", command))
			}
		}
		for _, folder := range []string{"/usr/local/bin", "/usr/bin", "/snap/bin"} {
			for _, command := range commands {
				c.paths = append(c.paths, filepath.Join(root, folder, command))
			}
		}
		c.paths = append(c.paths, filepath.Join(root, "/Applications", app))
		return c
	}
	return []candidate{
		one(editor.VSCode, "Visual Studio Code.app/Contents/Resources/app/bin/code", "code"),
		one(editor.Cursor, "Cursor.app/Contents/Resources/app/bin/cursor", "cursor"),
		// Some packages call it zeditor, because of the other zed.
		one(editor.Zed, "Zed.app/Contents/MacOS/cli", "zeditor", "zed"),
	}
}

// zfs has the settings of the ZFS Event Daemon, which is called zed too.
var zfs = "/etc/zfs/zed.d"

// isOther reports whether the program only has the same name as the editor.
func isOther(id editor.ID, path string) bool {
	if id != editor.Zed || filepath.Base(path) != "zed" {
		return false
	}
	if filepath.Base(filepath.Dir(path)) == "sbin" {
		return true
	}
	_, err := os.Stat(zfs)
	return err == nil && strings.HasPrefix(path, "/usr/bin/")
}

func checkSystem(string) error { return nil }
