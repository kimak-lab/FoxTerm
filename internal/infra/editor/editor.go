// Package editor finds the editors that FoxTerm can open projects in, and starts them. Agents must not use it: it
// runs a program, which only the user may choose and start.
//
// Looking for an editor never runs one.
package editor

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"foxterm/internal/domain/editor"
	"foxterm/internal/infra/files"
	"foxterm/internal/infra/procenv"
	"foxterm/internal/infra/programs"
)

// earlyExit is how long Open waits for an editor that cannot run to say so. The commands of editors end by
// themselves once a window opens, so only one that hangs takes this long. Only tests change it.
var earlyExit = 2 * time.Second

// candidate is one editor that FoxTerm knows.
type candidate struct {
	id editor.ID
	// commands are looked up in PATH, after the paths.
	commands []string
	// paths are the usual places of its program, the best first.
	paths []string
}

// System is the editors of this computer. Env is the environment of the app.
type System struct{ Env []string }

// Find returns all editors that FoxTerm knows, with the program of each one that is on this computer. chosen are
// the programs in the settings: no other one stands in for one that cannot be run. The avoid folders are the ones
// of the projects, see programs.InPath.
func (s System) Find(chosen map[editor.ID]string, avoid ...string) []editor.Editor {
	getenv := func(name string) string { return procenv.Lookup(s.Env, name) }
	found := find(candidates("", getenv), chosen, getenv("PATH"), avoid)
	for i, e := range found {
		found[i].RemoteNote = remoteNote(e.ID, home(getenv))
	}
	return found
}

func find(list []candidate, chosen map[editor.ID]string, pathList string, avoid []string) []editor.Editor {
	found := []editor.Editor{}
	for _, c := range list {
		e := editor.Editor{ID: c.id, Name: c.id.Name()}
		if path := chosen[c.id]; path != "" {
			if Check(path) == nil {
				e.Path = path
			}
		} else {
			usable := func(path string) bool { return Check(path) == nil && !isOther(c.id, path) }
			paths := slices.Concat(c.paths, programs.InPath(c.commands, pathList, avoid))
			if i := slices.IndexFunc(paths, usable); i >= 0 {
				e.Path = paths[i]
			}
		}
		found = append(found, e)
	}
	return found
}

// Check reports why the program that the user names cannot be used as an editor.
func Check(path string) error {
	if !filepath.IsAbs(path) {
		return fmt.Errorf("The program must be an absolute path: %s", path)
	}
	if !programs.Runnable(path) {
		return fmt.Errorf("This is not a program that can be run: %s", path)
	}
	return checkSystem(path)
}

// Open starts e with the arguments from editor.Arguments. The editor belongs to the user: it keeps running when
// FoxTerm ends, and FoxTerm never stops it.
func (s System) Open(e editor.Editor, args []string) error {
	return programs.Launch(e.Name, e.Path, args, environment(s.Env), earlyExit)
}

// Locate returns the whole path of a file or folder of the project in dir, if the files panel could show it.
func (System) Locate(dir, path string, folder bool) (string, error) {
	return files.Locate(dir, path, folder)
}

// inherited are variables of a terminal in VS Code or Cursor. With them, their commands talk to the window of that
// terminal, or run as another program, instead of opening a window.
var inherited = []string{"VSCODE_IPC_HOOK_CLI", "VSCODE_IPC_HOOK", "VSCODE_PID", "ELECTRON_RUN_AS_NODE"}

func environment(env []string) []string {
	return slices.DeleteFunc(procenv.ShellEnv(env), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return slices.Contains(inherited, name)
	})
}

// home returns the home folder, or "".
func home(getenv func(string) string) string {
	for _, name := range []string{"HOME", "USERPROFILE"} {
		if folder := getenv(name); filepath.IsAbs(folder) {
			return folder
		}
	}
	return ""
}

// remoteNote is what the user should know before the editor opens a project of another computer.
func remoteNote(id editor.ID, home string) string {
	switch id {
	case editor.VSCode:
		if home == "" || hasRemoteSSH(filepath.Join(home, ".vscode", "extensions")) {
			return ""
		}
		return "Needs the Remote - SSH extension, which was not found."
	case editor.Cursor:
		return "May do nothing while Cursor is already open."
	}
	return ""
}

// hasRemoteSSH reports whether the folder has the extension of VS Code for projects on other computers. Its name
// comes before a version, unlike that of Remote - SSH: Editing Configuration Files, which starts the same.
func hasRemoteSSH(folder string) bool {
	entries, err := os.ReadDir(folder)
	return err == nil && slices.ContainsFunc(entries, func(e os.DirEntry) bool {
		version, ok := strings.CutPrefix(e.Name(), "ms-vscode-remote.remote-ssh-")
		return ok && version != "" && version[0] >= '0' && version[0] <= '9'
	})
}
