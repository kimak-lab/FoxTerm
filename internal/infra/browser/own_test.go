package browser

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"foxterm/internal/domain/browser"
)

// ownHome is a computer with a list of profiles of name in it, and a folder for each of directories. env
// is added to what the stand-in needs.
func ownHome(t *testing.T, name, list string, directories ...string) (folder string, env []string) {
	t.Helper()
	home := t.TempDir()
	env = []string{"HOME=" + home, "XDG_CONFIG_HOME=", "LOCALAPPDATA=" + filepath.Join(home, "local")}
	folder = ownFolder(name, env)
	if folder == "" || !in(folder, home) {
		t.Fatalf("the folder of %s is %q", name, folder)
	}
	for _, d := range append(directories, ".") {
		if err := os.MkdirAll(filepath.Join(folder, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(folder, ownListFile), []byte(list), 0o600); err != nil {
		t.Fatal(err)
	}
	return folder, env
}

const ownList = `{"profile": {
	"last_used": "Profile 2",
	"profiles_order": ["Profile 2", "Default", "Gone", "Profile 2"],
	"info_cache": {
		"Default": {"name": "Me", "user_name": "me@example.com"},
		"Profile 1": {"name": "Work\u202e\n", "user_name": ""},
		"Profile 2": {"name": "Work", "user_name": "work@example.com"},
		"Profile 3": {"name": "  "},
		"Profile 4": {"name": "Guest", "is_ephemeral": true},
		"Profile 5": {"name": "Hidden", "is_omitted_from_profile_list": true},
		"Profile 6": {"name": "No folder"},
		"../outside": {"name": "Outside"},
		".": {"name": "All of it"}
	}
}}`

func TestOwnProfiles(t *testing.T) {
	folder, env := ownHome(t, "Google Chrome", ownList, "Default", "Profile 1", "Profile 2", "Profile 3", "Profile 4", "Profile 5", "../outside")
	chrome := browser.Browser{Name: "Google Chrome", Path: "/chrome", Install: browser.Regular, Supported: true}
	of := func(directory, name, account string, last bool) browser.OwnProfile {
		return browser.OwnProfile{Browser: "Google Chrome", Path: "/chrome", Directory: directory, Name: name, Account: account, LastUsed: last}
	}
	// In the order of the browser, then the ones that it does not name there.
	want := []browser.OwnProfile{
		of("Profile 2", "Work", "work@example.com", true), of("Default", "Me", "me@example.com", false),
		of("Profile 1", "Work", "", false), of("Profile 3", "Profile 3", "", false),
	}
	// Brave has never been started, and nothing is known about another program.
	found := []browser.Browser{
		chrome, {Name: "Brave", Path: "/brave", Install: browser.Regular, Supported: true},
		{Name: "Other", Path: "/other", Install: browser.Regular, Supported: true},
	}
	if got := Own(found, env); !slices.Equal(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
	chrome.Supported = false
	if got := Own([]browser.Browser{chrome}, env); got == nil || len(got) != 0 {
		t.Errorf("a browser in a sandbox: %#v", got)
	}
	chrome.Supported = true
	for _, damaged := range []string{"", "{", "[]", `{"profile": 1}`, `{"profile": {"info_cache": {"Default": 1}}}`} {
		if err := os.WriteFile(filepath.Join(folder, ownListFile), []byte(damaged), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := Own([]browser.Browser{chrome}, env); got == nil || len(got) != 0 {
			t.Errorf("%q: %#v", damaged, got)
		}
	}
}

func TestOpenOwn(t *testing.T) {
	waitForExit(t, 20*time.Second)
	folder, home := ownHome(t, "Google Chrome", ownList, "Default", "Profile 1")
	b, env, wait := standIn(t, home...)
	b.Name = "Google Chrome"
	found := []browser.Browser{b}
	before := tree(t, folder)

	for name, c := range map[string]struct{ path, directory, address string }{
		"another program":    {"/bin/sh", "Default", "http://localhost"},
		"no such profile":    {b.Path, "Profile 9", "http://localhost"},
		"without its folder": {b.Path, "Profile 6", "http://localhost"},
		"outside":            {b.Path, "../outside", "http://localhost"},
		"an option":          {b.Path, "Default --headless", "http://localhost"},
		"none":               {b.Path, "", ""},
	} {
		if err := OpenOwn(found, c.path, c.directory, c.address, env); !errors.Is(err, browser.ErrNoOwnProfile) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, address := range []string{"file:///etc/passwd", "javascript:alert(1)", "chrome://settings", "--headless"} {
		if err := OpenOwn(found, b.Path, "Default", address, env); err == nil {
			t.Errorf("%q was opened", address)
		}
	}

	if err := OpenOwn(found, b.Path, "Profile 1", "localhost:5173", env); err != nil {
		t.Fatal(err)
	}
	// Nothing that makes it another browser than the one of the user, or lets a program control it.
	if got, want := wait().Args, []string{"--profile-directory=Profile 1", "--", "http://localhost:5173"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := ownArguments("Default", ""); !slices.Equal(got, []string{"--profile-directory=Default"}) {
		t.Errorf("a window only: %q", got)
	}
	if after := tree(t, folder); after != before {
		t.Errorf("FoxTerm changed the folder of the user:\n%s\nbefore:\n%s", after, before)
	}
}

// tree is every file in a folder, with its size and time.
func tree(t *testing.T, folder string) string {
	t.Helper()
	var all strings.Builder
	err := filepath.WalkDir(folder, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		line, _ := json.Marshal([]any{path, info.Size(), info.ModTime()})
		all.Write(append(line, '\n'))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return all.String()
}
