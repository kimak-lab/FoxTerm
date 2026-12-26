package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"foxterm/internal/domain/lsp"
)

var sources = map[string]string{
	"main.go":       "package main\n\nfunc main() { helper() }\n",
	"sub/helper.go": "package main\n\nfunc helper() {}\n",
	"web/app.ts":    "export const a = 1;\n",
	".env":          "SECRET=1\n",
}

func TestNothingRunsWithoutPermission(t *testing.T) {
	e := newEnv(t)
	e.goplsInstalled()
	e.typescriptInstalled(e.npmPrefix(), "7.1.2")
	e.project("shop", sources)
	m := e.manager()

	status, err := m.Status("shop")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range status.Servers {
		if s.Allowed || s.State != lsp.Off || s.Problem != "" || s.Program.Path == "" {
			t.Errorf("%+v", s)
		}
	}
	for _, path := range []string{"main.go", "web/app.ts"} {
		if _, err := m.Definition(t.Context(), "shop", path, 1, 1); !errors.Is(err, lsp.ErrNotAllowed) {
			t.Errorf("%s: %v", path, err)
		}
		if _, err := m.Hover(t.Context(), "shop", path, 1, 1); !errors.Is(err, lsp.ErrNotAllowed) {
			t.Errorf("%s: %v", path, err)
		}
		if _, err := m.Diagnostics(t.Context(), "shop", path); !errors.Is(err, lsp.ErrNotAllowed) {
			t.Errorf("%s: %v", path, err)
		}
	}
	if got := e.log(); len(got) != 0 {
		t.Errorf("a server ran: %+v", got)
	}

	// The permission is for one language, and one project.
	e.project("blog", sources)
	gopls := state(t, m, "shop", lsp.Go)
	if err := m.Allow("shop", gopls.Program.GoPath, []lsp.Program{gopls.Program}); err == nil {
		t.Error("allowed with another folder")
	}
	if err := m.Allow("shop", status.Folder, []lsp.Program{gopls.Program}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Hover(t.Context(), "shop", "web/app.ts", 1, 1); !errors.Is(err, lsp.ErrNotAllowed) {
		t.Error(err)
	}
	if _, err := m.Hover(t.Context(), "blog", "main.go", 1, 1); !errors.Is(err, lsp.ErrNotAllowed) {
		t.Error(err)
	}
	// Only projects of this computer have it.
	for _, id := range []string{"", "nothing", "computer:shop"} {
		if _, err := m.Status(id); !errors.Is(err, lsp.ErrNoProject) {
			t.Errorf("%q: %v", id, err)
		}
		if err := m.Allow(id, status.Folder, []lsp.Program{gopls.Program}); !errors.Is(err, lsp.ErrNoProject) {
			t.Errorf("%q: %v", id, err)
		}
		if _, err := m.Hover(t.Context(), id, "main.go", 1, 1); !errors.Is(err, lsp.ErrNoProject) {
			t.Errorf("%q: %v", id, err)
		}
	}
	if got := e.log(); len(got) != 0 {
		t.Errorf("a server ran: %+v", got)
	}
}

func TestQueries(t *testing.T) {
	e := newEnv(t)
	gopls := e.goplsInstalled()
	p := e.project("shop", sources)
	outside := filepath.Join(e.base, "outside.go")
	e.write(outside, "package outside\n")
	if runtime.GOOS != "windows" {
		if err := os.Symlink(outside, filepath.Join(p.Path, "link.go")); err != nil {
			t.Fatal(err)
		}
	}
	m := e.manager()
	e.allow(m, "shop")

	e.set("definition", `[
		{"uri":"$ROOT/sub/helper.go","range":{"start":{"line":2,"character":5},"end":{"line":2,"character":11}}},
		{"targetUri":"$ROOT/main.go","targetSelectionRange":{"start":{"line":0,"character":0},"end":{"line":0,"character":1}}},
		{"uri":"file:///usr/local/go/src/fmt/print.go","range":{}},
		{"uri":"$ROOT/../../outside.go","range":{}},
		{"uri":"$ROOT/%2e%2e/%2e%2e/outside.go","range":{}},
		{"uri":"$ROOT/link.go","range":{}},
		{"uri":"$ROOT/missing.go","range":{}},
		{"uri":"$ROOT/sub","range":{}},
		{"uri":"https://example.com/x.go","range":{}},
		{"uri":"untitled:x","range":{}},
		{"uri":"file://otherhost/share/x.go","range":{}}
	]`)
	got, err := m.Definition(t.Context(), "shop", "main.go", 3, 15)
	if err != nil {
		t.Fatal(err)
	}
	want := []lsp.Location{{Path: "sub/helper.go", Line: 3, Column: 6}, {Path: "main.go", Line: 1, Column: 1}}
	if !slices.Equal(got.Locations, want) {
		t.Errorf("%+v", got.Locations)
	}
	for _, name := range got.Outside {
		if strings.HasPrefix(name, p.Path+string(filepath.Separator)) && !strings.HasSuffix(name, "link.go") &&
			!strings.HasSuffix(name, "missing.go") && !strings.HasSuffix(name, "sub") {
			t.Errorf("outside: %s", name)
		}
	}
	if runtime.GOOS != "windows" && !slices.Contains(got.Outside, outside) {
		t.Errorf("%q", got.Outside)
	}
	// One location, not in a list.
	e.set("definition", `{"uri":"$ROOT/sub/helper.go","range":{"start":{"line":0,"character":0}}}`)
	if got, err := m.Definition(t.Context(), "shop", "main.go", 3, 15); err != nil || len(got.Locations) != 1 {
		t.Errorf("%+v %v", got, err)
	}
	e.set("definition", `null`)
	if got, err := m.Definition(t.Context(), "shop", "main.go", 3, 15); err != nil || got.Locations == nil || len(got.Locations)+len(got.Outside) != 0 {
		t.Errorf("%+v %v", got, err)
	}

	// Markup stays text, in every form that a hover can have.
	const html = `<img src=x onerror=alert(1)><style>*{display:none}</style>`
	quoted, _ := json.Marshal(html)
	for _, contents := range []string{
		`{"kind":"markdown","value":` + string(quoted) + `}`, string(quoted), `{"language":"go","value":` + string(quoted) + `}`,
		`[` + string(quoted) + `]`,
	} {
		e.set("hover", `{"contents":`+contents+`}`)
		if got, err := m.Hover(t.Context(), "shop", "main.go", 3, 15); err != nil || got != html {
			t.Errorf("%s: %q %v", contents, got, err)
		}
	}
	e.set("hover", `{"contents":"`+strings.Repeat("é", maxHover)+`"}`)
	if got, err := m.Hover(t.Context(), "shop", "main.go", 3, 15); err != nil || len(got) > maxHover+len("…") {
		t.Errorf("%d %v", len(got), err)
	}

	item := `{"range":{"start":{"line":2,"character":14},"end":{"line":2,"character":20}},"severity":2,"message":"` +
		strings.Repeat("m", maxText*2) + `","source":"compiler"}`
	e.set("diagnostics", `{"kind":"full","items":[`+strings.Repeat(item+",", maxDiagnostics+5)+item+`]}`)
	list, err := m.Diagnostics(t.Context(), "shop", "main.go")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != maxDiagnostics || list[0].Severity != "warning" || list[0].Line != 3 || list[0].Column != 15 ||
		list[0].EndColumn != 21 || len(list[0].Message) > maxText+len("…") || list[0].Source != "compiler" {
		t.Errorf("%d %+v", len(list), list[0])
	}

	// Positions from the page can be anything.
	if _, err := m.Hover(t.Context(), "shop", "main.go", -5, 1<<62); err != nil {
		t.Error(err)
	}

	// Only files that the viewer shows are given to the server.
	before := len(e.log())
	e.write(filepath.Join(p.Path, "secrets.go"), "package main\n")
	e.write(filepath.Join(p.Path, ".env.d", "secrets.json.go"), "package main\n")
	e.write(filepath.Join(p.Path, "big.go"), "package main\n"+strings.Repeat("//\n", 1<<20))
	e.write(filepath.Join(p.Path, "binary.go"), "package main\x00")
	e.write(filepath.Join(p.Path, ".ssh", "key.go"), "package main\n")
	refused := []string{"../outside.go", "/etc/x.go", "missing.go", "big.go", "binary.go", ".ssh/key.go", "sub", "sub/../../outside.go", ".env", "notes.txt"}
	if runtime.GOOS != "windows" {
		refused = append(refused, "link.go")
	}
	for _, path := range refused {
		if got, err := m.Hover(t.Context(), "shop", path, 1, 1); err == nil {
			t.Errorf("%s: %q", path, got)
		}
	}
	for _, l := range e.log()[before:] {
		if l.Method != "" && l.Method != "workspace/didChangeWatchedFiles" {
			t.Errorf("sent %s %s", l.Method, l.Params)
		}
	}

	// What the server is started with.
	starts := e.starts()
	if len(starts) != 1 {
		t.Fatalf("%d starts", len(starts))
	}
	start := starts[0]
	if start.Cwd != p.Path || start.Args[0] != gopls.Path || len(start.Args) != 1 {
		t.Errorf("%q %q", start.Cwd, start.Args)
	}
	for _, kv := range []string{"GOPROXY=off", "GONOPROXY=none", "GOVCS=*:off", "GOFLAGS=-buildvcs=false", "GOPACKAGESDRIVER=off"} {
		if !slices.Contains(start.Env, kv) {
			t.Errorf("no %s", kv)
		}
	}
}

// What a server is told is all decided in Go.
// TypeScript answers in Markdown, because its plain text runs the signature and the doc comment
// together. Only the lines around code are left out, and markup stays text.
func TestTypeScriptHover(t *testing.T) {
	e := newEnv(t)
	e.typescriptInstalled(e.npmPrefix(), "7.1.2")
	e.project("shop", sources)
	m := e.manager()
	e.allow(m, "shop")
	markdown, _ := json.Marshal("```typescript\nconst a: 1\n```\nThe `a` <img src=x>")
	e.set("hover", `{"contents":{"kind":"markdown","value":`+string(markdown)+`}}`)
	if got, err := m.Hover(t.Context(), "shop", "web/app.ts", 1, 1); err != nil || got != "const a: 1\nThe `a` <img src=x>" {
		t.Errorf("%q %v", got, err)
	}
}

func TestSentMessages(t *testing.T) {
	e := newEnv(t)
	e.goplsInstalled()
	ts := e.typescriptInstalled(filepath.Join(e.base, "npm"), "7.1.2")
	npmBin := filepath.Join(e.base, "npm", "bin")
	if runtime.GOOS == "windows" {
		npmBin = filepath.Join(e.base, "npm")
	}
	e.vars[0] += string(filepath.ListSeparator) + npmBin
	// Settings of the user that must not reach gopls, and one of Go that must.
	e.vars = append(e.vars, "GOPROXY=https://proxy.golang.org", "GOFLAGS=-toolexec=./run", "GOPACKAGESDRIVER=./driver", "CGO_ENABLED=1")
	p := e.project("shop", sources)
	m := e.manager()
	e.allow(m, "shop")
	e.set("mode", "ask")
	e.set("hover", `{"contents":"x"}`)
	for _, path := range []string{"main.go", "web/app.ts"} {
		if _, err := m.Hover(t.Context(), "shop", path, 1, 1); err != nil {
			t.Fatal(err)
		}
	}
	wait(t, "the answers", func() bool {
		return slices.ContainsFunc(e.log(), func(l logged) bool { return string(l.ID) == `"ask-4"` })
	})
	m.Stop("")

	inits := 0
	answers := map[string]string{}
	for _, l := range e.log() {
		if l.Method != "" && !slices.Contains(sendable, l.Method) {
			t.Errorf("sent %s", l.Method)
		}
		if strings.Contains(string(l.Params), "runExternalCode") || strings.Contains(string(l.Params), "executeCommand") {
			t.Errorf("%s %s", l.Method, l.Params)
		}
		if l.Method == "" && l.Start == nil {
			if l.Error != nil {
				answers[string(l.ID)] = "error"
			} else {
				answers[string(l.ID)] = string(l.Result)
			}
		}
		if l.Method != "initialize" {
			continue
		}
		inits++
		var params struct {
			ProcessID    int                        `json:"processId"`
			RootURI      string                     `json:"rootUri"`
			Options      map[string]json.RawMessage `json:"initializationOptions"`
			Capabilities struct {
				Workspace map[string]json.RawMessage `json:"workspace"`
				Window    json.RawMessage            `json:"window"`
			} `json:"capabilities"`
		}
		if err := json.Unmarshal(l.Params, &params); err != nil {
			t.Fatal(err)
		}
		if params.ProcessID != os.Getpid() || params.RootURI != fileURI(p.Path) || params.Capabilities.Window != nil ||
			params.Capabilities.Workspace["configuration"] != nil || params.Capabilities.Workspace["applyEdit"] != nil {
			t.Errorf("%s", l.Params)
		}
		if params.Options["env"] != nil {
			want := `{"GOFLAGS":"-buildvcs=false","GONOPROXY":"none","GOPACKAGESDRIVER":"off","GOPROXY":"off","GOVCS":"*:off"}`
			if got := string(params.Options["env"]); got != want {
				t.Errorf("env %s", got)
			}
			var lenses map[string]bool
			if err := json.Unmarshal(params.Options["codelenses"], &lenses); err != nil || len(lenses) == 0 || slices.Contains(mapValues(lenses), true) {
				t.Errorf("codelenses %s", params.Options["codelenses"])
			}
			if string(params.Options["vulncheck"]) != `"Off"` {
				t.Errorf("vulncheck %s", params.Options["vulncheck"])
			}
		} else if want := `{"automaticTypeAcquisitionEnabled":false,"disableAutomaticTypeAcquisition":true}`; string(params.Options["userPreferences"]) != want || len(params.Options) != 1 {
			t.Errorf("%s", l.Params)
		}
	}
	if inits != 2 {
		t.Errorf("%d servers", inits)
	}
	want := map[string]string{
		`"ask-0"`: `{"applied":false}`, `"ask-1"`: "error", `"ask-2"`: `{"success":false}`, `"ask-3"`: "null", `"ask-4"`: "error",
	}
	// A null result arrives as no result.
	if answers[`"ask-3"`] == "" {
		want[`"ask-3"`] = ""
	}
	for id, w := range want {
		if got, ok := answers[id]; !ok || got != w {
			t.Errorf("%s: %q", id, got)
		}
	}
	starts := e.starts()
	if len(starts) != 2 || starts[1].Args[0] != ts.Path || !slices.Equal(starts[1].Args[1:], []string{"--lsp", "--stdio"}) {
		t.Errorf("%+v", starts)
	}
	for _, s := range starts {
		if !slices.Contains(s.Env, "CGO_ENABLED=1") {
			t.Error("CGO_ENABLED was changed")
		}
	}
	for _, kv := range starts[0].Env {
		if strings.Contains(kv, "./run") || strings.Contains(kv, "./driver") || strings.Contains(kv, "proxy.golang.org") {
			t.Error(kv)
		}
	}

	c := newConn(strings.NewReader(""), nopCloser{io.Discard}, func(string) {}, func(error) {})
	for _, method := range []string{"workspace/executeCommand", "textDocument/codeAction", "workspace/didChangeConfiguration"} {
		if err := c.notify(method, nil); err == nil || !strings.Contains(err.Error(), "does not send") {
			t.Errorf("%s: %v", method, err)
		}
		if _, err := c.request(method, nil); err == nil {
			t.Errorf("%s was sent", method)
		}
	}
}

type nopCloser struct{ io.Writer }

func (nopCloser) Close() error { return nil }

func mapValues(m map[string]bool) (out []bool) {
	for _, v := range m {
		out = append(out, v)
	}
	return out
}

// The server has one document open, with what is on disk, and hears of the other files that change.
func TestDocuments(t *testing.T) {
	e := newEnv(t)
	e.goplsInstalled()
	p := e.project("shop", sources)
	m := e.manager()
	e.allow(m, "shop")
	ask := func(path string) []logged {
		t.Helper()
		before := len(e.log())
		if _, err := m.Hover(t.Context(), "shop", path, 1, 1); err != nil {
			t.Fatal(err)
		}
		wait(t, "the request", func() bool {
			return slices.ContainsFunc(e.log()[before:], func(l logged) bool { return l.Method == "textDocument/hover" })
		})
		return e.log()[before:]
	}
	methods := func(list []logged) (out []string) {
		for _, l := range list {
			if strings.HasPrefix(l.Method, "textDocument/did") || strings.HasPrefix(l.Method, "workspace/did") {
				out = append(out, l.Method)
			}
		}
		return out
	}
	if got := methods(ask("main.go")); !slices.Equal(got, []string{"textDocument/didOpen"}) {
		t.Error(got)
	}
	if got := methods(ask("main.go")); got != nil {
		t.Error(got)
	}
	// As after the time between two looks.
	rescan := func() {
		m.mu.Lock()
		s := m.running[key{"shop", lsp.Go}]
		m.mu.Unlock()
		s.docMu.Lock()
		s.tracker.next = time.Time{}
		s.docMu.Unlock()
	}
	e.write(filepath.Join(p.Path, "main.go"), "package main\n\nfunc main() {}\n")
	e.write(filepath.Join(p.Path, "new.go"), "package main\n")
	if err := os.Remove(filepath.Join(p.Path, "sub", "helper.go")); err != nil {
		t.Fatal(err)
	}
	rescan()
	sent := ask("main.go")
	if got := methods(sent); !slices.Equal(got, []string{"workspace/didChangeWatchedFiles", "textDocument/didChange"}) {
		t.Fatal(got)
	}
	var changes struct {
		Changes []fileChange `json:"changes"`
	}
	for _, l := range sent {
		if l.Method == "workspace/didChangeWatchedFiles" {
			if err := json.Unmarshal(l.Params, &changes); err != nil {
				t.Fatal(err)
			}
		}
	}
	got := map[string]int{}
	for _, c := range changes.Changes {
		got[strings.TrimPrefix(c.URI, fileURI(p.Path)+"/")] = c.Type
	}
	if len(got) != 3 || got["main.go"] != changed || got["new.go"] != created || got["sub/helper.go"] != deleted {
		t.Errorf("%v", got)
	}
	if got := methods(ask("new.go")); !slices.Equal(got, []string{"textDocument/didClose", "textDocument/didOpen"}) {
		t.Error(got)
	}
}

func TestIdleStopAndLimit(t *testing.T) {
	e := newEnv(t)
	e.goplsInstalled()
	for _, id := range []string{"a", "b", "c"} {
		e.project(id, sources)
	}
	m := e.manager()
	m.servers = 2
	for _, id := range []string{"a", "b", "c"} {
		e.allow(m, id)
		if _, err := m.Hover(t.Context(), id, "main.go", 1, 1); err != nil {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	for id, want := range map[string]lsp.State{"a": lsp.Stopped, "b": lsp.Running, "c": lsp.Running} {
		if got := state(t, m, id, lsp.Go).State; got != want {
			t.Errorf("%s is %s", id, got)
		}
	}
	m.Stop("b")
	if state(t, m, "b", lsp.Go).State != lsp.Stopped || state(t, m, "c", lsp.Go).State != lsp.Running {
		t.Error("Stop")
	}
	m.Close()
	if _, err := m.Hover(t.Context(), "c", "main.go", 1, 1); !errors.Is(err, errClosed) {
		t.Error(err)
	}
	if err := m.Allow("c", e.projects[2].Path, []lsp.Program{state(t, m, "c", lsp.Go).Program}); !errors.Is(err, errClosed) {
		t.Error(err)
	}

	m = e.manager()
	m.idle, m.check = 200*time.Millisecond, 20*time.Millisecond
	if _, err := m.Hover(t.Context(), "a", "main.go", 1, 1); err != nil {
		t.Fatal(err)
	}
	wait(t, "the idle server to stop", func() bool { return state(t, m, "a", lsp.Go).State == lsp.Stopped })
	// And it starts again when it is asked.
	if _, err := m.Hover(t.Context(), "a", "main.go", 1, 1); err != nil {
		t.Fatal(err)
	}
}

func TestBadServers(t *testing.T) {
	for _, mode := range []string{"die", "die-on-request", "garbage", "huge", "badjson", "longline", "old"} {
		t.Run(mode, func(t *testing.T) {
			e := newEnv(t)
			e.goplsInstalled()
			e.project("shop", sources)
			m := e.manager()
			e.allow(m, "shop")
			e.set("mode", mode)
			if _, err := m.Hover(t.Context(), "shop", "main.go", 1, 1); err == nil {
				t.Fatal("no error")
			}
			wait(t, "the failure", func() bool { return state(t, m, "shop", lsp.Go).State == lsp.Failed })
			if state(t, m, "shop", lsp.Go).Error == "" {
				t.Error("no reason")
			}
			// A page that keeps asking does not keep starting programs.
			for range 5 {
				if _, err := m.Hover(t.Context(), "shop", "main.go", 1, 1); err == nil {
					t.Error("no error")
				}
			}
			if n := len(e.starts()); n != 1 {
				t.Errorf("%d starts", n)
			}
			// The user can try again.
			m.Stop("shop")
			e.set("mode", "")
			if _, err := m.Hover(t.Context(), "shop", "main.go", 1, 1); err != nil {
				t.Error(err)
			}
		})
	}
}

func TestSlowServers(t *testing.T) {
	for _, mode := range []string{"slow", "hang-init", "ignore-shutdown slow"} {
		t.Run(mode, func(t *testing.T) {
			e := newEnv(t)
			e.goplsInstalled()
			e.project("shop", sources)
			m := e.manager()
			e.allow(m, "shop")
			e.set("mode", mode)
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			start := time.Now()
			if _, err := m.Hover(ctx, "shop", "main.go", 1, 1); err == nil {
				t.Fatal("no error")
			}
			if strings.Contains(mode, "slow") {
				wait(t, "the cancel", func() bool { return slices.Contains(e.methods(), "$/cancelRequest") })
			}
			m.Close()
			if d := time.Since(start); d > 8*time.Second {
				t.Errorf("took %s", d)
			}
		})
	}
	e := newEnv(t)
	e.goplsInstalled()
	e.project("shop", sources)
	m := e.manager()
	e.allow(m, "shop")
	e.set("mode", "error")
	if _, err := m.Hover(t.Context(), "shop", "main.go", 1, 1); err == nil || len(err.Error()) > 400 {
		t.Error(err)
	}
}

func TestGrants(t *testing.T) {
	e := newEnv(t)
	gopls := e.goplsInstalled()
	p := e.project("shop", sources)
	m := e.manager()
	e.allow(m, "shop")
	allowed := func(m *Manager) bool { return state(t, m, "shop", lsp.Go).Allowed }
	if !allowed(m) || !allowed(e.manager()) {
		t.Fatal("not allowed")
	}

	// Another folder ends it, and going back does not bring it back.
	other := filepath.Join(e.base, "other")
	e.write(filepath.Join(other, "main.go"), sources["main.go"])
	if _, err := m.Hover(t.Context(), "shop", "main.go", 1, 1); err != nil {
		t.Fatal(err)
	}
	e.projects[0].Path = other
	if allowed(m) {
		t.Error("allowed in another folder")
	}
	if _, err := m.Hover(t.Context(), "shop", "main.go", 1, 1); !errors.Is(err, lsp.ErrNotAllowed) {
		t.Error(err)
	}
	m.Enforce()
	m.mu.Lock()
	running := len(m.running)
	m.mu.Unlock()
	if running != 0 {
		t.Error("the server still runs")
	}
	e.projects[0].Path = p.Path
	if allowed(m) || allowed(e.manager()) {
		t.Error("it came back")
	}

	// A project that is gone.
	e.allow(m, "shop")
	kept := e.projects
	e.projects = nil
	m.Enforce()
	e.projects = kept
	if allowed(m) {
		t.Error("allowed for a removed project")
	}

	// Turned off by the user, also with Allow without programs.
	e.allow(m, "shop")
	if err := m.Allow("shop", p.Path, nil); err != nil || allowed(m) {
		t.Error(err, allowed(m))
	}

	// A list that something else has written is not used.
	e.allow(m, "shop")
	list := filepath.Join(e.data, grantsFile)
	body, err := os.ReadFile(list)
	if err != nil {
		t.Fatal(err)
	}
	e.write(list, strings.Replace(string(body), filepath.Base(gopls.Path), "evil", 1))
	again := e.manager()
	if status, err := again.Status("shop"); err != nil || status.Warning == "" || allowed(again) {
		t.Errorf("%+v %v", status, err)
	}
	e.write(list, `{"projects":{"shop":{}}}`)
	if allowed(e.manager()) {
		t.Error("a list without a code")
	}
	if err := os.Remove(list); err != nil {
		t.Fatal(err)
	}
	if status, _ := e.manager().Status("shop"); status.Warning == "" {
		t.Error("no warning for a deleted list")
	}

	// Another program than the one that the user saw needs a new permission.
	m = e.manager()
	e.allow(m, "shop")
	first := filepath.Join(e.base, "first")
	e.program(filepath.Join(first, "gopls"))
	m.cfg.Env[0] = "PATH=" + first + string(filepath.ListSeparator) + e.bin
	before := len(e.starts())
	if allowed(m) {
		t.Error("another program is allowed")
	}
	if _, err := m.Hover(t.Context(), "shop", "main.go", 1, 1); err == nil {
		t.Error("another program ran")
	}
	if len(e.starts()) != before {
		t.Error("a server started")
	}
	if err := m.Allow("shop", p.Path, []lsp.Program{gopls}); err == nil {
		t.Error("allowed a program that would not run")
	}
}

// A project that an agent moved cannot keep its server.
func TestTurnOffStops(t *testing.T) {
	e := newEnv(t)
	e.goplsInstalled()
	e.project("shop", sources)
	m := e.manager()
	e.allow(m, "shop")
	if _, err := m.Hover(t.Context(), "shop", "main.go", 1, 1); err != nil {
		t.Fatal(err)
	}
	if err := m.TurnOff("shop"); err != nil {
		t.Fatal(err)
	}
	wait(t, "exit", func() bool { return slices.Contains(e.methods(), "exit") })
	if _, err := m.Hover(t.Context(), "shop", "main.go", 1, 1); !errors.Is(err, lsp.ErrNotAllowed) {
		t.Error(err)
	}
}
