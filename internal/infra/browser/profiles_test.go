package browser

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"foxterm/internal/domain/browser"
)

// open opens the profiles in folder, as FoxTerm does when it starts.
func open(t *testing.T, folder string) *Profiles {
	t.Helper()
	p, err := OpenProfiles(folder)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// newProfiles returns the folder of new, empty profiles.
func newProfiles(t *testing.T) (string, *Profiles) {
	t.Helper()
	folder := filepath.Join(t.TempDir(), "browser")
	return folder, open(t, folder)
}

func create(t *testing.T, p *Profiles, name string, kind browser.Kind) browser.Profile {
	t.Helper()
	profile, err := p.Create(name, kind)
	if err != nil {
		t.Fatal(err)
	}
	return profile
}

// write makes a file, with its folders.
func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func wantFile(t *testing.T, path string) {
	t.Helper()
	if _, err := os.ReadFile(path); err != nil {
		t.Errorf("the file is gone: %v", err)
	}
}

func wantGone(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("still there: %s (%v)", path, err)
	}
}

func folderOf(folder, id string) string { return filepath.Join(folder, "profiles", id) }

func TestCreateRenameDelete(t *testing.T) {
	folder, p := newProfiles(t)
	work := create(t, p, "  Work  ", browser.Personal)
	agent := create(t, p, "Agent", browser.ForAgents)
	if work.Name != "Work" || work.ID == agent.ID || !profileID.MatchString(work.ID) {
		t.Fatalf("got %+v and %+v", work, agent)
	}
	if work.CanAllowAgents() || !agent.CanAllowAgents() {
		t.Error("wrong kinds")
	}
	path, err := p.Use(work.ID)
	if err != nil || path != folderOf(folder, work.ID) {
		t.Fatalf("got %q, %v", path, err)
	}
	write(t, filepath.Join(path, "Default", "Cookies"), "login")
	write(t, filepath.Join(folderOf(folder, agent.ID), "Default", "Cookies"), "login")
	if err := p.Rename(work.ID, "Office"); err != nil {
		t.Fatal(err)
	}

	// The same after FoxTerm starts again, and the login is still in the same folder.
	p = open(t, folder)
	work.Name, work.OpenedAsPersonal = "Office", true
	if got := p.List(); !slices.Equal(got, []browser.Profile{work, agent}) {
		t.Fatalf("got %+v", got)
	}
	if got, ok := p.Get(work.ID); !ok || got != work {
		t.Errorf("got %+v, %v", got, ok)
	}
	wantFile(t, filepath.Join(path, "Default", "Cookies"))

	if err := p.Delete(work.ID); err != nil {
		t.Fatal(err)
	}
	wantGone(t, path)
	wantGone(t, path+deletedSuffix)
	wantFile(t, filepath.Join(folderOf(folder, agent.ID), "Default", "Cookies"))
	if got := open(t, folder).List(); !slices.Equal(got, []browser.Profile{agent}) {
		t.Errorf("got %+v", got)
	}
	if err := p.Delete(work.ID); !errors.Is(err, browser.ErrNoProfile) {
		t.Errorf("got %v", err)
	}
}

func TestNoProfile(t *testing.T) {
	folder, p := newProfiles(t)
	write(t, filepath.Join(folder, "keep"), "")
	for _, id := range []string{"", "..", ".", "../..", "0123456789abcdef"} {
		_, useErr := p.Use(id)
		_, inUseErr := p.InUse(id)
		for _, err := range []error{useErr, inUseErr, p.Delete(id), p.Rename(id, "x"), p.SetKind(id, browser.Personal)} {
			if !errors.Is(err, browser.ErrNoProfile) {
				t.Errorf("%q: got %v", id, err)
			}
		}
	}
	wantFile(t, filepath.Join(folder, "keep"))
}

func TestNames(t *testing.T) {
	folder, p := newProfiles(t)
	work := create(t, p, "Work", browser.Personal)
	other := create(t, p, "Other", browser.Personal)
	for _, name := range []string{"", "   ", "Work", "work", " WORK ", "a\nb", "a\x00b", "abc‮def", "a\xffb", strings.Repeat("é", maxProfileName+1)} {
		if _, err := p.Create(name, browser.Personal); err == nil {
			t.Errorf("created %q", name)
		}
		if err := p.Rename(other.ID, name); err == nil {
			t.Errorf("renamed to %q", name)
		}
	}
	if err := p.Rename(work.ID, "WORK"); err != nil {
		t.Errorf("a profile cannot change the case of its own name: %v", err)
	}
	if _, err := p.Create("x", "both"); err == nil {
		t.Error("an unknown kind")
	}

	// A name never becomes part of a path.
	for _, name := range []string{"../x", "..", "/etc", `..\x`, "CON", strings.Repeat("é", maxProfileName)} {
		profile := create(t, p, name, browser.Personal)
		path, err := p.Use(profile.ID)
		if err != nil || path != folderOf(folder, profile.ID) || profile.Name != name {
			t.Errorf("%q: got %q, %q, %v", name, profile.Name, path, err)
		}
	}
	entries, err := os.ReadDir(filepath.Join(folder, "profiles"))
	if err != nil || len(entries) != len(p.List()) {
		t.Errorf("got %d folders, %v", len(entries), err)
	}
	wantGone(t, filepath.Join(folder, "x"))
}

