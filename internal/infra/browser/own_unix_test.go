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

	"foxterm/internal/domain/browser"
)

// TestRealBrowserOwn opens pages with two profiles that a browser has made in its usual folder, in a home
// folder of the test. Each must get the page with its own cookie, also while the browser is open. It needs
// Chrome in FOXTERM_TEST_BROWSER, and in FOXTERM_TEST_WAYLAND the socket of a Wayland compositor that is
// not the one of the user, because a browser without a window drops a second address.
func TestRealBrowserOwn(t *testing.T) {
	program, socket := os.Getenv("FOXTERM_TEST_BROWSER"), os.Getenv("FOXTERM_TEST_WAYLAND")
	if program == "" || socket == "" {
		t.Skip("set FOXTERM_TEST_BROWSER to the program of Chrome, and FOXTERM_TEST_WAYLAND to a socket")
	}
	waitForExit(t, 3*time.Second)
	requests := make(chan string, 100)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/favicon.ico" {
			return
		}
		who := ""
		if c, err := r.Cookie("login"); err == nil {
			who = c.Value
		}
		if r.URL.Path == "/login" {
			http.SetCookie(w, &http.Cookie{Name: "login", Value: r.URL.RawQuery, MaxAge: 3600, Path: "/"})
		}
		requests <- r.URL.RequestURI() + " " + who
	}))
	defer server.Close()
	want := func(request string) {
		t.Helper()
		select {
		case got := <-requests:
			if got != request {
				t.Errorf("request %q, want %q", got, request)
			}
		case <-time.After(20 * time.Second):
			t.Fatalf("no request %q", request)
		}
	}
	home, err := os.MkdirTemp("", "home")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	env := []string{
		"PATH=/usr/bin:/bin", "HOME=" + home, "TMPDIR=" + home, "WAYLAND_DISPLAY=" + socket, "XDG_RUNTIME_DIR=" + filepath.Dir(socket),
		"XDG_CONFIG_HOME=" + home + "/config", "XDG_CACHE_HOME=" + home + "/cache", "XDG_DATA_HOME=" + home + "/data",
	}
	script := filepath.Join(home, "browser")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexec '"+program+"' --ozone-platform=wayland --password-store=basic --no-first-run --no-default-browser-check \"$@\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	b := browser.Browser{Name: "Google Chrome", Path: script, Install: browser.Regular, Supported: true}
	folder := ownFolder(b.Name, env)
	t.Cleanup(func() {
		lock, _ := os.Readlink(filepath.Join(folder, "SingletonLock"))
		if pid, err := strconv.Atoi(lock[strings.LastIndexByte(lock, '-')+1:]); err == nil && pid > 1 {
			_ = syscall.Kill(pid, syscall.SIGINT)
			for range 100 {
				if syscall.Kill(pid, 0) != nil {
					break
				}
				time.Sleep(50 * time.Millisecond)
			}
		}
	})
	// The user makes the profiles, not FoxTerm.
	for _, directory := range []string{"Default", "Profile 1"} {
		login := "/login?" + strings.ReplaceAll(directory, " ", "-")
		if err := run(b, ownArguments(directory, server.URL+login), env); err != nil {
			t.Fatal(err)
		}
		want(login + " ")
	}
	found := []browser.Browser{b}
	var own []browser.OwnProfile
	for start := time.Now(); len(own) < 2; time.Sleep(100 * time.Millisecond) {
		if own = Own(found, env); time.Since(start) > 20*time.Second {
			t.Fatalf("the browser lists %+v", own)
		}
	}
	for _, p := range append(own, own...) {
		if err := OpenOwn(found, p.Path, p.Directory, server.URL+"/page", env); err != nil {
			t.Fatal(err)
		}
		want("/page " + strings.ReplaceAll(p.Directory, " ", "-"))
	}
	if err := OpenOwn(found, b.Path, "Profile 2", server.URL, env); err == nil {
		t.Error("a profile that is not there was opened")
	}
	if _, err := os.Stat(filepath.Join(folder, "Profile 2")); err == nil {
		t.Error("the browser made a new profile")
	}
}
