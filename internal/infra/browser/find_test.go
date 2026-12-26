package browser

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"foxterm/internal/domain/browser"
)

// program makes a file that could be run. It is never run.
func program(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("not a real program"), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestNoBrowserIsNotAnError(t *testing.T) {
	root := t.TempDir()
	env := func(name string) string { return filepath.Join(root, "env", name) }
	// A long PATH, as some computers have.
	var folders []string
	for i := range 100 {
		folders = append(folders, filepath.Join(root, "path", strconv.Itoa(i)))
	}
	start := time.Now()
	found := find(candidates(root, env), strings.Join(folders, string(filepath.ListSeparator)), []string{root + "-project"})
	if took := time.Since(start); took > 100*time.Millisecond {
		t.Errorf("took %v", took)
	}
	// Not nil: the page gets a list.
	if found == nil || len(found) != 0 {
		t.Errorf("got %#v", found)
	}
	if b, err := Select("", found); !errors.Is(err, browser.ErrNone) {
		t.Error(b, err)
	}
}

func TestPathFindsOnlyOutsideProjects(t *testing.T) {
	dir := t.TempDir()
	project := filepath.Join(dir, "project")
	inProject := program(t, filepath.Join(project, "bin", "browser.exe"))
	outside := program(t, filepath.Join(dir, "tools", "browser.exe"))
	list := []candidate{{name: "Browser", commands: []string{"browser.exe"}}}
	path := func(folders ...string) string { return strings.Join(folders, string(filepath.ListSeparator)) }

	got := find(list, path(filepath.Dir(inProject), filepath.Dir(outside)), []string{project})
	if len(got) != 1 || got[0].Path != outside {
		t.Errorf("got %+v", got)
	}
	// The project folder itself, and one with a name that only starts like it, which is another folder.
	other := program(t, filepath.Join(dir, "project-tools", "browser.exe"))
	got = find(list, path(filepath.Dir(inProject), filepath.Dir(other)), []string{filepath.Dir(inProject)})
	if len(got) != 1 || got[0].Path != other {
		t.Errorf("got %+v", got)
	}
	// A relative folder depends on where the app was started, which can be a project.
	t.Chdir(project)
	if got := find(list, path("bin", ".", ""), nil); len(got) != 0 {
		t.Errorf("relative folders: %+v", got)
	}
}

func TestUsualPlaceComesBeforePath(t *testing.T) {
	dir := t.TempDir()
	usual := program(t, filepath.Join(dir, "system", "browser.exe"))
	other := program(t, filepath.Join(dir, "path", "browser.exe"))
	list := []candidate{{name: "Browser", commands: []string{"browser.exe"}, paths: []string{usual}}}
	if got := find(list, filepath.Dir(other), nil); len(got) != 1 || got[0].Path != usual {
		t.Errorf("got %+v", got)
	}
}

func TestCheck(t *testing.T) {
	dir := t.TempDir()
	good := program(t, filepath.Join(dir, "browser.exe"))
	if err := Check(good); err != nil {
		t.Error(err)
	}
	t.Chdir(dir)
	for _, path := range []string{"", "browser.exe", "." + string(filepath.Separator) + "browser.exe", dir, good + "x"} {
		if err := Check(path); err == nil {
			t.Errorf("%q: accepted", path)
		}
	}
}

func TestSelect(t *testing.T) {
	dir := t.TempDir()
	chosen := program(t, filepath.Join(dir, "chosen.exe"))
	found := []browser.Browser{
		{Name: "Sandboxed", Path: filepath.Join(dir, "sandboxed.exe"), Install: browser.Flatpak},
		{Name: "First", Path: filepath.Join(dir, "first.exe"), Install: browser.Regular, Supported: true},
		{Name: "Second", Path: chosen, Install: browser.Regular, Supported: true},
	}
	if b, err := Select("", found); err != nil || b.Name != "First" {
		t.Error(b, err)
	}
	if b, err := Select(chosen, found); err != nil || b.Name != "Second" {
		t.Error(b, err)
	}
	if b, err := Select(chosen, nil); err != nil || b.Path != chosen || b.Name != "chosen.exe" || !b.Supported {
		t.Error(b, err)
	}
	// Another browser does not stand in for the chosen one.
	if b, err := Select(filepath.Join(dir, "gone.exe"), found); err == nil {
		t.Error(b)
	}
	// Nor is a browser used that is not supported.
	if b, err := Select("", slices.Clone(found[:1])); !errors.Is(err, browser.ErrNone) {
		t.Error(b, err)
	}
}

// Also when the user has chosen it, which keeps the name of the program.
func TestAgentsDoNotGetEdge(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"msedge.exe", "MsEdge.EXE"} {
		b, err := Select(program(t, filepath.Join(dir, name)), nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := AgentsMayUse(b); err == nil {
			t.Errorf("%s: given to agents", name)
		}
	}
	for _, name := range []string{"chrome.exe", "brave.exe", "google-chrome", "brave-browser"} {
		if err := AgentsMayUse(browser.Browser{Name: name, Path: filepath.Join(dir, name)}); err != nil {
			t.Error(err)
		}
	}
}
