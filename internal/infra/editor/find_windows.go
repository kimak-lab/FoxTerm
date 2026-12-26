package editor

import (
	"fmt"
	"path/filepath"
	"strings"

	"foxterm/internal/domain/editor"
)

// candidates are the editors of Windows. They are only looked for where their installers put them, not in PATH,
// which has scripts for them: for one user in the first folder, and for all users in the second one.
func candidates(_ string, getenv func(string) string) []candidate {
	one := func(id editor.ID, program string) candidate {
		c := candidate{id: id}
		if folder := getenv("LOCALAPPDATA"); filepath.IsAbs(folder) {
			c.paths = append(c.paths, filepath.Join(folder, "Programs", program))
		}
		if folder := getenv("ProgramFiles"); filepath.IsAbs(folder) {
			c.paths = append(c.paths, filepath.Join(folder, program))
		}
		return c
	}
	return []candidate{
		one(editor.VSCode, `Microsoft VS Code\Code.exe`),
		one(editor.Cursor, `cursor\Cursor.exe`),
		one(editor.Zed, `Zed\bin\zed.exe`),
	}
}

func isOther(editor.ID, string) bool { return false }

// checkSystem only accepts an .exe file. A script would run through cmd.exe, which reads a path as part of the
// command.
func checkSystem(path string) error {
	if !strings.EqualFold(filepath.Ext(path), ".exe") {
		return fmt.Errorf("The editor must be an .exe file: %s", path)
	}
	return nil
}
