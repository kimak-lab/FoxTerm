package procenv

import (
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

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

func TestChildEnv(t *testing.T) {
	got := ChildEnv([]string{"CLAUDECODE=1", "CLAUDE_CODE_MESSAGING_TOKEN=x", "TMUX=y", "TERM=dumb", "CLAUDE_CONFIG_DIR=/c", "PATH=/bin"})
	want := []string{"CLAUDE_CONFIG_DIR=/c", "PATH=/bin", "TERM=xterm-256color", "COLORTERM=truecolor", ChildMarker + "=1"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
}

// A claude that the user runs in a shell is not a child session.
func TestShellEnvHasNoChildMarker(t *testing.T) {
	got := ShellEnv([]string{"CLAUDECODE=1", "SSH_CONNECTION=100.64.0.2 1 100.64.0.1 22", "SSH_CLIENT=x", "SSH_TTY=y", ChildMarker + "=1", "PATH=/bin"})
	if want := []string{"PATH=/bin", "TERM=xterm-256color", "COLORTERM=truecolor"}; !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
}
