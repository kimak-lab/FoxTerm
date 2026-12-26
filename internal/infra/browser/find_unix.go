//go:build !windows

package browser

import (
	"errors"
	"path/filepath"
	"strings"

	"foxterm/internal/domain/browser"
	"foxterm/internal/infra/programs"
)

// candidates are the browsers of Linux, in the order of preference. root stands in for / in tests.
func candidates(root string, getenv func(string) string) []candidate {
	system := func(path string) string { return filepath.Join(root, "/", path) }
	flatpaks := []string{system("/var/lib/flatpak/exports/bin")}
	data := getenv("XDG_DATA_HOME")
	if home := getenv("HOME"); !filepath.IsAbs(data) && filepath.IsAbs(home) {
		data = filepath.Join(home, ".local", "share")
	}
	if filepath.IsAbs(data) {
		flatpaks = append(flatpaks, filepath.Join(data, "flatpak", "exports", "bin"))
	}
	// The places of packages come first. A snap and a Flatpak come last, as they are not supported.
	browser := func(name, app string, commands, paths, snaps []string) candidate {
		c := candidate{name: name, commands: commands}
		for _, path := range paths {
			c.paths = append(c.paths, system(path))
		}
		for _, path := range snaps {
			c.paths = append(c.paths, system(path))
		}
		for _, folder := range flatpaks {
			c.paths = append(c.paths, filepath.Join(folder, app))
		}
		return c
	}
	return []candidate{
		browser("Google Chrome", "com.google.Chrome",
			[]string{"google-chrome-stable", "google-chrome"},
			[]string{
				"/usr/local/bin/google-chrome-stable", "/usr/local/bin/google-chrome",
				"/usr/bin/google-chrome-stable", "/usr/bin/google-chrome",
				"/opt/google/chrome/google-chrome",
			}, nil),
		browser("Brave", "com.brave.Browser",
			[]string{"brave-browser-stable", "brave-browser", "brave"},
			[]string{
				"/usr/local/bin/brave-browser", "/usr/bin/brave-browser-stable", "/usr/bin/brave-browser",
				"/usr/bin/brave", "/opt/brave.com/brave/brave-browser",
			},
			[]string{"/snap/bin/brave", "/var/lib/snapd/snap/bin/brave"}),
	}
}

// installOf tells a snap and a Flatpak from where the program is, or what it links to: each command
// of a snap links to the snap program itself.
func installOf(path string) browser.Install {
	for _, p := range []string{path, programs.Resolve(path)} {
		switch {
		case strings.Contains(p, "/flatpak/"):
			return browser.Flatpak
		case strings.Contains(p, "/snap/") || filepath.Base(p) == "snap":
			return browser.Snap
		}
	}
	return browser.Regular
}

func checkSystem(path string) error {
	if installOf(path) != browser.Regular {
		return errors.New("FoxTerm cannot use a browser from Snap or Flatpak, because its sandbox cannot reach the profiles that FoxTerm keeps.")
	}
	return nil
}
