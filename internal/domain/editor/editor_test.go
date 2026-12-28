package editor

import (
	"slices"
	"testing"
)

func TestArguments(t *testing.T) {
	for name, c := range map[string]struct {
		id     ID
		target Target
		want   []string
	}{
		"folder":                 {VSCode, Target{Folder: "/src/my app"}, []string{"-n", "/src/my app"}},
		"file":                   {VSCode, Target{Folder: "/src", File: "/src/a b.go", Line: 12, Column: 3}, []string{"-n", "--goto", "/src", "/src/a b.go:12:3"}},
		"file without a line":    {Cursor, Target{Folder: "/src", File: "/src/ü#1%.go"}, []string{"-n", "--goto", "/src", "/src/ü#1%.go:1:1"}},
		"file with a colon":      {VSCode, Target{Folder: "/src", File: "/src/a:12", Line: 5}, []string{"-n", "/src", "/src/a:12"}},
		"folder with a colon":    {Cursor, Target{Folder: "/s:1", File: "/s:1/a", Line: 5}, []string{"-n", "/s:1", "/s:1/a"}},
		"file on Windows":        {VSCode, Target{Folder: `C:\src`, File: `C:\src\a.go`, Line: 2}, []string{"-n", "--goto", `C:\src`, `C:\src\a.go:2:1`}},
		"folder in Zed":          {Zed, Target{Folder: "/src"}, []string{"-n", "/src"}},
		"file in Zed":            {Zed, Target{Folder: "/src", File: "/src/a:12", Line: 5}, []string{"-n", "/src", "/src/a:12:5:1"}},
		"remote folder":          {VSCode, Target{Computer: "k7", Folder: "/src/my.app #1"}, []string{"-n", "--folder-uri", "vscode-remote://ssh-remote+foxterm-k7/src/my.app%20%231"}},
		"remote file":            {Cursor, Target{Computer: "k7", Folder: "/src", File: "/src/50%.go", Line: 7, Column: 2}, []string{"-n", "--goto", "--folder-uri", "vscode-remote://ssh-remote+foxterm-k7/src", "--file-uri", "vscode-remote://ssh-remote+foxterm-k7/src/50%25.go:7:2"}},
		"remote file, colon":     {VSCode, Target{Computer: "k7", Folder: "/src", File: "/src/a:12"}, []string{"-n", "--folder-uri", "vscode-remote://ssh-remote+foxterm-k7/src", "--file-uri", "vscode-remote://ssh-remote+foxterm-k7/src/a:12"}},
		"remote file on Windows": {VSCode, Target{Computer: "k7", Folder: "/C:/src", File: "/C:/src/a.go"}, []string{"-n", "--goto", "--folder-uri", "vscode-remote://ssh-remote+foxterm-k7/C:/src", "--file-uri", "vscode-remote://ssh-remote+foxterm-k7/C:/src/a.go:1:1"}},
		"remote folder in Zed":   {Zed, Target{Computer: "k7", Folder: "/src/my app"}, []string{"-n", "ssh://foxterm-k7/src/my%20app"}},
		"remote file in Zed":     {Zed, Target{Computer: "k7", Folder: "/src", File: "/src/ü?.go", Line: 3}, []string{"-n", "ssh://foxterm-k7/src", "ssh://foxterm-k7/src/%C3%BC%3F.go:3:1"}},
	} {
		got, err := Arguments(c.id, c.target)
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%s:\n got %q %v\nwant %q", name, got, err, c.want)
		}
	}
	for _, target := range []Target{{}, {Folder: "--user-data-dir=/x"}, {Folder: "/src", File: "-x"}} {
		if got, err := Arguments(VSCode, target); err == nil {
			t.Errorf("%+v: got %q", target, got)
		}
	}
	if got, err := Arguments("vim", Target{Folder: "/src"}); err == nil {
		t.Errorf("unknown editor: got %q", got)
	}
}

func TestAllHaveArguments(t *testing.T) {
	for _, id := range All {
		if _, err := Arguments(id, Target{Folder: "/src"}); err != nil || !id.Known() || id.Name() == string(id) {
			t.Errorf("%s: %v", id, err)
		}
	}
	if ID("vim").Known() {
		t.Error("vim is known")
	}
}

func TestRemotePath(t *testing.T) {
	for _, c := range []struct{ folder, path, want string }{
		{"/src/app", "", "/src/app"},
		{"/src/app/", "a/b c.go", "/src/app/a/b c.go"},
		{"/", "etc", "/etc"},
		{"/src", `back\slash`, `/src/back\slash`},
		{"/src", "-x", "/src/-x"},
		{`C:\src\app`, "a/b.go", "/C:/src/app/a/b.go"},
		{"d:/src", "", "/d:/src"},
		{`C:\`, "", "/C:/"},
	} {
		if got, err := RemotePath(c.folder, c.path); err != nil || got != c.want {
			t.Errorf("%q %q: got %q %v, want %q", c.folder, c.path, got, err, c.want)
		}
	}
	for _, c := range [][2]string{
		{"", ""}, {"src", ""}, {"~/src", ""}, {"-x", ""}, {`\\server\share`, ""}, {"C:src", ""},
		{"/src/../etc", ""}, {"/src", ".."}, {"/src", "a/../../b"}, {"/src", "/etc"}, {"/src", "a//b"}, {"/src", "./a"}, {"/src", "a/"},
		{`C:\src`, `..\x`}, {"/src", "a\nb"}, {"/s\x00", ""}, {"/src", "\xff"},
	} {
		if got, err := RemotePath(c[0], c[1]); err == nil {
			t.Errorf("%q: got %q", c, got)
		}
	}
}
