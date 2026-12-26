//go:build !windows

package browser

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"foxterm/internal/domain/browser"
)

// lockAs locks the profile in folder as Chromium does.
func lockAs(t *testing.T, folder, host string, pid int) {
	t.Helper()
	lock := filepath.Join(folder, "SingletonLock")
	_ = os.Remove(lock)
	if err := os.Symlink(fmt.Sprintf("%s-%d", host, pid), lock); err != nil {
		t.Fatal(err)
	}
}

func hostname(t *testing.T) string {
	t.Helper()
	host, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	return host
}

func hold(t *testing.T, folder string) { lockAs(t, folder, hostname(t), os.Getpid()) }

func link(t *testing.T, target, path string) {
	t.Helper()
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}

// startBrowser runs a real browser in an environment of its own, and returns how to stop it. Its whole
// group is stopped, because a command of a browser can be a script that starts the program.
func startBrowser(t *testing.T, program string, arguments ...string) (stop func()) {
	t.Helper()
	// Short, because the browser makes a socket in it. Nothing of the desktop of the user is passed on.
	home, err := os.MkdirTemp("", "home")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(program, arguments...)
	cmd.Env = []string{
		"PATH=/usr/bin:/bin", "HOME=" + home, "TMPDIR=" + home,
		"XDG_CONFIG_HOME=" + home + "/config", "XDG_CACHE_HOME=" + home + "/cache", "XDG_DATA_HOME=" + home + "/data",
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	stopped := false
	stop = func() {
		if stopped {
			return
		}
		stopped = true
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		for start := time.Now(); !errors.Is(syscall.Kill(-cmd.Process.Pid, 0), syscall.ESRCH); time.Sleep(50 * time.Millisecond) {
			if time.Since(start) > 10*time.Second {
				_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
				break
			}
		}
		<-done
	}
	t.Cleanup(func() {
		stop()
		_ = os.RemoveAll(home)
	})
	return stop
}

func TestPrivateFolders(t *testing.T) {
	base := t.TempDir()
	folder := filepath.Join(base, "browser")
	// Also one that was there before with other permissions.
	if err := os.MkdirAll(filepath.Join(folder, "profiles"), 0o755); err != nil {
		t.Fatal(err)
	}
	p := open(t, folder)
	profile := create(t, p, "Work", browser.Personal)
	for path, want := range map[string]os.FileMode{
		folder:                                 0o700,
		filepath.Join(folder, "profiles"):      0o700,
		folderOf(folder, profile.ID):           0o700,
		filepath.Join(folder, "profiles.json"): 0o600,
	} {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != want {
			t.Errorf("%s: got %v, %v", path, info.Mode().Perm(), err)
		}
	}
	if _, err := OpenProfiles("relative"); err == nil {
		t.Error("a relative folder")
	}
}

func TestLinkedFileInProfile(t *testing.T) {
	_, p := newProfiles(t)
	profile := create(t, p, "Work", browser.Personal)
	path := folderOf(p.folder, profile.ID)
	keep := filepath.Join(t.TempDir(), "keep")
	write(t, keep, "")
	link(t, keep, filepath.Join(path, "file"))
	link(t, "/nowhere", filepath.Join(path, "dangling"))
	if err := p.Delete(profile.ID); err != nil {
		t.Fatal(err)
	}
	wantGone(t, path)
	wantFile(t, keep)
}

// What cannot be told counts as open.
func TestLocks(t *testing.T) {
	_, p := newProfiles(t)
	profile := create(t, p, "Work", browser.Personal)
	path := folderOf(p.folder, profile.ID)
	lock := filepath.Join(path, "SingletonLock")

	// A browser on another computer that shares the home folder.
	lockAs(t, path, "another-computer", 1)
	wantInUse(t, p, profile.ID, true)
	// No such process, and one of another user.
	for _, pid := range []int{1<<31 - 1, 1} {
		if pid == 1 && os.Getuid() == 0 {
			continue
		}
		lockAs(t, path, hostname(t), pid)
		wantInUse(t, p, profile.ID, false)
	}
	for _, target := range []string{"nonsense", "host-", "host-x", "host--1"} {
		if err := os.Remove(lock); err != nil {
			t.Fatal(err)
		}
		link(t, target, lock)
		wantInUse(t, p, profile.ID, true)
	}
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	write(t, lock, "")
	wantInUse(t, p, profile.ID, true)
	if err := p.Delete(profile.ID); !errors.Is(err, browser.ErrInUse) {
		t.Errorf("got %v", err)
	}
}

func TestLeftovers(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root can delete everything")
	}
	folder, p := newProfiles(t)
	profile := create(t, p, "Work", browser.Personal)
	path := folderOf(folder, profile.ID)
	write(t, filepath.Join(path, "stuck", "secret-site"), "")
	if err := os.Chmod(filepath.Join(path, "stuck"), 0o500); err != nil {
		t.Fatal(err)
	}
	allow := func() { _ = os.Chmod(filepath.Join(path+deletedSuffix, "stuck"), 0o700) }
	t.Cleanup(allow)

	// The error says nothing about what is in the profile.
	if err := p.Delete(profile.ID); err != browser.ErrLeftovers {
		t.Fatalf("got %v", err)
	}
	if len(p.List()) != 0 {
		t.Error("still in the list")
	}
	wantGone(t, path)
	allow()
	open(t, folder)
	wantGone(t, path+deletedSuffix)
}

func TestListCannotBeSaved(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root can write everything")
	}
	folder, p := newProfiles(t)
	profile := create(t, p, "Work", browser.Personal)
	path := folderOf(folder, profile.ID)
	write(t, filepath.Join(path, "Cookies"), "")
	if err := os.Chmod(folder, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(folder, 0o700) })

	if err := p.Delete(profile.ID); err == nil {
		t.Error("deleted")
	}
	// Without the record that it was opened as personal, the browser must not start.
	if got, err := p.Use(profile.ID); err == nil {
		t.Errorf("used %s", got)
	}
	if _, err := p.Create("Other", browser.Personal); err == nil {
		t.Error("created")
	}
	if got := p.List(); len(got) != 1 || got[0] != profile {
		t.Errorf("got %+v", got)
	}
	wantFile(t, filepath.Join(path, "Cookies"))
	if entries, err := os.ReadDir(filepath.Join(folder, "profiles")); err != nil || len(entries) != 1 {
		t.Errorf("got %v, %v", entries, err)
	}
}
