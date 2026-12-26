//go:build !windows

package browser

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"foxterm/internal/domain/browser"
)

// A signal to FoxTerm, to its group, or to its terminal must not reach the browser.
func TestBrowserRunsInItsOwnSession(t *testing.T) {
	waitForExit(t, 50*time.Millisecond)
	p := open(t, t.TempDir())
	profile := create(t, p, "Work", browser.Personal)
	b, env, wait := standIn(t, standInSleepEnv+"=1m")
	if err := p.Open(b, profile.ID, "http://localhost", env); err != nil {
		t.Fatal(err)
	}
	pid := wait().PID
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	sid, err := unix.Getsid(pid)
	if err != nil {
		t.Fatal(err)
	}
	ours, _ := unix.Getsid(0)
	if sid != pid || sid == ours {
		t.Errorf("the browser is in session %d, FoxTerm in %d", sid, ours)
	}
}

// TestRealBrowserOpen opens pages of a server of its own with the browser in FOXTERM_TEST_BROWSER,
// with nothing of the desktop of the user. A login, as a cookie, must still be there after the browser
// and FoxTerm have ended. The browser has no window, unless FOXTERM_TEST_WAYLAND names the socket of
// a Wayland compositor that is not the one of the user. Only then can the open browser take a second
// address: a browser without a window drops it.
func TestRealBrowserOpen(t *testing.T) {
	program := os.Getenv("FOXTERM_TEST_BROWSER")
	if program == "" {
		t.Skip("set FOXTERM_TEST_BROWSER to the program of Chrome or Brave")
	}
	waitForExit(t, 3*time.Second)

	requests := make(chan string, 100)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/favicon.ico" {
			return
		}
		login, err := r.Cookie("login")
		who := ""
		if err == nil {
			who = login.Value
		}
		requests <- r.URL.RequestURI() + " " + who
		http.SetCookie(w, &http.Cookie{Name: "login", Value: "kept", MaxAge: 3600})
	}))
	defer server.Close()
	want := func(request string) {
		t.Helper()
		select {
		case got := <-requests:
			if got != request {
				t.Errorf("request %q, want %q", got, request)
			}
		case <-time.After(30 * time.Second):
			t.Fatalf("no request %q", request)
		}
	}

	// Short, because the browser makes a socket in it.
	home, err := os.MkdirTemp("", "home")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	env := []string{
		"PATH=/usr/bin:/bin", "HOME=" + home, "TMPDIR=" + home,
		"XDG_CONFIG_HOME=" + home + "/config", "XDG_CACHE_HOME=" + home + "/cache", "XDG_DATA_HOME=" + home + "/data",
	}
	// Only the test hides the browser and keeps it away from the keyring.
	window := "--headless=new"
	if socket := os.Getenv("FOXTERM_TEST_WAYLAND"); socket != "" {
		window = "--ozone-platform=wayland"
		env = append(env, "WAYLAND_DISPLAY="+socket, "XDG_RUNTIME_DIR="+filepath.Dir(socket))
	}
	hidden := filepath.Join(home, "browser")
	script := "#!/bin/sh\nexec '" + program + "' " + window + " --password-store=basic \"$@\"\n"
	if err := os.WriteFile(hidden, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	b := browser.Browser{Name: "Test", Path: hidden, Install: browser.Regular, Supported: true}

	folder := t.TempDir()
	p := open(t, folder)
	profile := create(t, p, "Work", browser.Personal)
	dir := folderOf(folder, profile.ID)

	// The process of the browser, as its lock names it: the one that was started can be a script.
	browserPID := func() int {
		t.Helper()
		lock, err := os.Readlink(filepath.Join(dir, "SingletonLock"))
		if err != nil {
			t.Fatal(err)
		}
		pid, err := strconv.Atoi(lock[strings.LastIndexByte(lock, '-')+1:])
		if err != nil {
			t.Fatal(err)
		}
		return pid
	}
	// SIGINT ends the browser the way that keeps its cookies.
	stop := func() {
		t.Helper()
		pid := browserPID()
		if err := syscall.Kill(pid, syscall.SIGINT); err != nil {
			t.Fatal(err)
		}
		for start := time.Now(); ; time.Sleep(100 * time.Millisecond) {
			used, err := p.InUse(profile.ID)
			if err != nil {
				t.Fatal(err)
			}
			if !used {
				break
			}
			if time.Since(start) > 20*time.Second {
				t.Fatal("the browser does not end")
			}
		}
		// The processes around it end a moment later.
		time.Sleep(time.Second)
	}
	running := false
	defer func() {
		if running {
			// Its own session, so also what it has started.
			_ = syscall.Kill(-browserPID(), syscall.SIGKILL)
			time.Sleep(time.Second)
		}
	}()

	if err := p.Open(b, profile.ID, server.URL+"/first", env); err != nil {
		t.Fatal(err)
	}
	running = true
	want("/first ")
	if window != "--headless=new" {
		// An open profile: the same browser gets the address, and the new process ends without an error.
		pid := browserPID()
		if err := p.Open(b, profile.ID, server.URL+`/second?a=1&b=%20"x"`, env); err != nil {
			t.Fatal(err)
		}
		want("/second?a=1&b=%20%22x%22 kept")
		if again := browserPID(); again != pid {
			t.Errorf("another browser: %d, before %d", again, pid)
		}
	}
	if err := p.Open(b, profile.ID, "file:///etc/passwd", env); err == nil {
		t.Error("a file")
	}
	stop()
	running = false

	// FoxTerm starts again.
	again := open(t, folder)
	if err := again.Open(b, profile.ID, server.URL+"/later", env); err != nil {
		t.Fatal(err)
	}
	running = true
	want("/later kept")
	stop()
	running = false
}
