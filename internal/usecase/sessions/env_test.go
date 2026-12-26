package sessions

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"foxterm/internal/domain/session"
	"foxterm/internal/infra/agentcli"
	"foxterm/internal/infra/local"
)

// pathFile makes this test binary a program that writes its PATH to the file with that name. A script
// would not run on Windows.
const pathFile = "FOXTERM_TEST_PATH_FILE"

// ActAsProgram is fakecli.Run. The tests of package sessions_test set it, because this package cannot
// import fakecli, which imports it.
var ActAsProgram = func() bool { return false }

func TestMain(m *testing.M) {
	if name := os.Getenv(pathFile); name != "" {
		tmp := name + ".tmp"
		if err := errors.Join(os.WriteFile(tmp, []byte(os.Getenv("PATH")), 0o600), os.Rename(tmp, name)); err != nil {
			panic(err)
		}
		return
	}
	if ActAsProgram() {
		return
	}
	os.Exit(m.Run())
}

// The program in the PTY must see the new PATH, for every type of terminal.
func TestLocalBinReachesProgram(t *testing.T) {
	home := t.TempDir()
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	env := []string{"PATH=/usr/bin:/bin"}
	homeEnv := "HOME"
	if runtime.GOOS == "windows" {
		env, homeEnv = []string{`PATH=C:\usr\bin;C:\bin`}, "USERPROFILE"
	}
	want := filepath.Join(home, ".local", "bin") + string(filepath.ListSeparator) + strings.TrimPrefix(env[0], "PATH=")
	m, err := NewManager(Config{
		Ports:   local.Ports(agentcli.Config{Hook: []string{"true"}, Env: append(env, homeEnv+"="+home, pathFile+"=path")}),
		Options: session.Options{Claude: program, Codex: program, Shell: program},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Shutdown)
	for _, kind := range []session.Kind{session.Claude, session.Codex, session.Shell} {
		dir := t.TempDir()
		p, err := m.CreateProject(string(kind), dir)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.Start(session.StartOptions{ProjectID: p.ID, Kind: kind}); err != nil {
			t.Fatal(err)
		}
		var got []byte
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			if got, err = os.ReadFile(filepath.Join(dir, "path")); err == nil {
				break
			}
		}
		if string(got) != want {
			t.Errorf("%s: PATH = %q, want %q", kind, got, want)
		}
	}
}
