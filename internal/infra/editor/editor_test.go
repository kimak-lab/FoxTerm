package editor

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

	"foxterm/internal/domain/editor"
)

// The test program stands in for an editor when the first variable names the file to record the start in. The
// second one is the code to end with, or "stay".
const (
	standInEnv = "FOXTERM_EDITOR_STANDIN"
	endEnv     = "FOXTERM_EDITOR_END"
)

type started struct {
	PID  int
	Args []string
	Env  []string
}

func TestMain(m *testing.M) {
	out := os.Getenv(standInEnv)
	if out == "" {
		os.Exit(m.Run())
	}
	body, _ := json.Marshal(started{os.Getpid(), os.Args[1:], os.Environ()})
	// Renamed, so that the test never reads half of it.
	if os.WriteFile(out+".part", body, 0o600) != nil || os.Rename(out+".part", out) != nil {
		os.Exit(100)
	}
	if os.Getenv(endEnv) == "stay" {
		time.Sleep(20 * time.Second)
	}
	code, _ := strconv.Atoi(os.Getenv(endEnv))
	os.Exit(code)
}

// open starts the stand-in, and returns what it was started with.
func open(t *testing.T, end string, args []string, env ...string) (started, error) {
	t.Helper()
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "started.json")
	env = append(append(os.Environ(), standInEnv+"="+out, endEnv+"="+end, "GORACE=atexit_sleep_ms=0"), env...)
	openErr := System{Env: env}.Open(editor.Editor{ID: editor.Zed, Name: "Zed", Path: program}, args)
	for start := time.Now(); ; time.Sleep(10 * time.Millisecond) {
		if body, err := os.ReadFile(out); err == nil {
			var s started
			if err := json.Unmarshal(body, &s); err != nil {
				t.Fatal(err)
			}
			return s, openErr
		}
		if time.Since(start) > 10*time.Second {
			t.Fatalf("the editor was not started: %v", openErr)
		}
	}
}

func TestOpen(t *testing.T) {
	args := []string{"-n", "/src/my app", `/src/a"b$c;d.go:1:1`}
	got, err := open(t, "0", args, "VSCODE_IPC_HOOK_CLI=/x", "ELECTRON_RUN_AS_NODE=1", "CLAUDECODE=1", "MINE=kept")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Args, args) {
		t.Errorf("got %q", got.Args)
	}
	if !slices.Contains(got.Env, "MINE=kept") {
		t.Error("a variable of the user is gone")
	}
	for _, kv := range got.Env {
		if name, _, _ := strings.Cut(kv, "="); slices.Contains(append(inherited, "CLAUDECODE"), name) {
			t.Errorf("the editor got %s", kv)
		}
	}
}

func TestOpenReportsAnEditorThatFails(t *testing.T) {
	if _, err := open(t, "1", nil); err == nil || !strings.Contains(err.Error(), "Zed") {
		t.Error(err)
	}
	gone := editor.Editor{Name: "Zed", Path: filepath.Join(t.TempDir(), "zed")}
	if err := (System{}).Open(gone, nil); err == nil || !strings.Contains(err.Error(), "Zed") {
		t.Error(err)
	}
}

func TestOpenDoesNotWaitForAnEditorThatStays(t *testing.T) {
	before := earlyExit
	earlyExit = 200 * time.Millisecond
	t.Cleanup(func() { earlyExit = before })
	begin := time.Now()
	got, err := open(t, "stay", nil)
	if err != nil {
		t.Error(err)
	}
	if took := time.Since(begin); took > 10*time.Second {
		t.Errorf("took %v", took)
	}
	p, err := os.FindProcess(got.PID)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Kill(); err != nil {
		t.Errorf("the editor was gone: %v", err)
	}
}

// program makes a file that could be run. It is never run.
func program(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("not a real program"), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestFind(t *testing.T) {
	dir := t.TempDir()
	usual := program(t, filepath.Join(dir, "usual", "ed.exe"))
	tools := program(t, filepath.Join(dir, "tools", "ed.exe"))
	project := program(t, filepath.Join(dir, "project", "bin", "ed.exe"))
	mine := program(t, filepath.Join(dir, "mine", "other.exe"))
	pathList := strings.Join([]string{"bin", filepath.Dir(project), filepath.Dir(tools)}, string(filepath.ListSeparator))
	avoid := []string{filepath.Join(dir, "project")}
	at := func(chosen string, paths ...string) string {
		t.Helper()
		list := []candidate{{id: editor.Cursor, commands: []string{"ed.exe"}, paths: paths}}
		got := find(list, map[editor.ID]string{editor.Cursor: chosen}, pathList, avoid)
		if len(got) != 1 || got[0].ID != editor.Cursor || got[0].Name != "Cursor" {
			t.Fatalf("got %+v", got)
		}
		return got[0].Path
	}
	if got := at("", filepath.Join(dir, "none.exe"), usual); got != usual {
		t.Errorf("the usual place: %q", got)
	}
	if got := at(""); got != tools {
		t.Errorf("in PATH, but not in a project: %q", got)
	}
	if got := at(mine, usual); got != mine {
		t.Errorf("chosen: %q", got)
	}
	if got := at(filepath.Join(dir, "gone.exe"), usual); got != "" {
		t.Errorf("%q stands in for the chosen one", got)
	}
}

func TestFindKnowsAllEditors(t *testing.T) {
	var ids []editor.ID
	for _, e := range (System{Env: []string{"HOME=" + t.TempDir()}}).Find(nil) {
		ids = append(ids, e.ID)
	}
	if !slices.Equal(ids, editor.All) {
		t.Errorf("got %q", ids)
	}
}

func TestCheck(t *testing.T) {
	dir := t.TempDir()
	good := program(t, filepath.Join(dir, "ed.exe"))
	if err := Check(good); err != nil {
		t.Error(err)
	}
	t.Chdir(dir)
	for _, path := range []string{"", "ed.exe", dir, good + "x"} {
		if err := Check(path); err == nil {
			t.Errorf("%q: accepted", path)
		}
	}
}

func TestRemoteNote(t *testing.T) {
	for i, c := range []struct {
		extensions []string
		note       bool
	}{
		{nil, true},
		{[]string{"ms-vscode-remote.remote-containers-0.466.0", "ms-vscode-remote.remote-ssh-edit-0.87.0"}, true},
		{[]string{"ms-vscode-remote.remote-ssh-edit-0.87.0", "ms-vscode-remote.remote-ssh-0.120.0"}, false},
	} {
		home := filepath.Join(t.TempDir(), fmt.Sprint(i))
		for _, name := range c.extensions {
			if err := os.MkdirAll(filepath.Join(home, ".vscode", "extensions", name), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		if got := remoteNote(editor.VSCode, home); (got != "") != c.note {
			t.Errorf("%q: %q", c.extensions, got)
		}
	}
	if remoteNote(editor.Zed, "/") != "" || remoteNote(editor.Cursor, "/") == "" {
		t.Error("only Cursor needs a note")
	}
}
