package lsp

// The fake language server of the tests: this test binary, under the name of a real server.

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"foxterm/internal/domain/lsp"
	"foxterm/internal/domain/session"
)

// fakeDir names the folder that controls the fake server: the file "mode" says how it behaves,
// "definition", "hover", and "diagnostics" what it answers, with $ROOT for the URI of the project,
// and it writes what it gets to "log".
const fakeDir = "FOXTERM_FAKE_LSP"

func TestMain(m *testing.M) {
	if dir := os.Getenv(fakeDir); dir != "" {
		fakeServer(dir)
		return
	}
	os.Exit(m.Run())
}

type logged struct {
	// Start is set for the first line of each run.
	Start  *startInfo      `json:"start,omitempty"`
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *rpcError       `json:"error,omitempty"`
}

type startInfo struct {
	Pid   int      `json:"pid"`
	Child int      `json:"child"`
	Args  []string `json:"args"`
	Cwd   string   `json:"cwd"`
	Env   []string `json:"env"`
}

func fakeServer(dir string) {
	if len(os.Args) > 1 && os.Args[1] == "child" {
		time.Sleep(time.Minute) // as a compiler that gopls runs
		return
	}
	file := func(name string) string {
		b, _ := os.ReadFile(filepath.Join(dir, name))
		return string(b)
	}
	mode := strings.Fields(file("mode"))
	is := func(m string) bool { return slices.Contains(mode, m) }
	log, err := os.OpenFile(filepath.Join(dir, "log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		os.Exit(1)
	}
	record := func(l logged) {
		b, _ := json.Marshal(l)
		_, _ = log.Write(append(b, '\n'))
	}

	cwd, _ := os.Getwd()
	info := &startInfo{Pid: os.Getpid(), Args: os.Args, Cwd: cwd, Env: os.Environ()}
	if is("child") {
		self, _ := os.Executable()
		child := exec.Command(self, "child")
		if err := child.Start(); err == nil {
			info.Child = child.Process.Pid
		}
	}
	record(logged{Start: info})

	root := ""
	write := func(body string) { fmt.Printf("Content-Length: %d\r\n\r\n%s", len(body), body) }
	reply := func(id json.RawMessage, result string) {
		write(fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":%s}`, id, strings.ReplaceAll(result, "$ROOT", root)))
	}
	br := bufio.NewReader(os.Stdin)
	for {
		length := 0
		for {
			line, err := br.ReadString('\n')
			if err != nil {
				if is("ignore-shutdown") {
					time.Sleep(time.Minute)
				}
				return
			}
			if line = strings.TrimSpace(line); line == "" {
				break
			}
			if v, ok := strings.CutPrefix(line, "Content-Length:"); ok {
				length, _ = strconv.Atoi(strings.TrimSpace(v))
			}
		}
		body := make([]byte, length)
		if _, err := io.ReadFull(br, body); err != nil {
			return
		}
		var m logged
		if json.Unmarshal(body, &m) != nil {
			return
		}
		record(m)
		switch m.Method {
		case "initialize":
			var p struct {
				RootURI string `json:"rootUri"`
			}
			_ = json.Unmarshal(m.Params, &p)
			root = p.RootURI
			switch {
			case is("hang-init"):
			case is("old"):
				reply(m.ID, `{"capabilities":{}}`)
			default:
				reply(m.ID, `{"capabilities":{"diagnosticProvider":{}}}`)
			}
		case "initialized":
			if is("die") {
				os.Exit(3)
			}
			if is("ask") {
				for i, method := range []string{"workspace/applyEdit", "workspace/configuration", "window/showDocument",
					"client/registerCapability", "workspace/executeCommand"} {
					write(fmt.Sprintf(`{"jsonrpc":"2.0","id":"ask-%d","method":%q,"params":{}}`, i, method))
				}
				write(`{"jsonrpc":"2.0","method":"window/showMessage","params":{"type":1,"message":"hello"}}`)
				write(`{"jsonrpc":"2.0","id":12345,"result":{}}`)
			}
		case "textDocument/definition", "textDocument/hover", "textDocument/diagnostic":
			switch {
			case is("slow"):
			case is("die-on-request"):
				os.Exit(3)
			case is("garbage"):
				fmt.Print("no header here\r\n\r\n")
			case is("huge"):
				fmt.Printf("Content-Length: %d\r\n\r\n", maxMessage+1)
			case is("badjson"):
				write("{not json")
			case is("longline"):
				fmt.Print("X-Long: " + strings.Repeat("a", maxHeader*2) + "\r\n\r\n")
			case is("error"):
				write(fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"error":{"code":1,"message":"%s"}}`, m.ID, strings.Repeat("e", 5000)))
			default:
				name := strings.TrimPrefix(m.Method, "textDocument/")
				if name == "diagnostic" {
					name = "diagnostics"
				}
				result := file(name)
				if result == "" {
					result = "null"
				}
				reply(m.ID, result)
			}
		case "shutdown":
			if !is("ignore-shutdown") {
				reply(m.ID, "null")
			}
		case "exit":
			if !is("ignore-shutdown") {
				return
			}
		}
	}
}

// env is a computer of a test: a home folder, programs, projects, and a fake server.
type env struct {
	t        *testing.T
	base     string
	bin      string // on PATH
	control  string
	data     string
	projects []session.Project
	vars     []string
}

func newEnv(t *testing.T) *env {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := &env{t: t, base: base, bin: filepath.Join(base, "bin"), control: filepath.Join(base, "control"), data: filepath.Join(base, "data")}
	e.mkdir(e.bin)
	e.mkdir(e.control)
	home := filepath.Join(base, "home")
	e.mkdir(home)
	e.vars = []string{
		"PATH=" + e.bin, "HOME=" + home, "USERPROFILE=" + home, "AppData=" + filepath.Join(home, "AppData"),
		"SystemRoot=" + os.Getenv("SystemRoot"), fakeDir + "=" + e.control,
		// For the race detector of the fake server.
		"GORACE=atexit_sleep_ms=0",
	}
	return e
}

func (e *env) mkdir(dir string) {
	e.t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) write(name, body string) {
	e.t.Helper()
	e.mkdir(filepath.Dir(name))
	if err := os.WriteFile(name, []byte(body), 0o700); err != nil {
		e.t.Fatal(err)
	}
}

// program puts this test binary at a path, and returns the path.
func (e *env) program(name string) string {
	e.t.Helper()
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	self, err := os.Executable()
	if err != nil {
		e.t.Fatal(err)
	}
	e.mkdir(filepath.Dir(name))
	if err := os.Symlink(self, name); err != nil {
		b, err := os.ReadFile(self)
		if err != nil {
			e.t.Fatal(err)
		}
		if err := os.WriteFile(name, b, 0o700); err != nil {
			e.t.Fatal(err)
		}
	}
	return name
}

// goplsInstalled puts a gopls and a go command on PATH.
func (e *env) goplsInstalled() lsp.Program {
	return lsp.Program{Language: lsp.Go, Path: e.program(filepath.Join(e.bin, "gopls")), GoPath: e.program(filepath.Join(e.bin, "go"))}
}

// npmPrefix is a prefix for typescriptInstalled whose "tsc" is on PATH. On Windows, npm puts its
// commands in the prefix itself, elsewhere in bin.
func (e *env) npmPrefix() string {
	if runtime.GOOS == "windows" {
		return e.bin
	}
	return e.base
}

// typescriptInstalled lays out a global TypeScript in prefix as npm does, and returns its native
// program.
func (e *env) typescriptInstalled(prefix, version string) lsp.Program {
	e.t.Helper()
	pkg := filepath.Join(prefix, "lib", "node_modules", "typescript")
	bin := filepath.Join(prefix, "bin")
	if runtime.GOOS == "windows" {
		pkg, bin = filepath.Join(prefix, "node_modules", "typescript"), prefix
		e.write(filepath.Join(prefix, "tsc.cmd"), "@echo off\r\n")
	}
	e.write(filepath.Join(pkg, "package.json"), `{"name":"typescript","version":"`+version+`"}`)
	e.write(filepath.Join(pkg, "bin", "tsc"), "#!/usr/bin/env node\n")
	arch, system := map[string]string{"amd64": "x64", "386": "ia32", "arm64": "arm64", "arm": "arm"}[runtime.GOARCH], runtime.GOOS
	if system == "windows" {
		system = "win32"
	}
	name := "typescript-" + system + "-" + arch
	native := filepath.Join(pkg, "node_modules", "@typescript", name)
	e.write(filepath.Join(native, "package.json"), `{"name":"@typescript/`+name+`","version":"`+version+`"}`)
	program := e.program(filepath.Join(native, "lib", "tsc"))
	if runtime.GOOS != "windows" {
		e.mkdir(bin)
		if err := os.Symlink(filepath.Join(pkg, "bin", "tsc"), filepath.Join(bin, "tsc")); err != nil {
			e.t.Fatal(err)
		}
	}
	return lsp.Program{Language: lsp.TypeScript, Path: program}
}

// project makes a project with some files.
func (e *env) project(id string, content map[string]string) session.Project {
	e.t.Helper()
	dir := filepath.Join(e.base, "projects", id)
	e.mkdir(dir)
	for name, body := range content {
		e.write(filepath.Join(dir, filepath.FromSlash(name)), body)
	}
	p := session.Project{ID: id, Name: id, Path: dir}
	e.projects = append(e.projects, p)
	return p
}

func (e *env) manager() *Manager {
	m := NewManager(Config{Folder: e.data, Env: e.vars, Projects: func() []session.Project { return slices.Clone(e.projects) }})
	e.t.Cleanup(m.Close)
	return m
}

// allow allows everything that there is for a project.
func (e *env) allow(m *Manager, projectID string) {
	e.t.Helper()
	status, err := m.Status(projectID)
	if err != nil {
		e.t.Fatal(err)
	}
	var programs []lsp.Program
	for _, s := range status.Servers {
		if s.Problem == "" {
			programs = append(programs, s.Program)
		}
	}
	if err := m.Allow(projectID, status.Folder, programs); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) set(name, body string) { e.write(filepath.Join(e.control, name), body) }

// log returns what the fake servers have got.
func (e *env) log() (out []logged) {
	b, _ := os.ReadFile(filepath.Join(e.control, "log"))
	for line := range strings.Lines(string(b)) {
		var l logged
		if json.Unmarshal([]byte(line), &l) == nil {
			out = append(out, l)
		}
	}
	return out
}

func (e *env) starts() (out []startInfo) {
	for _, l := range e.log() {
		if l.Start != nil {
			out = append(out, *l.Start)
		}
	}
	return out
}

func (e *env) methods() (out []string) {
	for _, l := range e.log() {
		if l.Method != "" {
			out = append(out, l.Method)
		}
	}
	return out
}

func wait(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !done(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out: %s", what)
		}
	}
}

func state(t *testing.T, m *Manager, projectID, language string) lsp.Server {
	t.Helper()
	status, err := m.Status(projectID)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range status.Servers {
		if s.Language == language {
			return s
		}
	}
	t.Fatalf("no %s", language)
	return lsp.Server{}
}
