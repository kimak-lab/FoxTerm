package browser

import (
	"fmt"
	"path/filepath"
	"strings"

	"foxterm/internal/domain/browser"
)

// candidates are the browsers of Windows, in the order of preference: Edge, which comes with Windows,
// is only used without Chrome and Brave. They are only looked for where their installers put them, not
// in PATH: for all users in the first two folders, and for one user in the last one.
func candidates(_ string, getenv func(string) string) []candidate {
	browser := func(name, program string) candidate {
		c := candidate{name: name}
		for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)", "LOCALAPPDATA"} {
			if folder := getenv(env); filepath.IsAbs(folder) {
				c.paths = append(c.paths, filepath.Join(folder, program))
			}
		}
		return c
	}
	return []candidate{
		browser("Google Chrome", `Google\Chrome\Application\chrome.exe`),
		browser("Brave", `BraveSoftware\Brave-Browser\Application\brave.exe`),
		browser("Microsoft Edge", `Microsoft\Edge\Application\msedge.exe`),
	}
}

func installOf(string) browser.Install { return browser.Regular }

// checkSystem only accepts an .exe file. A script would run through cmd.exe, which reads the address
// of a page as part of the command.
func checkSystem(path string) error {
	if !strings.EqualFold(filepath.Ext(path), ".exe") {
		return fmt.Errorf("The browser must be an .exe file: %s", path)
	}
	return nil
}
