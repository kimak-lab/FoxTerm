package session

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestLocalBinInPath(t *testing.T) {
	const added = "PATH=/home/u/.local/bin:"
	for name, c := range map[string]struct{ env, want []string }{
		"missing":          {[]string{"HOME=/home/u", "PATH=/usr/bin:/bin"}, []string{"HOME=/home/u", added + "/usr/bin:/bin"}},
		"present":          {[]string{"PATH=/usr/bin:/home/u/.local/bin:/bin", "HOME=/home/u"}, []string{"PATH=/usr/bin:/home/u/.local/bin:/bin", "HOME=/home/u"}},
		"trailing slash":   {[]string{"HOME=/home/u", "PATH=/bin:/home/u/.local/bin/"}, []string{"HOME=/home/u", "PATH=/bin:/home/u/.local/bin/"}},
		"only similar":     {[]string{"HOME=/home/u", "PATH=/home/u/.local/bin2:/bin"}, []string{"HOME=/home/u", added + "/home/u/.local/bin2:/bin"}},
		"last PATH counts": {[]string{"HOME=/home/u", "PATH=/home/u/.local/bin", "PATH=/bin"}, []string{"HOME=/home/u", added + "/bin"}},
		"empty PATH":       {[]string{"HOME=/home/u", "PATH="}, []string{"HOME=/home/u", added + systemPath}},
		"no PATH":          {[]string{"HOME=/home/u"}, []string{"HOME=/home/u", added + systemPath}},
		"empty HOME":       {[]string{"HOME=", "PATH=/bin"}, []string{"HOME=", "PATH=/bin"}},
		"no HOME":          {[]string{"PATH=/bin"}, []string{"PATH=/bin"}},
		"relative HOME":    {[]string{"HOME=u", "PATH=/bin"}, []string{"HOME=u", "PATH=/bin"}},
	} {
		input := slices.Clone(c.env)
		want := append(slices.Clone(c.want), "TERM=xterm-256color", "COLORTERM=truecolor")
		if got := ShellEnv(c.env); !slices.Equal(got, want) {
			t.Errorf("%s: shell got %q, want %q", name, got, want)
		}
		if got := ChildEnv(c.env); !slices.Equal(got, append(want, ChildMarker+"=1")) {
			t.Errorf("%s: child got %q", name, got)
		}
		if !slices.Equal(c.env, input) {
			t.Errorf("%s: the caller's environment was changed to %q", name, c.env)
		}
	}
}

// The program in the PTY must see the new PATH, for every type of terminal.
func TestLocalBinReachesProgram(t *testing.T) {
	home := t.TempDir()
	program := filepath.Join(home, "program")
	script := "#!/bin/sh\nprintf %s \"$PATH\" > path.tmp && mv path.tmp path\n"
	if err := os.WriteFile(program, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	m, err := NewManager(Config{
		Options: Options{Claude: program, Codex: program, Shell: program},
		Hook:    []string{"true"}, Env: []string{"HOME=" + home, "PATH=/usr/bin:/bin"},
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
		if want := filepath.Join(home, ".local", "bin") + ":/usr/bin:/bin"; string(got) != want {
			t.Errorf("%s: PATH = %q, want %q", kind, got, want)
		}
	}
}
