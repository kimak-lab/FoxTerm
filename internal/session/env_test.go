package session

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// pathFile makes this test binary a program that writes its PATH to the file with that name. A script
// would not run on Windows.
const pathFile = "FOXTERM_TEST_PATH_FILE"

// ActAsProgram is fakecli.Run. The tests of package session_test set it, because this package cannot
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

// native turns variables with Unix paths into ones for this system. SYSTEM stands for systemPath.
func native(env []string) []string {
	out := make([]string, len(env))
	for i, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		if name == "HOME" {
			name = homeEnv()
		}
		paths := strings.Split(value, ":")
		for j, p := range paths {
			if p == "SYSTEM" {
				paths[j] = systemPath(nil)
			} else if runtime.GOOS == "windows" && strings.HasPrefix(p, "/") {
				paths[j] = "C:" + filepath.FromSlash(p)
			}
		}
		out[i] = name + "=" + strings.Join(paths, string(filepath.ListSeparator))
	}
	return out
}

func TestLocalBinInPath(t *testing.T) {
	const added = "PATH=/home/u/.local/bin:"
	for name, c := range map[string]struct{ env, want []string }{
		"missing":          {[]string{"HOME=/home/u", "PATH=/usr/bin:/bin"}, []string{"HOME=/home/u", added + "/usr/bin:/bin"}},
		"present":          {[]string{"PATH=/usr/bin:/home/u/.local/bin:/bin", "HOME=/home/u"}, []string{"PATH=/usr/bin:/home/u/.local/bin:/bin", "HOME=/home/u"}},
		"trailing slash":   {[]string{"HOME=/home/u", "PATH=/bin:/home/u/.local/bin/"}, []string{"HOME=/home/u", "PATH=/bin:/home/u/.local/bin/"}},
		"only similar":     {[]string{"HOME=/home/u", "PATH=/home/u/.local/bin2:/bin"}, []string{"HOME=/home/u", added + "/home/u/.local/bin2:/bin"}},
		"last PATH counts": {[]string{"HOME=/home/u", "PATH=/home/u/.local/bin", "PATH=/bin"}, []string{"HOME=/home/u", added + "/bin"}},
		"empty PATH":       {[]string{"HOME=/home/u", "PATH="}, []string{"HOME=/home/u", added + "SYSTEM"}},
		"no PATH":          {[]string{"HOME=/home/u"}, []string{"HOME=/home/u", added + "SYSTEM"}},
		"empty HOME":       {[]string{"HOME=", "PATH=/bin"}, []string{"HOME=", "PATH=/bin"}},
		"no HOME":          {[]string{"PATH=/bin"}, []string{"PATH=/bin"}},
		"relative HOME":    {[]string{"HOME=u", "PATH=/bin"}, []string{"HOME=u", "PATH=/bin"}},
	} {
		env := native(c.env)
		input := slices.Clone(env)
		want := append(native(c.want), "TERM=xterm-256color", "COLORTERM=truecolor")
		if got := ShellEnv(env); !slices.Equal(got, want) {
			t.Errorf("%s: shell got %q, want %q", name, got, want)
		}
		if got := ChildEnv(env); !slices.Equal(got, append(want, ChildMarker+"=1")) {
			t.Errorf("%s: child got %q", name, got)
		}
		if !slices.Equal(env, input) {
			t.Errorf("%s: the caller's environment was changed to %q", name, env)
		}
	}
}

func TestLocalBinIgnoresCaseOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("the case of letters matters here")
	}
	const home = `UserProfile=C:\Users\u`
	for path, want := range map[string]string{
		`Path=C:\Windows`:                        `PATH=C:\Users\u\.local\bin;C:\Windows`,
		`Path=C:\Windows;c:\users\U\.LOCAL\bin\`: `Path=C:\Windows;c:\users\U\.LOCAL\bin\`,
	} {
		if got := addLocalBin([]string{home, path}); !slices.Equal(got, []string{home, want}) {
			t.Errorf("%s: %q", path, got)
		}
	}
}

// The program in the PTY must see the new PATH, for every type of terminal.
func TestLocalBinReachesProgram(t *testing.T) {
	home := t.TempDir()
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	env := native([]string{"PATH=/usr/bin:/bin"})
	want := filepath.Join(home, ".local", "bin") + string(filepath.ListSeparator) + strings.TrimPrefix(env[0], "PATH=")
	m, err := NewManager(Config{
		Options: Options{Claude: program, Codex: program, Shell: program},
		Hook:    []string{"true"}, Env: append(env, homeEnv()+"="+home, pathFile+"=path"),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Shutdown)
	for _, kind := range []Kind{Claude, Codex, Shell} {
		dir := t.TempDir()
		p, err := m.CreateProject(string(kind), dir)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.Start(StartOptions{ProjectID: p.ID, Kind: kind}); err != nil {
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
