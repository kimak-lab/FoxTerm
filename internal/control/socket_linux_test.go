package control

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// login sets up the folders of a user who is logged in, away from the real ones. It returns the
// runtime folder.
func login(t *testing.T, mode os.FileMode) string {
	t.Helper()
	// Short, because the path of a socket is limited to about 104 bytes.
	base, err := os.MkdirTemp("", "aci")
	if err != nil {
		t.Fatal(err)
	}
	old := runUser
	runUser = base
	t.Cleanup(func() { runUser = old; os.RemoveAll(base) })
	t.Setenv("XDG_CACHE_HOME", filepath.Join(base, "cache"))
	t.Setenv("FOXTERM_SOCKET", "")
	dir := filepath.Join(base, strconv.Itoa(os.Getuid()))
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, mode); err != nil {
		t.Fatal(err)
	}
	return dir
}

func socketPath(t *testing.T, runtimeDir string) string {
	t.Helper()
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)
	path, err := SocketPath()
	if err != nil {
		t.Fatal(err)
	}
	return path
}

// An MCP server that is started without XDG_RUNTIME_DIR must find the running app, and not open
// a second one.
func TestSingleInstanceWithoutRuntimeDir(t *testing.T) {
	dir := login(t, 0o700)
	first := socketPath(t, dir)
	l, ok, err := Listen(first)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	defer l.Close()

	second := socketPath(t, "")
	if second != first {
		t.Errorf("the socket is %s, and without the variable %s", first, second)
	}
	other, ok, err := Listen(second)
	if ok {
		other.Close()
		t.Error("a second instance could start")
	} else if err != nil {
		t.Error(err)
	}
}

// Without a private runtime folder, the socket stays in the cache folder.
func TestSocketFallsBackToCache(t *testing.T) {
	for name, mode := range map[string]os.FileMode{"missing": 0, "open to others": 0o755} {
		t.Run(name, func(t *testing.T) {
			dir := login(t, mode)
			if mode == 0 {
				if err := os.Remove(dir); err != nil {
					t.Fatal(err)
				}
			}
			want := filepath.Join(os.Getenv("XDG_CACHE_HOME"), "foxterm", "control.sock")
			if got := socketPath(t, ""); got != want {
				t.Errorf("got %s, want %s", got, want)
			}
		})
	}
}
