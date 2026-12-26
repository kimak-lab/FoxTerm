package browser

import (
	"path/filepath"
	"slices"
	"testing"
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

	want := []Browser{
		{Name: "Google Chrome", Path: chrome, Install: Regular, Supported: true},
		{Name: "Brave", Path: brave, Install: Regular, Supported: true},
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
