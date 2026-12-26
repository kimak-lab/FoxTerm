package lsp

// Tests with real servers. They only run if they are told where those are:
//
//	FOXTERM_TEST_GOPLS  a gopls program
//	FOXTERM_TEST_TSC    a "tsc" of TypeScript 7 as npm installs it, such as node_modules/.bin/tsc

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"foxterm/internal/domain/lsp"
)

const mark = "FOXTERM_TEST_MARK"

// marked returns the processes that have the mark of a test in their environment: the ones that its
// servers have started.
func marked(value string) (out []string) {
	entries, _ := os.ReadDir("/proc")
	for _, e := range entries {
		if pid, err := strconv.Atoi(e.Name()); err != nil || pid == os.Getpid() {
			continue
		}
		env, err := os.ReadFile("/proc/" + e.Name() + "/environ")
		if err != nil || !bytes.Contains(env, []byte(mark+"="+value+"\x00")) {
			continue
		}
		if stat, err := os.ReadFile("/proc/" + e.Name() + "/stat"); err != nil || bytes.Contains(stat, []byte(") Z ")) {
			continue
		}
		cmdline, _ := os.ReadFile("/proc/" + e.Name() + "/cmdline")
		out = append(out, strings.ReplaceAll(string(cmdline), "\x00", " "))
	}
	return out
}

// realEnv is env without the fake server, and with a closed environment for real ones.
func realEnv(t *testing.T, path ...string) *env {
	e := newEnv(t)
	home := filepath.Join(e.base, "home")
	e.vars = []string{
		"PATH=" + strings.Join(append([]string{e.bin}, append(path, "/usr/bin", "/bin")...), ":"),
		"HOME=" + home, "XDG_CACHE_HOME=" + filepath.Join(home, ".cache"), "XDG_CONFIG_HOME=" + filepath.Join(home, ".config"),
		"GOPATH=" + filepath.Join(home, "go"), "GOMODCACHE=" + filepath.Join(home, "gomod"), "GOCACHE=" + filepath.Join(home, "gocache"),
		"GOFLAGS=-modcacherw", mark + "=" + e.base,
	}
	t.Cleanup(func() {
		// Also the telemetry process of gopls ends with it.
		var left []string
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			if left = marked(e.base); len(left) == 0 {
				return
			}
		}
		t.Errorf("processes are left: %q", left)
	})
	return e
}

func definition(t *testing.T, m *Manager, path string, line, column int) lsp.Definition {
	t.Helper()
	got, err := m.Definition(t.Context(), "shop", path, line, column)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestRealGopls(t *testing.T) {
	gopls := os.Getenv("FOXTERM_TEST_GOPLS")
	if gopls == "" {
		t.Skip("set FOXTERM_TEST_GOPLS to a gopls program")
	}
	goCommand, err := exec.LookPath("go")
	if err != nil {
		t.Skip(err)
	}
	var requests atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		http.NotFound(w, nil)
	}))
	defer proxy.Close()
	e := realEnv(t, filepath.Dir(goCommand))
	if err := os.Symlink(gopls, filepath.Join(e.bin, "gopls")); err != nil {
		t.Fatal(err)
	}
	// What FoxTerm sets must win.
	e.vars = append(e.vars, "GOPROXY="+proxy.URL, "GOSUMDB=off")
	ran := filepath.Join(e.base, "ran")
	p := e.project("shop", map[string]string{
		"go.mod":         "module example.com/shop\n\ngo 1.27\n\nrequire example.com/missing v1.0.0\n",
		"main.go":        "package main\n\nimport \"strings\"\n\n//go:generate touch " + ran + "\nfunc main() {\n\tprintln(strings.ToUpper(helper()))\n}\n",
		"helper.go":      "package main\n\n// helper <img src=x> helps.\nfunc helper() string { return \"\" }\n",
		"broken.go":      "package main\n\nfunc broken() { undefined() }\n",
		"helper_test.go": "package main\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestMain(m *testing.M) { os.WriteFile(\"" + ran + "\", nil, 0o600) }\n",
	})
	m := e.manager()
	e.allow(m, "shop")

	// helper in println(strings.ToUpper(helper()))
	start := time.Now()
	got := definition(t, m, "main.go", 7, 26)
	t.Logf("first definition after %s", time.Since(start))
	if want := []lsp.Location{{Path: "helper.go", Line: 4, Column: 6}}; !slices.Equal(got.Locations, want) {
		t.Fatalf("%+v", got)
	}
	if got := definition(t, m, "main.go", 7, 18); len(got.Locations) != 0 || len(got.Outside) != 1 || !strings.HasSuffix(got.Outside[0], "strings.go") {
		t.Errorf("in the standard library: %+v", got)
	}
	hover, err := m.Hover(t.Context(), "shop", "main.go", 7, 26)
	if err != nil || !strings.Contains(hover, "func helper() string") || !strings.Contains(hover, "<img src=x>") || strings.Contains(hover, "```") {
		t.Errorf("%q %v", hover, err)
	}
	list, err := m.Diagnostics(t.Context(), "shop", "broken.go")
	if err != nil || !slices.ContainsFunc(list, func(d lsp.Diagnostic) bool { return d.Line == 3 && strings.Contains(d.Message, "undefined") }) {
		t.Errorf("%+v %v", list, err)
	}

	// A file that changes on disk, which the server has read and does not have open.
	e.write(filepath.Join(p.Path, "helper.go"), "package main\n\n\n\nfunc helper() string { return \"a\" }\n")
	time.Sleep(scanEvery + time.Second)
	got = definition(t, m, "main.go", 7, 26)
	if want := []lsp.Location{{Path: "helper.go", Line: 5, Column: 6}}; !slices.Equal(got.Locations, want) {
		t.Errorf("after a change: %+v", got)
	}

	if len(marked(e.base)) == 0 {
		t.Error("no process has the mark, so the check for left processes shows nothing")
	}
	m.Stop("")
	if _, err := os.Stat(ran); err == nil {
		t.Error("a program of the project ran")
	}
	if n := requests.Load(); n != 0 {
		t.Errorf("%d requests to the module proxy", n)
	}

	// Stopping while it loads.
	e.allow(m, "shop")
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = m.Hover(t.Context(), "shop", "main.go", 7, 26)
	}()
	wait(t, "the start", func() bool { return len(marked(e.base)) > 0 })
	time.Sleep(200 * time.Millisecond)
	start = time.Now()
	m.Close()
	<-done
	t.Logf("closed while loading in %s", time.Since(start))
}

