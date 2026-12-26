package browser

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"foxterm/internal/domain/browser"
)

// The test program stands in for a browser when this variable names the file to record the start in.
const (
	standInEnv      = "FOXTERM_STANDIN"
	standInExitEnv  = "FOXTERM_STANDIN_EXIT"
	standInSleepEnv = "FOXTERM_STANDIN_SLEEP"
)

// started is what the stand-in records.
type started struct {
	PID  int
	Args []string
	Env  []string
}

func TestMain(m *testing.M) {
	// The guard of the browser tools, as FoxTerm runs it, and a server for it to guard.
	if len(os.Args) > 1 && os.Args[1] == ProxyCommand {
		if err := RunProxy(os.Args[2:], os.Stdin, os.Stdout, os.Stderr); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	if os.Getenv(fakeServerEnv) != "" {
		fakeServer()
		os.Exit(0)
	}
	out := os.Getenv(standInEnv)
	if out == "" {
		os.Exit(m.Run())
	}
	body, err := json.Marshal(started{PID: os.Getpid(), Args: os.Args[1:], Env: os.Environ()})
	if err == nil {
		// Renamed, so that the test never reads half of it.
		err = os.WriteFile(out+".part", body, 0o600)
	}
	if err == nil {
		err = os.Rename(out+".part", out)
	}
	if err != nil {
		os.Exit(100)
	}
	if d, err := time.ParseDuration(os.Getenv(standInSleepEnv)); err == nil {
		time.Sleep(d)
	}
	code, _ := strconv.Atoi(os.Getenv(standInExitEnv))
	os.Exit(code)
}

// standIn returns a browser that only records how it is started, the environment for it, and a
// function that waits for that record.
func standIn(t *testing.T, extra ...string) (browser.Browser, []string, func() started) {
	t.Helper()
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "started.json")
	// Without the second one, a program with the race detector waits a second before it ends.
	env := append(os.Environ(), standInEnv+"="+out, "GORACE=atexit_sleep_ms=0")
	env = append(env, extra...)
	return browser.Browser{Name: "Stand-in", Path: program, Install: browser.Regular, Supported: true}, env, func() started {
		t.Helper()
		for start := time.Now(); ; time.Sleep(10 * time.Millisecond) {
			body, err := os.ReadFile(out)
			if err == nil {
				var s started
				if err := json.Unmarshal(body, &s); err != nil {
					t.Fatal(err)
				}
				return s
			}
			if time.Since(start) > 20*time.Second {
				t.Fatal("the browser was not started")
			}
		}
	}
}

func waitForExit(t *testing.T, d time.Duration) {
	t.Helper()
	before := earlyExit
	earlyExit = d
	t.Cleanup(func() { earlyExit = before })
}

func TestParseAddress(t *testing.T) {
	for text, want := range map[string]string{
		"http://localhost:5173":                "http://localhost:5173",
		"  https://example.com/a?b=1&c=%20#d ": "https://example.com/a?b=1&c=%20#d",
		"HTTPS://Example.com":                  "HTTPS://Example.com",
		"http://[::1]:8080/x":                  "http://[::1]:8080/x",
		"http://bücher.example/ü":              "http://bücher.example/ü",
		"localhost":                            "http://localhost",
		"localhost:5173/app?x=1":               "http://localhost:5173/app?x=1",
		"LocalHost:3000":                       "http://LocalHost:3000",
		"127.0.0.1:8000":                       "http://127.0.0.1:8000",
		"0.0.0.0:8000/":                        "http://0.0.0.0:8000/",
		"[::1]:5173":                           "http://[::1]:5173",
		`http://localhost/?q="a"`:              "http://localhost/?q=%22a%22",
		`http://localhost/?path=a\b`:           `http://localhost/?path=a\b`,
		"http://localhost/?u=file:///etc":      "http://localhost/?u=file:///etc",
		"http://-x.example":                    "http://-x.example",
	} {
		got, err := browser.ParseAddress(text)
		if err != nil || got != want {
			t.Errorf("%q: %q %v, want %q", text, got, err, want)
		}
		// Open checks what it gets again.
		if again, err := browser.ParseAddress(got); err != nil || again != got {
			t.Errorf("%q again: %q %v", got, again, err)
		}
	}
}

// hostile are texts that must never reach a browser.
var hostile = []string{
	"", "   ",
	// Other schemes.
	"file:///etc/passwd", "FILE:///etc/passwd", "file:/etc/passwd", "file:etc", "javascript:alert(1)", "JavaScript://%0aalert(1)",
	"data:text/html,<script>alert(1)</script>", "chrome://settings", "chrome-extension://abc/x.html", "brave://settings", "edge://flags",
	"about:blank", "view-source:http://localhost", "blob:http://localhost/1", "ftp://example.com", "ws://localhost:1", "mailto:a@example.com",
	"vbscript:x", "ms-msdt:/id", "search-ms:query=x", "httpx://localhost", "httpſ://localhost", " \tfile:///etc/passwd",
	// Options of the browser, and more than one argument.
	"--remote-debugging-port=9222", "--headless", "-incognito", "--user-data-dir=/tmp/x", "--renderer-cmd-prefix=sh", "/prefetch:1",
	"--gpu-launcher=id http://localhost", "http://localhost --remote-debugging-port=9222", "http://localhost\t--headless",
	"http://localhost\n--headless", "http://localhost\r\n--headless", "localhost:1 --headless",
	// Paths.
	"/etc/passwd", "./index.html", "index.html", `C:\Windows\notepad.exe`, `\\server\share`, "//example.com", "~/x",
	// No scheme, and not this computer.
	"example.com", "localhost.example.com", "localhost@example.com", "localhost:5173@example.com", "127.0.0.1.example.com", "10.0.0.1:80", "localhost:abc",
	// Addresses that read as something else than they seem.
	"http://", "http:///etc/passwd", "http:/localhost", "http:localhost", "http://:80", "http://user@example.com", "http://user:secret@example.com",
	"http://localhost@example.com", `http://localhost\@example.com`, `http:\\localhost`, `http://example.com\.localhost/`,
	"http://localhost:99999", "http://localhost:0", "http://local host", "http://localhost/\u202egnp.exe", "http://localhost/\u200b",
	"http://localhost/\x00", "http://localhost/\x1b[2J", "http://localhost/\u00a0x", "http://localhost/\xff",
	"http://localhost/" + strings.Repeat("a", browser.MaxAddress),
}

