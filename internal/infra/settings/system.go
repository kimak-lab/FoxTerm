package settings

import (
	"cmp"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"foxterm/internal/domain/browser"
	"foxterm/internal/domain/settings"
	"foxterm/internal/infra/agentcli"
	localbrowser "foxterm/internal/infra/browser"
	"foxterm/internal/infra/procenv"
)

// System keeps the settings in the file with this path, and finds the programs of this computer.
type System string

func (s System) Load() (settings.Settings, error) { return Load(string(s)) }

func (s System) Save(next settings.Settings) error { return Save(string(s), next) }

func (System) Check(s, old settings.Settings) error { return Check(s, old) }

func (System) Fonts(ctx context.Context) ([]string, error) { return Fonts(ctx) }

func (System) Browsers(avoid ...string) []browser.Browser { return localbrowser.Find(avoid...) }

func (System) SelectBrowser(chosen string, found []browser.Browser) (browser.Browser, error) {
	return localbrowser.Select(chosen, found)
}

func (System) Programs(browsers []browser.Browser) settings.Programs {
	// Without a browser that can be used, there is none.
	chosen, _ := localbrowser.Select("", browsers)
	return settings.Programs{
		Claude:  findProgram(procenv.ClaudeBinEnv, "claude"),
		Codex:   findProgram(procenv.CodexBinEnv, "codex"),
		Shell:   agentcli.DefaultShell(os.Environ()),
		Browser: chosen.Path,
	}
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

// Locale is the tag of the language of this system, such as "id_ID.UTF-8".
func (System) Locale() string { return systemLocale() }

func (System) ProgramsFolder() string {
	switch runtime.GOOS {
	case "darwin":
		return "/usr/local/bin"
	case "windows":
		return os.Getenv("ProgramFiles")
	}
	return "/usr/bin"
}