func TestKinds(t *testing.T) {
	folder, p := newProfiles(t)
	profile := create(t, p, "Work", browser.Personal)
	// Before it has been opened, its kind can change.
	for _, kind := range []browser.Kind{browser.ForAgents, browser.Personal} {
		if err := p.SetKind(profile.ID, kind); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := p.Use(profile.ID); err != nil {
		t.Fatal(err)
	}
	p = open(t, folder)
	if err := p.SetKind(profile.ID, browser.ForAgents); !errors.Is(err, browser.ErrWasPersonal) {
		t.Errorf("got %v", err)
	}
	if got, _ := p.Get(profile.ID); got.Kind != browser.Personal || !got.OpenedAsPersonal || got.CanAllowAgents() {
		t.Errorf("got %+v", got)
	}

	// Opening a profile for agents, to log in for them, does not make it personal.
	agent := create(t, p, "Agent", browser.ForAgents)
	if _, err := p.Use(agent.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := p.Get(agent.ID); !got.CanAllowAgents() {
		t.Errorf("got %+v", got)
	}
	// But once it has been opened as personal, it cannot go back.
	if err := p.SetKind(agent.ID, browser.Personal); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Use(agent.ID); err != nil {
		t.Fatal(err)
	}
	if err := p.SetKind(agent.ID, browser.ForAgents); !errors.Is(err, browser.ErrWasPersonal) {
		t.Errorf("got %v", err)
	}

	// Not even a list that says both.
	write(t, filepath.Join(folder, listFile), `[{"id":"0123456789abcdef","name":"x","kind":"agents","openedAsPersonal":true}]`)
	if got, _ := open(t, folder).Get("0123456789abcdef"); got.CanAllowAgents() {
		t.Errorf("got %+v", got)
	}
}

// The test binary stands in for a browser that has the profile open.
func TestHoldProfile(t *testing.T) {
	if os.Getenv("FOXTERM_TEST_HOLD") == "" {
		return
	}
	for _, argument := range os.Args {
		if folder, ok := strings.CutPrefix(argument, "--user-data-dir="); ok {
			hold(t, folder)
			fmt.Println("holding")
			_, _ = io.Copy(io.Discard, os.Stdin)
		}
	}
}

// startHolder starts a process that has the profile in folder open until it is killed.
func startHolder(t *testing.T, folder string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestHoldProfile$", "--", "--user-data-dir="+folder)
	cmd.Env = append(os.Environ(), "FOXTERM_TEST_HOLD=1")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	if line, err := bufio.NewReader(stdout).ReadString('\n'); err != nil || strings.TrimSpace(line) != "holding" {
		t.Fatalf("got %q, %v", line, err)
	}
	return cmd
}

func wantInUse(t *testing.T, p *Profiles, id string, want bool) {
	t.Helper()
	if got, err := p.InUse(id); err != nil || got != want {
		t.Errorf("in use: got %v, %v, want %v", got, err, want)
	}
}

func TestOpenBrowser(t *testing.T) {
	folder, p := newProfiles(t)
	profile := create(t, p, "Work", browser.ForAgents)
	path, err := p.Use(profile.ID)
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(path, "Default", "Cookies"), "login")
	wantInUse(t, p, profile.ID, false)

	running := startHolder(t, path)
	// Also for FoxTerm that has started again, while the browser stayed open.
	for _, p := range []*Profiles{p, open(t, folder)} {
		wantInUse(t, p, profile.ID, true)
		if err := p.Delete(profile.ID); !errors.Is(err, browser.ErrInUse) {
			t.Errorf("delete: got %v", err)
		}
		if err := p.SetKind(profile.ID, browser.Personal); !errors.Is(err, browser.ErrInUse) {
			t.Errorf("set kind: got %v", err)
		}
		if _, ok := p.Get(profile.ID); !ok {
			t.Error("removed from the list")
		}
	}
	wantFile(t, filepath.Join(path, "Default", "Cookies"))

	// A browser that is killed leaves no lock that counts.
	if err := running.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = running.Wait()
	wantInUse(t, p, profile.ID, false)
	if err := p.Delete(profile.ID); err != nil {
		t.Fatal(err)
	}
	wantGone(t, path)
}

// A list that is changed by hand does not make a profile for agents out of one that has been used as
// personal, whose logins they would get.
func TestEditedListKeepsPersonalProfiles(t *testing.T) {
	folder, p := newProfiles(t)
	work, agent := create(t, p, "Work", browser.Personal), create(t, p, "Agent", browser.ForAgents)
	for _, profile := range []browser.Profile{work, agent} {
		if _, err := p.Use(profile.ID); err != nil {
			t.Fatal(err)
		}
	}
	write(t, filepath.Join(folder, listFile), fmt.Sprintf(`[{"id":%q,"name":"Work","kind":"agents"},{"id":%q,"name":"Agent","kind":"agents"}]`, work.ID, agent.ID))
	p = open(t, folder)
	if got, _ := p.Get(work.ID); got.CanAllowAgents() {
		t.Errorf("the personal profile: %+v", got)
	}
	if _, _, err := p.holdForAgents(work.ID); !errors.Is(err, browser.ErrWasPersonal) {
		t.Errorf("got %v", err)
	}
	if got, _ := p.Get(agent.ID); !got.CanAllowAgents() {
		t.Errorf("the profile for agents: %+v", got)
	}
}

func TestFolderDeletedByHand(t *testing.T) {
	_, p := newProfiles(t)
	first, second := create(t, p, "First", browser.Personal), create(t, p, "Second", browser.Personal)
	path, err := p.Use(first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
	wantInUse(t, p, first.ID, false)
	if _, err := p.Use(first.ID); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(path); err != nil || !info.IsDir() {
		t.Fatalf("not made again: %v", err)
	}
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
	if err := p.Delete(first.ID); err != nil {
		t.Fatal(err)
	}
	second.OpenedAsPersonal = false
	if got := p.List(); !slices.Equal(got, []browser.Profile{second}) {
		t.Errorf("got %+v", got)
	}
}

// A link in a profile is deleted, not followed.
func TestLinksInProfile(t *testing.T) {
	_, p := newProfiles(t)
	profile := create(t, p, "Work", browser.Personal)
	path, err := p.Use(profile.ID)
	if err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	write(t, filepath.Join(outside, "deep", "keep"), "")
	write(t, filepath.Join(path, "Default", "Cookies"), "")
	link(t, outside, filepath.Join(path, "out"))
	link(t, outside, filepath.Join(path, "Default", "out"))
	link(t, filepath.Dir(path), filepath.Join(path, "up"))
	if err := p.Delete(profile.ID); err != nil {
		t.Fatal(err)
	}
	wantGone(t, path)
	wantGone(t, path+deletedSuffix)
	wantFile(t, filepath.Join(outside, "deep", "keep"))
}

// A link in place of the folder of a profile, or of a folder above it, is not used at all.
func TestLinkInPlaceOfAFolder(t *testing.T) {
	for _, level := range []string{"browser", "profiles", "profile"} {
		t.Run(level, func(t *testing.T) {
			folder, p := newProfiles(t)
			profile := create(t, p, "Work", browser.Personal)
			swapped := map[string]string{
				"browser":  folder,
				"profiles": filepath.Join(folder, "profiles"),
				"profile":  folderOf(folder, profile.ID),
			}[level]
			// The target has what the path to the profile needs below the link.
			target := t.TempDir()
			rest, err := filepath.Rel(swapped, folderOf(folder, profile.ID))
			if err != nil {
				t.Fatal(err)
			}
			keep := filepath.Join(target, rest, "keep")
			write(t, keep, "")
			if err := os.RemoveAll(swapped); err != nil {
				t.Fatal(err)
			}
			link(t, target, swapped)

			if path, err := p.Use(profile.ID); err == nil {
				t.Errorf("used %s", path)
			}
			if err := p.Delete(profile.ID); err == nil {
				t.Error("deleted")
			}
			if _, err := p.InUse(profile.ID); err == nil {
				t.Error("looked")
			}
			// A link in place of the folder of one profile does not stop the others from being used.
			if _, err := OpenProfiles(folder); (err == nil) != (level == "profile") {
				t.Errorf("open: got %v", err)
			}
			wantFile(t, keep)
			if _, ok := p.Get(profile.ID); !ok {
				t.Error("removed from the list")
			}
		})
	}
}

func TestCorruptList(t *testing.T) {
	for _, list := range []string{
		"", "{", `{"id":"x"}`,
		`[{"id":"../x","name":"a","kind":"personal"}]`,
		`[{"id":"..","name":"a","kind":"personal"}]`,
		`[{"id":"","name":"a","kind":"personal"}]`,
		`[{"id":"0123456789abcdef"},{"id":"0123456789abcdef"}]`,
	} {
		folder, p := newProfiles(t)
		profile := create(t, p, "Work", browser.Personal)
		cookies := filepath.Join(folderOf(folder, profile.ID), "Cookies")
		half := filepath.Join(folderOf(folder, "fedcba9876543210")+deletedSuffix, "Cookies")
		write(t, cookies, "")
		write(t, half, "")
		write(t, filepath.Join(folder, listFile), list)
		if _, err := OpenProfiles(folder); err == nil || !strings.Contains(err.Error(), "corrupt") {
			t.Errorf("%q: got %v", list, err)
		}
		wantFile(t, cookies)
		wantFile(t, half)
		if body, err := os.ReadFile(filepath.Join(folder, listFile)); err != nil || string(body) != list {
			t.Errorf("%q: the list was changed: %q, %v", list, body, err)
		}
	}
}

func TestFinishDeleting(t *testing.T) {
	folder, p := newProfiles(t)
	listed := create(t, p, "Listed", browser.Personal)
	// FoxTerm ended after the rename, and before the list was saved.
	path := folderOf(folder, listed.ID)
	write(t, filepath.Join(path, "Cookies"), "")
	if err := os.Rename(path, path+deletedSuffix); err != nil {
		t.Fatal(err)
	}
	// Some files of a deleted profile could not be removed.
	left := folderOf(folder, "fedcba9876543210") + deletedSuffix
	write(t, filepath.Join(left, "Cookies"), "")
	// Folders that the list says nothing about are left alone.
	others := []string{
		filepath.Join(folderOf(folder, "0123456789abcdef"), "keep"),
		filepath.Join(folder, "profiles", "other.deleted", "keep"),
		filepath.Join(folder, "profiles", "keep"),
	}
	for _, other := range others {
		write(t, other, "")
	}

	// Without a list at all, nothing is deleted.
	if err := os.Rename(filepath.Join(folder, listFile), filepath.Join(folder, "away")); err != nil {
		t.Fatal(err)
	}
	open(t, folder)
	wantFile(t, filepath.Join(left, "Cookies"))
	wantFile(t, filepath.Join(path+deletedSuffix, "Cookies"))
	if err := os.Rename(filepath.Join(folder, "away"), filepath.Join(folder, listFile)); err != nil {
		t.Fatal(err)
	}

	p = open(t, folder)
	wantGone(t, left)
	wantFile(t, filepath.Join(path, "Cookies"))
	for _, other := range others {
		wantFile(t, other)
	}

	// Files that were left, and a folder that was made again since, do not block deleting.
	write(t, filepath.Join(path+deletedSuffix, "Cookies"), "")
	if err := p.Delete(listed.ID); err != nil {
		t.Fatal(err)
	}
	wantGone(t, path)
	wantGone(t, path+deletedSuffix)
}

// TestRealBrowser checks with a real browser, without a window, that an open profile is recognized:
//
//	FOXTERM_TEST_BROWSER=/usr/bin/google-chrome go test -run TestRealBrowser -v ./internal/infra/browser
func TestRealBrowser(t *testing.T) {
	program := os.Getenv("FOXTERM_TEST_BROWSER")
	if program == "" {
		t.Skip("set FOXTERM_TEST_BROWSER to the path of Chrome or Brave")
	}
	folder, p := newProfiles(t)
	profile := create(t, p, "Real", browser.Personal)
	path, err := p.Use(profile.ID)
	if err != nil {
		t.Fatal(err)
	}
	stop := startBrowser(t, program, "--headless=new", "--no-first-run", "--disable-background-networking",
		"--password-store=basic", "--user-data-dir="+path, "--remote-debugging-port=0", "about:blank")

	await := func(want bool) {
		t.Helper()
		for start := time.Now(); ; time.Sleep(50 * time.Millisecond) {
			got, err := p.InUse(profile.ID)
			if err == nil && got == want {
				return
			}
			if time.Since(start) > 20*time.Second {
				t.Fatalf("in use: got %v, %v, want %v", got, err, want)
			}
		}
	}
	await(true)
	p = open(t, folder)
	wantInUse(t, p, profile.ID, true)
	if err := p.Delete(profile.ID); !errors.Is(err, browser.ErrInUse) {
		t.Errorf("delete: got %v", err)
	}
	stop()
	await(false)
	// The other processes of the browser can have files of the profile open for a moment longer.
	for start := time.Now(); ; time.Sleep(200 * time.Millisecond) {
		err := p.Delete(profile.ID)
		if err == nil {
			break
		}
		if _, listed := p.Get(profile.ID); !listed || time.Since(start) > 20*time.Second {
			t.Fatal(err)
		}
	}
	wantGone(t, path)
}
