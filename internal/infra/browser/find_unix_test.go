//go:build !windows

package browser

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"foxterm/internal/domain/browser"
)

// computer is a made-up computer: a folder that stands in for /, with a home folder in it.
type computer struct {
	t    *testing.T
	root string
}

func (c computer) file(path string) string { return program(c.t, filepath.Join(c.root, path)) }

func (c computer) link(path, target string) string {
	c.t.Helper()
	path = filepath.Join(c.root, path)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		c.t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		c.t.Fatal(err)
	}
	return path
}

func (c computer) find(pathList string) []browser.Browser {
	env := map[string]string{"HOME": filepath.Join(c.root, "home")}
	return find(candidates(c.root, func(name string) string { return env[name] }), pathList, nil)
}

func regular(name, path string) browser.Browser {
	return browser.Browser{Name: name, Path: path, Install: browser.Regular, Supported: true}
}

// The layout of the packages of Google and Brave.
func TestPackages(t *testing.T) {
	c := computer{t, t.TempDir()}
	c.file("/opt/google/chrome/google-chrome")
	chrome := c.link("/usr/bin/google-chrome-stable", "../../opt/google/chrome/google-chrome")
	c.file("/opt/brave.com/brave/brave-browser")
	brave := c.link("/usr/bin/brave-browser-stable", "../../opt/brave.com/brave/brave-browser")

	want := []browser.Browser{regular("Google Chrome", chrome), regular("Brave", brave)}
	if got := c.find(""); !slices.Equal(got, want) {
		t.Errorf("got %+v", got)
	}
}

func TestOnlyInPath(t *testing.T) {
	c := computer{t, t.TempDir()}
	brave := c.file("/elsewhere/brave")
	want := []browser.Browser{regular("Brave", brave)}
	if got := c.find(filepath.Dir(brave)); !slices.Equal(got, want) {
		t.Errorf("got %+v", got)
	}
}

func TestNotExecutable(t *testing.T) {
	c := computer{t, t.TempDir()}
	chrome := c.file("/usr/bin/google-chrome")
	if err := os.Chmod(chrome, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := c.find(""); len(got) != 0 {
		t.Errorf("got %+v", got)
	}
}

func TestSnapAndFlatpak(t *testing.T) {
	c := computer{t, t.TempDir()}
	snapd := c.file("/usr/bin/snap")
	snap := c.link("/snap/bin/brave", snapd)
	flatpak := c.file("/home/.local/share/flatpak/exports/bin/com.google.Chrome")

	// Also when PATH has them, or a link to one.
	linked := c.link("/elsewhere/brave-browser", snap)
	got := c.find(filepath.Dir(linked))
	want := []browser.Browser{
		{Name: "Google Chrome", Path: flatpak, Install: browser.Flatpak},
		{Name: "Brave", Path: snap, Install: browser.Snap},
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %+v", got)
	}
	for _, path := range []string{snap, linked, flatpak} {
		if err := Check(path); err == nil {
			t.Errorf("%s: accepted", path)
		}
	}

	// A package beats them, and comes first.
	brave := c.file("/usr/bin/brave-browser")
	want = []browser.Browser{regular("Brave", brave), {Name: "Google Chrome", Path: flatpak, Install: browser.Flatpak}}
	if got := c.find(""); !slices.Equal(got, want) {
		t.Errorf("got %+v", got)
	}
}

// A link from outside into a project is in the project too.
func TestLinkIntoProject(t *testing.T) {
	c := computer{t, t.TempDir()}
	target := c.file("/project/brave")
	link := c.link("/tools/brave", target)
	list := []candidate{{name: "Brave", commands: []string{"brave"}}}
	if got := find(list, filepath.Dir(link), []string{filepath.Dir(target)}); len(got) != 0 {
		t.Errorf("got %+v", got)
	}
}
