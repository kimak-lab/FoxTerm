package browser

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"foxterm/internal/domain/browser"
)

// sessionOf returns the processes of the session that the process leads, which is how FoxTerm starts
// a browser.
func sessionOf(leader int) (pids []int) {
	entries, _ := os.ReadDir("/proc")
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		stat, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue
		}
		// After the name: state, parent, group, session.
		fields := strings.Fields(string(stat[bytes.LastIndexByte(stat, ')')+1:]))
		if len(fields) > 3 && fields[0] != "Z" && fields[3] == strconv.Itoa(leader) {
			pids = append(pids, pid)
		}
	}
	return pids
}

// A window of the profile that the user has open cannot be controlled, and the agent is told why.
func TestRealBridgeWindowOpen(t *testing.T) {
	r := newReal(t)
	folder, err := r.p.Use(r.profile.ID)
	if err != nil {
		t.Fatal(err)
	}
	stop := startBrowser(t, os.Getenv("FOXTERM_TEST_BROWSER"), append([]string{"--user-data-dir=" + folder, "--no-first-run", "about:blank"}, realTestArguments...)...)
	eventually(t, "the browser is open", func() bool { in, _ := r.p.InUse(r.profile.ID); return in })
	s := r.open("shop/api")
	if failed := failure(dial(t, s).call("Browser.getVersion", "", "")); failed != whyOpen {
		t.Errorf("got %q", failed)
	}
	if r.browser() != nil {
		t.Error("a second browser was started")
	}
	stop()
	eventually(t, "closed", func() bool { in, _ := r.p.InUse(r.profile.ID); return !in })
	if failed := failure(dial(t, s).call("Browser.getVersion", "", "")); failed != "" {
		t.Error(failed)
	}
}

// When FoxTerm is killed, the browser ends by itself and keeps what it had.
func TestRealBridgeKilled(t *testing.T) {
	program := os.Getenv("FOXTERM_TEST_BROWSER")
	if program == "" {
		t.Skip("set FOXTERM_TEST_BROWSER to the program of Chrome or Brave")
	}
	web := serve(t)
	origin := strings.Replace(web.URL, "127.0.0.1", "localhost", 1)
	folder, err := os.MkdirTemp("", "home")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(folder) })
	t.Setenv(bridgeChildBrowserEnv, program)
	run := func(path string, check func(*agent, *bridgeChild)) {
		child := startChild(t, folder)
		config := child.line(t)
		a := dial(t, &Session{dir: filepath.Dir(config)})
		a.call("Target.createTarget", `{"url":"`+origin+path+`"}`, "")
		eventually(t, "the page "+path, func() bool { return web.count(path) > 0 })
		// The answer with the cookie has reached the browser.
		time.Sleep(time.Second)
		check(a, child)
	}
	var leader int
	run("/set", func(a *agent, child *bridgeChild) {
		// The browser is the child of the child.
		entries, _ := os.ReadDir("/proc")
		for _, e := range entries {
			pid, err := strconv.Atoi(e.Name())
			if err != nil {
				continue
			}
			stat, _ := os.ReadFile("/proc/" + e.Name() + "/stat")
			fields := strings.Fields(string(stat[bytes.LastIndexByte(stat, ')')+1:]))
			if len(fields) > 3 && fields[1] == strconv.Itoa(child.cmd.Process.Pid) && fields[3] == e.Name() {
				leader = pid
			}
		}
		if leader == 0 || len(sessionOf(leader)) < 3 {
			t.Fatal("the browser was not found")
		}
		start := time.Now()
		child.kill(t)
		eventually(t, "the browser has ended", func() bool { return len(sessionOf(leader)) == 0 })
		t.Logf("the browser ended %v after FoxTerm was killed", time.Since(start))
		if !a.closed(time.Second) {
			t.Error("the agent is still connected")
		}
	})
	// The profile that the child made again has another name, so it is opened with the same one.
	p := open(t, filepath.Join(folder, "browser"))
	bridge, err := NewBridge(BridgeConfig{Profiles: p, Browser: func() (browser.Browser, error) { return browser.Browser{Name: "Real", Path: program}, nil },
		Env: []string{"HOME=" + folder, "TMPDIR=" + folder, "XDG_CONFIG_HOME=" + folder + "/config", "XDG_CACHE_HOME=" + folder + "/cache", "PATH=/usr/bin:/bin"}})
	if err != nil {
		t.Fatal(err)
	}
	bridge.extra = realTestArguments
	defer bridge.Close()
	s, err := bridge.Open(&Grant{profile: p.List()[0].ID, holder: "a/b", stands: func() bool { return true }})
	if err != nil {
		t.Fatal(err)
	}
	dial(t, s).call("Target.createTarget", `{"url":"`+origin+`/check"}`, "")
	eventually(t, "the cookie is still there", func() bool { return web.count("/check") > 0 })
	bridge.mu.Lock()
	browser := bridge.browsers[p.List()[0].ID]
	bridge.mu.Unlock()
	eventually(t, "a title with the cookie", func() bool {
		browser.mu.Lock()
		defer browser.mu.Unlock()
		for _, address := range browser.pages {
			if strings.HasSuffix(address, "/check") {
				return true
			}
		}
		return false
	})
	result, err := browser.call("", "Target.getTargets", nil, callTimeout)
	if err != nil || !strings.Contains(string(result), "cookie kept=1") {
		time.Sleep(time.Second)
		result, err = browser.call("", "Target.getTargets", nil, callTimeout)
	}
	if !strings.Contains(string(result), "cookie kept=1") {
		t.Errorf("the cookie is gone: %s %v", result, err)
	}
}

