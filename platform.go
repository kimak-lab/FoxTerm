package main

import (
	"bytes"
	"cmp"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"foxterm/internal/pty"
	"foxterm/internal/session"
)

// setupEnv makes up for what macOS leaves out for an app that is opened from the Finder or the Dock:
// the PATH that the user's shell sets up, and the character encoding.
func setupEnv() {
	if runtime.GOOS != "darwin" {
		return
	}
	if cmp.Or(os.Getenv("LC_ALL"), os.Getenv("LC_CTYPE"), os.Getenv("LANG")) == "" {
		os.Setenv("LC_CTYPE", "UTF-8")
	}
	const launchd = 1
	if os.Getppid() != launchd {
		return // opened from a terminal or by an agent, with their environment
	}
	if path := shellPath(session.DefaultShell(os.Environ())); path != "" {
		os.Setenv("PATH", path)
	}
}

// shellPath asks a new login shell for its PATH. It returns "" if the shell does not answer in time.
func shellPath(shell string) string {
	// The marks tell the PATH from anything else that the user's setup prints. They start with a
	// character that cannot be part of the variable name.
	const mark = "<foxterm>"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, shell, "-ilc", `printf "%s" "`+mark+`$PATH`+mark+`"`)
	cmd.WaitDelay = time.Second
	var out bytes.Buffer
	cmd.Stdout = &out
	if _, err := pty.StartTree(cmd); err != nil {
		return ""
	}
	_ = cmd.Wait()
	parts := strings.Split(out.String(), mark)
	if len(parts) != 3 {
		return ""
	}
	return parts[1]
}

// setMenu replaces the default menu of macOS, which has items such as Reload. The Edit menu is what
// makes Cmd+C and Cmd+V work. The other systems show no menu.
func setMenu(app *application.App) {
	if runtime.GOOS != "darwin" {
		return
	}
	menu := app.NewMenu()
	for _, role := range []application.Role{application.AppMenu, application.EditMenu, application.WindowMenu} {
		menu.AddRole(role)
	}
	app.Menu.SetApplicationMenu(menu)
}

// findProgram looks up an AI CLI, or the program in the env variable if it is set. It also looks
// in the usual install locations, because the PATH of a desktop app is often shorter than the
// PATH of a terminal.
func findProgram(env, program string) string {
	name := cmp.Or(os.Getenv(env), program)
	if path, err := exec.LookPath(name); err == nil {
		return path
	}
	if name == program {
		for _, folder := range programFolders() {
			// On Windows, this also tries the extensions of programs.
			if path, err := exec.LookPath(filepath.Join(folder, program)); err == nil {
				return path
			}
		}
	}
	return name
}

func programFolders() []string {
	var folders []string
	if home, err := os.UserHomeDir(); err == nil {
		folders = append(folders, filepath.Join(home, ".local", "bin"))
	}
	switch runtime.GOOS {
	case "darwin":
		folders = append(folders, "/opt/homebrew/bin", "/usr/local/bin")
	case "windows":
		if local := os.Getenv("LOCALAPPDATA"); local != "" {
			folders = append(folders, filepath.Join(local, "Programs", "OpenAI", "Codex", "bin"))
		}
		if roaming := os.Getenv("APPDATA"); roaming != "" {
			folders = append(folders, filepath.Join(roaming, "npm"))
		}
	}
	return folders
}

// programsFolder is where the file picker for programs opens.
func programsFolder() string {
	switch runtime.GOOS {
	case "darwin":
		return "/usr/local/bin"
	case "windows":
		return os.Getenv("ProgramFiles")
	}
	return "/usr/bin"
}
