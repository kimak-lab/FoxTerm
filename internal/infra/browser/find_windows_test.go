package browser

import (
	"path/filepath"
	"slices"
	"testing"

	"foxterm/internal/domain/browser"
)

func TestInstallersForAllUsersAndForOne(t *testing.T) {
	dir := t.TempDir()
	env := map[string]string{
		"ProgramFiles": filepath.Join(dir, "all"), "ProgramFiles(x86)": filepath.Join(dir, "all86"),
		"LOCALAPPDATA": filepath.Join(dir, "one"),
	}
	getenv := func(name string) string { return env[name] }
	chrome := program(t, filepath.Join(dir, "one", `Google\Chrome\Application\chrome.exe`))
	brave := program(t, filepath.Join(dir, "all86", `BraveSoftware\Brave-Browser\Application\brave.exe`))

	want := []browser.Browser{
		{Name: "Google Chrome", Path: chrome, Install: browser.Regular, Supported: true},
		{Name: "Brave", Path: brave, Install: browser.Regular, Supported: true},
	}
	if got := find(candidates("", getenv), "", nil); !slices.Equal(got, want) {
		t.Errorf("got %+v", got)
	}

	// For all users comes before for one.
	all := program(t, filepath.Join(dir, "all", `Google\Chrome\Application\chrome.exe`))
	if got := find(candidates("", getenv), "", nil); len(got) != 2 || got[0].Path != all {
		t.Errorf("got %+v", got)
	}
}

func TestScriptIsNotABrowser(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"browser.cmd", "browser.bat"} {
		if err := Check(program(t, filepath.Join(dir, name))); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestEdgeComesAfterChromeAndBrave(t *testing.T) {
	dir := t.TempDir()
	env := map[string]string{
		"ProgramFiles": filepath.Join(dir, "all"), "ProgramFiles(x86)": filepath.Join(dir, "all86"),
		"LOCALAPPDATA": filepath.Join(dir, "one"),
	}
	list := func() []browser.Browser {
		return find(candidates("", func(name string) string { return env[name] }), "", nil)
	}
	selected := func() string {
		b, err := Select("", list())
		if err != nil {
			t.Fatal(err)
		}
		return b.Name
	}

	edge := program(t, filepath.Join(dir, "all86", `Microsoft\Edge\Application\msedge.exe`))
	want := []browser.Browser{{Name: "Microsoft Edge", Path: edge, Install: browser.Regular, Supported: true}}
	if got := list(); !slices.Equal(got, want) {
		t.Errorf("got %+v", got)
	}
	if got := selected(); got != "Microsoft Edge" {
		t.Error(got)
	}

	// Each of the others is used instead, wherever it is installed.
	program(t, filepath.Join(dir, "one", `BraveSoftware\Brave-Browser\Application\brave.exe`))
	if got := selected(); got != "Brave" || len(list()) != 2 {
		t.Error(got, list())
	}
	program(t, filepath.Join(dir, "one", `Google\Chrome\Application\chrome.exe`))
	if got := list(); len(got) != 3 || got[0].Name != "Google Chrome" || got[2].Path != edge {
		t.Errorf("got %+v", got)
	}

	// The user can still choose it.
	if b, err := Select(edge, list()); err != nil || b.Name != "Microsoft Edge" {
		t.Error(b, err)
	}
}
