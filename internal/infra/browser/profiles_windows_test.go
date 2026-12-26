package browser

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"

	"foxterm/internal/domain/browser"
)

// hold locks the profile in folder as Chromium does.
func hold(t *testing.T, folder string) {
	t.Helper()
	name, err := windows.UTF16PtrFromString(filepath.Join(folder, "lockfile"))
	if err != nil {
		t.Fatal(err)
	}
	// The handle stays open until the process ends.
	if _, err := windows.CreateFile(name, windows.GENERIC_WRITE, windows.FILE_SHARE_READ, nil, windows.CREATE_ALWAYS,
		windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_DELETE_ON_CLOSE, 0); err != nil {
		t.Fatal(err)
	}
}

// link makes a junction, which needs no special right, unlike a symbolic link.
func link(t *testing.T, target, path string) {
	t.Helper()
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", path, target).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

// startBrowser runs a real browser with the profile that the arguments name, and returns how to stop it.
func startBrowser(t *testing.T, program string, arguments ...string) (stop func()) {
	t.Helper()
	cmd := exec.Command(program, arguments...)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stopped := false
	stop = func() {
		if !stopped {
			stopped = true
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}
	t.Cleanup(stop)
	return stop
}

func TestPrivateFolders(t *testing.T) {
	folder, p := newProfiles(t)
	profile := create(t, p, "Work", browser.Personal)
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{folder, filepath.Join(folder, "profiles"), folderOf(folder, profile.ID)} {
		sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
		if err != nil {
			t.Fatal(err)
		}
		control, _, err := sd.Control()
		if err != nil || control&windows.SE_DACL_PROTECTED == 0 {
			t.Errorf("%s: inherits from above: %v", path, err)
		}
		dacl, _, err := sd.DACL()
		if err != nil || dacl.AceCount != 2 {
			t.Errorf("%s: got %s for %s, %v", path, sd, user.User.Sid, err)
		}
		t.Log(path, sd)
	}
}

// A file that a program still has open must not leave a profile half deleted.
func TestLockedFile(t *testing.T) {
	_, p := newProfiles(t)
	profile := create(t, p, "Work", browser.Personal)
	path := folderOf(p.folder, profile.ID)
	before, locked := filepath.Join(path, "Default", "A"), filepath.Join(path, "Default", "Z")
	write(t, before, "")
	write(t, locked, "")
	file, err := os.Open(locked)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	err = p.Delete(profile.ID)
	if err == nil || errors.Is(err, browser.ErrLeftovers) {
		t.Fatalf("got %v", err)
	}
	wantFile(t, before)
	wantFile(t, locked)
	if _, ok := p.Get(profile.ID); !ok {
		t.Error("removed from the list")
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if err := p.Delete(profile.ID); err != nil {
		t.Fatal(err)
	}
	wantGone(t, path)
}
