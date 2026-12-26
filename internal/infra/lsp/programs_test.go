package lsp

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"foxterm/internal/domain/lsp"
)

func TestProgramsNeverFromTheProject(t *testing.T) {
	e := newEnv(t)
	p := e.project("shop", nil)
	other := e.project("blog", nil)
	// What an agent can write: programs in the project, and TypeScript in its node_modules.
	for _, dir := range []string{p.Path, filepath.Join(p.Path, "bin"), filepath.Join(other.Path, "bin")} {
		e.program(filepath.Join(dir, "gopls"))
		e.program(filepath.Join(dir, "go"))
	}
	e.typescriptInstalled(filepath.Join(p.Path, "node_modules", ".prefix"), "7.1.2")
	projectBin := filepath.Join(p.Path, "node_modules", ".prefix", "bin")
	if runtime.GOOS == "windows" {
		projectBin = filepath.Dir(projectBin)
	}
	path := []string{".", "bin", "node_modules/.bin", p.Path, filepath.Join(p.Path, "bin"), filepath.Join(other.Path, "bin"), projectBin}
	if runtime.GOOS != "windows" {
		// Links from outside into the project.
		linked := filepath.Join(e.base, "linked")
		if err := os.Symlink(filepath.Join(p.Path, "bin"), linked); err != nil {
			t.Fatal(err)
		}
		files := filepath.Join(e.base, "files")
		e.mkdir(files)
		for _, name := range []string{"gopls", "go"} {
			if err := os.Symlink(filepath.Join(p.Path, "bin", name), filepath.Join(files, name)); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Symlink(filepath.Join(projectBin, "tsc"), filepath.Join(files, "tsc")); err != nil {
			t.Fatal(err)
		}
		path = append(path, linked, files)
	}
	e.vars[0] = "PATH=" + strings.Join(path, string(filepath.ListSeparator))
	e.vars = append(e.vars, "GOBIN="+filepath.Join(p.Path, "bin"), "GOROOT="+p.Path, "GOPATH="+p.Path)
	// Without other programs than those of the test.
	f := newFinder(e.vars, p.Path, []string{other.Path})
	for _, l := range lsp.Languages {
		program, problem := f.find(l)
		// The computer of the test can have a real go outside, but no server.
		if problem == "" || program.Path != "" {
			t.Errorf("%s: %+v", l.ID, program)
		}
	}
	// Its PATH, which the server gets, has none of the folders of projects.
	for _, kv := range f.serverEnv(lsp.Program{Language: lsp.Go}) {
		if v, ok := strings.CutPrefix(kv, "PATH="); ok && (strings.Contains(v, "projects") || strings.HasPrefix(v, ".")) {
			t.Errorf("PATH=%s", v)
		}
	}
}

func TestFindPrograms(t *testing.T) {
	e := newEnv(t)
	p := e.project("shop", nil)
	find := func() finder { return newFinder(e.vars, p.Path, nil) }
	goCommand := e.program(filepath.Join(e.bin, "go"))
	check := func(what, want string) {
		t.Helper()
		program, problem := find().gopls()
		if runtime.GOOS == "windows" && want != "" {
			want += ".exe"
		}
		if program.Path != want || want != "" && (problem != "" || program.GoPath != goCommand) {
			t.Errorf("%s: %+v %s", what, program, problem)
		}
	}
	check("without gopls", "")

	// Where "go install" puts it: GOPATH from the home folder, the file of "go env -w", or a variable.
	home := find().home()
	want := filepath.Join(home, "go", "bin", "gopls")
	e.program(want)
	check("in the default GOPATH", want)

	config := filepath.Join(home, ".config")
	switch runtime.GOOS {
	case "windows":
		config = filepath.Join(home, "AppData")
	case "darwin":
		config = filepath.Join(home, "Library", "Application Support")
	}
	e.write(filepath.Join(config, "go", "env"), "GOBIN="+filepath.Join(e.base, "gobin")+"\n")
	want = filepath.Join(e.base, "gobin", "gopls")
	e.program(want)
	check("in the GOBIN of go env", want)

	e.vars = append(e.vars, "GOBIN="+filepath.Join(e.base, "gobin2"))
	want = filepath.Join(e.base, "gobin2", "gopls")
	e.program(want)
	check("in GOBIN", want)

	want = filepath.Join(e.bin, "gopls")
	e.program(want)
	check("on PATH", want)
}

func TestFindTypeScript(t *testing.T) {
	e := newEnv(t)
	p := e.project("shop", nil)
	bin := func(prefix string) string {
		if runtime.GOOS == "windows" {
			return prefix
		}
		return filepath.Join(prefix, "bin")
	}
	old, newer := filepath.Join(e.base, "old"), filepath.Join(e.base, "new")
	e.typescriptInstalled(old, "6.0.3")
	want := e.typescriptInstalled(newer, "7.1.2")
	find := func(dirs ...string) (lsp.Program, string) {
		e.vars[0] = "PATH=" + strings.Join(dirs, string(filepath.ListSeparator))
		return newFinder(e.vars, p.Path, nil).typescript()
	}
	if program, problem := find(bin(old)); program.Path != "" || !strings.Contains(problem, "6.0.3") {
		t.Errorf("%+v %s", program, problem)
	}
	if program, problem := find(bin(old), bin(newer)); program != want || problem != "" {
		t.Errorf("%+v %s", program, problem)
	}
	if program, problem := find(e.bin); program.Path != "" || !strings.Contains(problem, "not found") {
		t.Errorf("%+v %s", program, problem)
	}
	if runtime.GOOS != "windows" {
		// A script that is not from npm is not run to see what it is.
		ran := filepath.Join(e.base, "ran")
		e.write(filepath.Join(e.bin, "tsc"), "#!/bin/sh\necho > "+ran+"\necho Version 7.1.2\n")
		if program, problem := find(e.bin); program.Path != "" || !strings.Contains(problem, "not a TypeScript installation") {
			t.Errorf("%+v %s", program, problem)
		}
		if _, err := os.Stat(ran); err == nil {
			t.Error("it ran")
		}
	}
}

func TestURIs(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"a b.go", "ü%?#.ts", "x:y.go"} {
		if runtime.GOOS == "windows" && strings.ContainsAny(name, "?:") {
			continue
		}
		path := filepath.Join(dir, name)
		if got, ok := pathOfURI(fileURI(path)); !ok || got != path {
			t.Errorf("%s: %s %v", path, got, ok)
		}
	}
	bad := []string{"", "http://localhost/x", "file:x", "file:", "file:///a%00b", "file:///%ff", "%", "inmemory://x"}
	if slices.ContainsFunc(bad, func(uri string) bool { _, ok := pathOfURI(uri); return ok }) {
		t.Error("a bad URI was taken")
	}
}
