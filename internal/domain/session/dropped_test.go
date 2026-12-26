package session

import (
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestCheckDrop(t *testing.T) {
	for status, want := range map[Status]bool{
		Idle: true, Working: true, Running: true,
		Starting: false, Question: false, Permission: false, Confirm: false, Ended: false, Saved: false, "": false, "new": false,
	} {
		if err := CheckDrop(status); (err == nil) != want {
			t.Errorf("%q: %v", status, err)
		}
	}
}

func TestPathsToPaste(t *testing.T) {
	for _, c := range []struct {
		windows bool
		kind    Kind
		paths   []string
		want    []string // nil for an error
	}{
		{false, Claude, []string{"/a/b-c_d.png"}, []string{"/a/b-c_d.png "}},
		{false, Codex, []string{"/a/b c.png", "/d"}, []string{"'/a/b c.png' ", "/d "}},
		{false, Codex, []string{"/it's"}, []string{`'/it'\''s' `}},
		{false, Shell, []string{`/a\b`}, []string{`'/a'\\'b' `}},
		{false, Shell, []string{"/a;rm $HOME `x` !1 *"}, []string{"'/a;rm $HOME `x` !1 *' "}},
		{false, Shell, []string{"/~"}, []string{"'/~' "}},
		{false, Claude, []string{"/gambar é 日本.png"}, []string{"'/gambar é 日本.png' "}},

		{false, Shell, nil, nil},
		{false, Shell, []string{""}, nil},
		{false, Shell, []string{"a"}, nil},
		{false, Shell, []string{"-rf"}, nil},
		{false, Shell, []string{"https://example.com/a"}, nil},
		{false, Shell, []string{"/ok", "/a\nb"}, nil},
		{false, Shell, []string{"/a\rb"}, nil},
		{false, Shell, []string{"/a\x1b[201~b"}, nil},
		{false, Shell, []string{"/a\u009bb"}, nil},
		{false, Shell, []string{"/a\u2028b"}, nil},
		{false, Claude, []string{"/a\u202egnp.exe"}, nil},
		{false, Claude, []string{"/a\u200bb"}, nil},
		{false, Claude, []string{"/a\xffb"}, nil},
		{false, Claude, []string{"/a\ufffdb"}, nil},

		{true, Shell, []string{`C:\a\b.png`}, []string{`C:\a\b.png `}},
		{true, Shell, []string{`C:\a b\it's.png`, `\\host\share\x`}, []string{`"C:\a b\it's.png" `, `\\host\share\x `}},
		{true, Claude, []string{`C:\$a%b%.png`}, []string{`"C:\$a%b%.png" `}},
		{true, Shell, []string{`C:\$a.png`}, nil},
		{true, Shell, []string{`C:\%PATH%`}, nil},
		{true, Shell, []string{"C:\\a`b"}, nil},
		{true, Claude, []string{`C:\a"b`}, nil},
		{true, Claude, []string{"/a"}, nil},
		{true, Claude, []string{`C:a`}, nil},
	} {
		got, err := PathsToPaste(c.kind, c.windows, c.paths)
		if !slices.Equal(got, c.want) || (err == nil) != (c.want != nil) {
			t.Errorf("%q: %q, %v, want %q", c.paths, got, err, c.want)
		}
	}
}

// The shells that are installed read each path as one word, unchanged.
func TestShellsReadPaths(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("these are the rules for other systems, and Windows changes quotes in what a program gets")
	}
	paths := []string{
		"/plain/a.png", "/a b", "/it's", `/a\b`, `/end\`, `/a\'b`, "/$HOME", "/`id`", "/$(id)", "/a;b", "/a&b|c>d<e", "/a*?[b]{c,d}", "/!!", "/#a",
		"/a=b", "/~", `/"a"`, "/100%", "/日本 é", "//x", "/''",
	}
	texts, err := PathsToPaste(Shell, false, paths)
	if err != nil {
		t.Fatal(err)
	}
	tried := false
	for _, shell := range []string{"sh", "dash", "bash", "zsh", "fish"} {
		if _, err := exec.LookPath(shell); err != nil {
			continue
		}
		tried = true
		out, err := exec.Command(shell, "-c", `printf '%s\n' `+strings.Join(texts, "")).Output()
		if err != nil {
			t.Errorf("%s: %v", shell, err)
			continue
		}
		if got := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n"); !slices.Equal(got, paths) {
			t.Errorf("%s reads %q", shell, got)
		}
	}
	if !tried {
		t.Skip("no shell")
	}
}