func TestRealTypeScript(t *testing.T) {
	tsc := os.Getenv("FOXTERM_TEST_TSC")
	if tsc == "" {
		t.Skip(`set FOXTERM_TEST_TSC to the "tsc" of TypeScript 7`)
	}
	e := realEnv(t)
	if err := os.Symlink(tsc, filepath.Join(e.bin, "tsc")); err != nil {
		t.Fatal(err)
	}
	ran := filepath.Join(e.base, "ran")
	// Type acquisition would run this one.
	e.write(filepath.Join(e.bin, "npm"), "#!/bin/sh\necho \"$@\" >> "+ran+"\n")
	p := e.project("shop", map[string]string{
		"package.json":  `{"name":"shop","dependencies":{"express":"^5.0.0","lodash":"^4.0.0"}}`,
		"app.js":        "const express = require('express');\nconst _ = require('lodash');\nimport { helper } from './helper.js';\n\nconsole.log(helper(), express, _);\n",
		"helper.js":     "/** helper <img src=x onerror=alert(1)> helps. */\nexport function helper() { return 1; }\n",
		"tsconfig.json": `{"compilerOptions":{"strict":true},"include":["broken.ts"]}`,
		"broken.ts":     "const n: number = \"text\";\nexport {};\n",
	})
	m := e.manager()
	e.allow(m, "shop")

	start := time.Now()
	// helper in console.log(helper(), ...)
	got := definition(t, m, "app.js", 5, 13)
	t.Logf("first definition after %s", time.Since(start))
	if len(got.Locations) != 1 || got.Locations[0].Path != "helper.js" || got.Locations[0].Line != 2 {
		t.Fatalf("%+v", got)
	}
	if got := definition(t, m, "app.js", 5, 9); len(got.Locations) != 0 || len(got.Outside) == 0 {
		t.Errorf("console.log: %+v", got)
	}
	hover, err := m.Hover(t.Context(), "shop", "app.js", 5, 13)
	// The doc comment starts on a line of its own, after the signature.
	if err != nil || !strings.Contains(hover, "helper") || !strings.Contains(hover, "\n") || !strings.Contains(hover, "<img src=x") || strings.Contains(hover, "```") {
		t.Errorf("%q %v", hover, err)
	}
	list, err := m.Diagnostics(t.Context(), "shop", "broken.ts")
	if err != nil || !slices.ContainsFunc(list, func(d lsp.Diagnostic) bool { return d.Line == 1 && d.Severity == "error" }) {
		t.Errorf("%+v %v", list, err)
	}

	e.write(filepath.Join(p.Path, "helper.js"), "\n\n\nexport function helper() { return 2; }\n")
	time.Sleep(scanEvery + time.Second)
	got = definition(t, m, "app.js", 5, 13)
	if len(got.Locations) != 1 || got.Locations[0].Line != 4 {
		t.Errorf("after a change: %+v", got)
	}

	// Type acquisition waits a moment before it starts.
	time.Sleep(5 * time.Second)
	if b, err := os.ReadFile(ran); err == nil {
		t.Errorf("npm ran: %s", b)
	}
}