// checkPortsAndSecrets looks, while an agent works, at what listens, and at where the token is.
func checkPortsAndSecrets(t *testing.T, r *real, s *Session, browser *controlled) {
	t.Helper()
	// Every socket that listens, by its inode.
	listening := map[string]string{}
	for _, table := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		body, err := os.ReadFile(table)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(body), "\n")[1:] {
			if f := strings.Fields(line); len(f) > 9 && f[3] == "0A" {
				listening[f[9]] = f[1]
			}
		}
	}
	// This process is the FoxTerm of the test, with the site of the test too.
	pids := sessionOf(browser.cmd.Process.Pid)
	entries, _ := os.ReadDir("/proc")
	if len(pids) < 3 {
		t.Fatalf("found only %d processes of the browser", len(pids))
	}
	ports := func(pid int) []string {
		var found []string
		folder := "/proc/" + strconv.Itoa(pid) + "/fd"
		fds, _ := os.ReadDir(folder)
		for _, fd := range fds {
			if to, err := os.Readlink(filepath.Join(folder, fd.Name())); err == nil {
				if inode, ok := strings.CutPrefix(to, "socket:["); ok {
					if address, ok := listening[strings.TrimSuffix(inode, "]")]; ok {
						found = append(found, address)
					}
				}
			}
		}
		return found
	}
	for _, pid := range pids {
		if found := ports(pid); len(found) != 0 {
			t.Errorf("a process of the browser listens: %v", found)
		}
	}
	_, authorization := endpoint(t, s)
	address, _ := endpoint(t, s)
	port, _ := strconv.Atoi(address[strings.Index(address, "127.0.0.1:")+10 : strings.Index(address, "/devtools")])
	own := ports(os.Getpid())
	// The site of the test, and the bridge.
	want := "0100007F:" + strings.ToUpper(strconv.FormatInt(int64(port), 16))
	if len(own) != 2 || !slices.ContainsFunc(own, func(a string) bool { return strings.HasSuffix(a, want[9:]) && strings.HasPrefix(a, "0100007F:") }) {
		t.Errorf("this process listens on %v, with the bridge on %s", own, want)
	}
	t.Logf("%d processes of the browser, none listens; FoxTerm listens on the bridge %s and the test site only", len(pids), want)

	token := []byte(strings.TrimPrefix(authorization, "Bearer "))
	read := 0
	for _, e := range entries {
		for _, file := range []string{"cmdline", "environ"} {
			body, err := os.ReadFile("/proc/" + e.Name() + "/" + file)
			if err != nil {
				continue
			}
			read++
			if bytes.Contains(body, token) {
				t.Errorf("the token is in the %s of process %s", file, e.Name())
			}
		}
	}
	if _, err := os.Stat(filepath.Join(r.folder, "profiles", r.profile.ID, "DevToolsActivePort")); err == nil {
		t.Error("the browser has a port for debugging")
	}
	t.Logf("the token is in none of the %d argument lists and environments that can be read", read)
}
