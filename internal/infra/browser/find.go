// Package browser finds the browsers that FoxTerm can open pages in, and keeps the profiles that it
// gives them. Agents must not use it: the path of the browser is a program that FoxTerm runs, which only
// the user may choose, and the profiles hold the logins of the user.
//
// Looking for a browser never runs one. Even one that is only asked for its version may open the
// profile of the user.
package browser

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"foxterm/internal/domain/browser"
	"foxterm/internal/infra/realpath"
)

// candidate is one browser that FoxTerm knows.
type candidate struct {
	name string
	// commands are looked up in PATH, after the paths.
	commands []string
	// paths are the usual places of its program, the best first.
	paths []string
}

// Find returns the browsers on this computer, at most one of each: the supported ones first, and in
// the order in which FoxTerm prefers them. It is empty, not an error, if there is none.
//
// The avoid folders are the ones of the projects. Agents can write there, so a program that PATH finds
// in one of them is not a browser of the user.
func Find(avoid ...string) []browser.Browser {
	return find(candidates("", os.Getenv), os.Getenv("PATH"), avoid)
}

func find(list []candidate, pathList string, avoid []string) []browser.Browser {
	found := []browser.Browser{}
	for _, c := range list {
		paths := slices.Clone(c.paths)
		// The paths from this index on are from PATH.
		fromPath := len(paths)
		for _, folder := range filepath.SplitList(pathList) {
			// A relative folder depends on where FoxTerm was started.
			if !filepath.IsAbs(folder) {
				continue
			}
			for _, command := range c.commands {
				paths = append(paths, filepath.Join(folder, command))
			}
		}
		var best *browser.Browser
		for i, path := range paths {
			if !filepath.IsAbs(path) || !runnable(path) || i >= fromPath && inAny(path, avoid) {
				continue
			}
			install := installOf(path)
			b := browser.Browser{Name: c.name, Path: path, Install: install, Supported: install == browser.Regular}
			if best == nil || b.Supported {
				best = &b
			}
			if b.Supported {
				break
			}
		}
		if best != nil {
			found = append(found, *best)
		}
	}
	slices.SortStableFunc(found, func(a, b browser.Browser) int {
		switch {
		case a.Supported == b.Supported:
			return 0
		case a.Supported:
			return -1
		}
		return 1
	})
	return found
}

// Check reports why the program that the user names cannot be used as the browser.
func Check(path string) error {
	if !filepath.IsAbs(path) {
		return fmt.Errorf("The program must be an absolute path: %s", path)
	}
	if !runnable(path) {
		return fmt.Errorf("This is not a program that can be run: %s", path)
	}
	return checkSystem(path)
}

// Select returns the browser to run: the one at chosen, which is the path in the settings, or else
// the first supported one of found. The chosen one is checked again, because it may have changed
// since the user chose it, and no other one stands in for it.
func Select(chosen string, found []browser.Browser) (browser.Browser, error) {
	if chosen != "" {
		if err := Check(chosen); err != nil {
			return browser.Browser{}, err
		}
		if i := slices.IndexFunc(found, func(b browser.Browser) bool { return b.Path == chosen }); i >= 0 {
			return found[i], nil
		}
		return browser.Browser{Name: filepath.Base(chosen), Path: chosen, Install: browser.Regular, Supported: true}, nil
	}
	if i := slices.IndexFunc(found, func(b browser.Browser) bool { return b.Supported }); i >= 0 {
		return found[i], nil
	}
	return browser.Browser{}, browser.ErrNone
}

// AgentsMayUse reports why agents may not have b, which the user can still open pages in. Microsoft
// Edge has not been tested with them yet, and by default it signs its profiles in with the account of
// Windows, which agents would then act as.
func AgentsMayUse(b browser.Browser) error {
	// By the name of the program, so that it also counts when the user has chosen it.
	if strings.EqualFold(filepath.Base(b.Path), "msedge.exe") {
		return errors.New("FoxTerm does not give agents Microsoft Edge yet. Install Google Chrome or Brave, or choose another browser in Settings > Browser.")
	}
	return nil
}

func runnable(path string) bool {
	_, err := exec.LookPath(path)
	return err == nil
}

// inAny reports whether path, or what it links to, is in one of the folders.
func inAny(path string, folders []string) bool {
	return slices.ContainsFunc(folders, func(folder string) bool {
		return in(path, folder) || in(resolve(path), resolve(folder))
	})
}

func in(path, folder string) bool {
	rel, err := filepath.Rel(folder, path)
	return err == nil && filepath.IsLocal(rel)
}

// resolve follows the links in path. It returns path itself if that fails.
func resolve(path string) string {
	if real, err := realpath.Resolve(path); err == nil {
		return real
	}
	return path
}
