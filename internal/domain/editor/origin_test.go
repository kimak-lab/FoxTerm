package editor

import (
	"errors"
	"testing"
	"time"
)

func TestFindOrigin(t *testing.T) {
	const self = "/usr/bin/foxterm"
	roots := map[ID][]string{VSCode: {"/usr/share/code"}, Zed: {"/usr/lib/zed", "/home/u/.local/zed.app"}}
	p := func(path string) Program { return Program{Path: path} }
	fox, ssh, sh, code := p(self), p("/usr/bin/ssh"), p("/bin/sh"), p("/usr/share/code/code")
	tty := func(p Program) Program { p.Terminal = true; return p }
	agent := func(p Program) Program { p.Agent = true; return p }
	first := Program{Path: code.Path, PID: 7, Started: time.Unix(5, 0)}
	desktop := p("/usr/lib/systemd/systemd")
	for name, c := range map[string]struct {
		chain []Program
		want  ID
		err   error
	}{
		"VS Code":                {[]Program{fox, sh, ssh, sh, code, code, first, desktop}, VSCode, nil},
		"Zed":                    {[]Program{fox, ssh, p("/home/u/.local/zed.app/libexec/zed-editor"), desktop}, Zed, nil},
		"editor from a terminal": {[]Program{fox, ssh, tty(code), tty(p("/bin/bash"))}, VSCode, nil},
		"script":                 {[]Program{fox, ssh, sh, desktop}, "", ErrNotEditor},
		"directly":               {[]Program{p("/usr/bin/python3"), code}, "", ErrNotEditor},
		"another copy":           {[]Program{p("/tmp/foxterm"), ssh, code}, "", ErrNotEditor},
		"terminal":               {[]Program{fox, tty(ssh), tty(p("/bin/bash")), desktop}, "", ErrFromTerminal},
		"terminal of the editor": {[]Program{fox, ssh, tty(p("/bin/bash")), code, first}, "", ErrFromTerminal},
		"agent in the editor":    {[]Program{fox, ssh, sh, p("/usr/bin/node"), code}, "", ErrNotEditor},
		"AI session":             {[]Program{fox, ssh, sh, agent(p("/usr/bin/claude"))}, "", ErrFromAgent},
		"editor of an agent":     {[]Program{fox, ssh, code, agent(p("/usr/bin/claude"))}, "", ErrFromAgent},
		"other folder":           {[]Program{fox, ssh, p("/usr/share/code-evil/code")}, "", ErrNotEditor},
		"unknown program":        {[]Program{fox, ssh, p(""), code}, "", ErrNotEditor},
		"nothing":                {nil, "", ErrNotEditor},
	} {
		got, err := FindOrigin(c.chain, self, roots)
		if got.Editor != c.want || !errors.Is(err, c.err) {
			t.Errorf("%s: got %+v %v", name, got, err)
		}
		if name == "VS Code" && (got.PID != 7 || !got.Started.Equal(first.Started)) {
			t.Errorf("not the first program of the editor: %+v", got)
		}
	}
}

func TestRoot(t *testing.T) {
	for program, want := range map[string]string{
		"/usr/share/code/bin/code":       "/usr/share/code",
		"/home/u/.local/zed.app/bin/zed": "/home/u/.local/zed.app",
		"/usr/bin/zeditor":               "/usr/bin/zeditor",
		"/usr/local/bin/cursor":          "/usr/local/bin/cursor",
		"/home/u/.local/bin/cursor":      "/home/u/.local/bin/cursor",
		"/opt/cursor":                    "/opt/cursor",
		"/Applications/Visual Studio Code.app/Contents/Resources/app/bin/code": "/Applications/Visual Studio Code.app",
		"C:/Users/u/AppData/Local/Programs/Microsoft VS Code/Code.exe":         "C:/Users/u/AppData/Local/Programs/Microsoft VS Code",
		"C:/Users/u/AppData/Local/Programs/Zed/bin/zed.exe":                    "C:/Users/u/AppData/Local/Programs/Zed",
	} {
		if got := Root(program); got != want {
			t.Errorf("%s: got %s, want %s", program, got, want)
		}
	}
}