func TestParseAddressRefuses(t *testing.T) {
	for _, text := range hostile {
		if got, err := browser.ParseAddress(text); err == nil {
			t.Errorf("%q: accepted as %q", text, got)
		} else if err.Error() == "" || strings.Contains(err.Error(), "secret") {
			t.Errorf("%q: %v", text, err)
		}
	}
}

func TestOpen(t *testing.T) {
	waitForExit(t, 20*time.Second)
	p := open(t, t.TempDir())
	profile := create(t, p, "Work", browser.Personal)
	b, env, wait := standIn(t, "CLAUDECODE=1", "FOXTERM_CHILD=1")

	// The browser ends at once without an error, as it does when the profile is open already.
	if err := p.Open(b, profile.ID, "localhost:5173", env); err != nil {
		t.Fatal(err)
	}
	s := wait()
	folder := filepath.Join(p.folder, profilesFolder, profile.ID)
	want := []string{"--user-data-dir=" + folder, "--no-first-run", "--no-default-browser-check", "--", "http://localhost:5173"}
	if !slices.Equal(s.Args, want) {
		t.Errorf("arguments %q, want %q", s.Args, want)
	}
	// The environment of a shell, without what belongs to the session that FoxTerm was started in.
	for _, kv := range s.Env {
		if name, _, _ := strings.Cut(kv, "="); name == "CLAUDECODE" || name == "FOXTERM_CHILD" {
			t.Errorf("the browser got %s", kv)
		}
	}
	if !slices.Contains(s.Env, "TERM=xterm-256color") {
		t.Error("not the environment of a shell")
	}
	if got, _ := p.Get(profile.ID); !got.OpenedAsPersonal {
		t.Error("not recorded as used")
	}
}

func TestOpenWithoutAddress(t *testing.T) {
	waitForExit(t, 20*time.Second)
	p := open(t, t.TempDir())
	profile := create(t, p, "Work", browser.Personal)
	b, env, wait := standIn(t)
	if err := p.Open(b, profile.ID, "", env); err != nil {
		t.Fatal(err)
	}
	if args := wait().Args; len(args) != 3 || slices.Contains(args, "--") {
		t.Errorf("arguments %q", args)
	}
}

func TestOpenRefusesHostileAddresses(t *testing.T) {
	p := open(t, t.TempDir())
	profile := create(t, p, "Work", browser.Personal)
	// A browser that does not exist, so that starting it would give another error.
	b := browser.Browser{Name: "None", Path: filepath.Join(t.TempDir(), "none.exe")}
	for _, text := range hostile {
		if text == "" { // an address is left out on purpose then
			continue
		}
		_, want := browser.ParseAddress(text)
		if err := p.Open(b, profile.ID, text, os.Environ()); err == nil || want == nil || err.Error() != want.Error() {
			t.Errorf("%q: %v, want %v", text, err, want)
		}
	}
	if got, _ := p.Get(profile.ID); got.OpenedAsPersonal {
		t.Error("a refused address counts as a use of the profile")
	}
}

// Chrome can end like this when the profile is open already, and its browser takes the address.
func TestOpenAcceptsAHandOver(t *testing.T) {
	waitForExit(t, 20*time.Second)
	p := open(t, t.TempDir())
	profile := create(t, p, "Work", browser.Personal)
	b, env, _ := standIn(t, standInExitEnv+"="+strconv.Itoa(processNotified))
	if err := p.Open(b, profile.ID, "http://localhost", env); err != nil {
		t.Error(err)
	}
}

func TestOpenReportsABrowserThatFails(t *testing.T) {
	waitForExit(t, 20*time.Second)
	p := open(t, t.TempDir())
	profile := create(t, p, "Work", browser.Personal)
	b, env, _ := standIn(t, standInExitEnv+"=3")
	err := p.Open(b, profile.ID, "http://localhost/private", env)
	if err == nil || !strings.Contains(err.Error(), "exit status 3") || strings.Contains(err.Error(), "private") {
		t.Errorf("%v", err)
	}
	missing := browser.Browser{Name: "Gone", Path: filepath.Join(t.TempDir(), "gone.exe")}
	if err := p.Open(missing, profile.ID, "http://localhost/private", env); err == nil || !strings.Contains(err.Error(), "Cannot start Gone") || strings.Contains(err.Error(), "private") {
		t.Errorf("%v", err)
	}
	if err := p.Open(b, "0000000000000000", "http://localhost", env); err == nil {
		t.Error("a profile that does not exist")
	}
}
