package browser

// The window of FoxTerm can call functions that type into terminals, so it only shows the page of the
// app: web pages open in a browser of their own. These tests read the source of the repository for what
// would change that. internal/attack/probe shows what a page could do if it did.

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
)

const (
	applicationPackage = "github.com/wailsapp/wails/v3/pkg/application"
	updaterPackage     = "github.com/wailsapp/wails/v3/pkg/updater"
	attackPackage      = "foxterm/internal/attack"
	webguardPackage    = "foxterm/internal/adapter/webguard"

	// The test program, which opens other pages in a window on purpose. It is no part of the app.
	attackFolder = "internal/attack"
	// The only files that may listen on the network: the ports that are forwarded to another computer, the
	// bridge of the browser of agents, the port for the other computers of the user, and the one that the browser
	// comes back to from a sign-in. No page can use the last three, which TestBridgeRefuses, TestRealBridgeAttackerPage,
	// TestRealRemoteAttackerPage, TestReceive of package orgserver, and TestRealSignInAttackerPage show.
	forwardedPorts = "internal/adapter/remote/client/listen.go"
	agentBridge    = "internal/infra/browser/bridge.go"
	remoteAccess   = "internal/adapter/remote/h3/listen.go"
	signIn         = "internal/infra/orgserver/receive.go"
)

var (
	// What puts another page into the page of the app, or changes what the window shows.
	otherPage = regexp.MustCompile(`(?i)iframe|<\s*(frame|frameset|object|embed|webview|portal)\b|` +
		`createElement(NS)?\s*\([^)]*['"\x60](frame|object|embed|webview|portal)['"\x60]|\bSetURL\b|\bSetHTML\b`)
	// Build tags that add a server on TCP to Wails.
	serverTag = regexp.MustCompile(`-tags[ =]+["']?[\w,]*\b(server|mcp)\b`)
)

// parsedFile is a Go file of the app.
type parsedFile struct {
	name string
	set  *token.FileSet
	file *ast.File
	// imports are the names that the file gives to the packages that it imports.
	imports map[string]string
}

// appFiles parses the Go files that can be part of the app: all but the tests and the test program.
func appFiles(files fs.FS) ([]parsedFile, error) {
	var parsed []parsedFile
	err := fs.WalkDir(files, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if name == attackFolder || name == "frontend" || name == "docs" || name == "bin" || name != "." && strings.HasPrefix(entry.Name(), ".") {
				return fs.SkipDir
			}
			// Another module is no part of the app, such as the server. The app only uses protocol.
			if _, err := fs.Stat(files, path.Join(name, "go.mod")); err == nil && name != "." && name != "protocol" {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}
		body, err := fs.ReadFile(files, name)
		if err != nil {
			return err
		}
		f := parsedFile{name: name, set: token.NewFileSet(), imports: map[string]string{}}
		if f.file, err = parser.ParseFile(f.set, name, body, parser.SkipObjectResolution); err != nil {
			return err
		}
		for _, spec := range f.file.Imports {
			imported, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			local := path.Base(imported)
			if spec.Name != nil {
				local = spec.Name.Name
			}
			f.imports[imported] = local
		}
		parsed = append(parsed, f)
		return nil
	})
	return parsed, err
}

// is reports whether an expression is the name of a package of the file.
func (f parsedFile) is(e ast.Expr, pkg, name string) bool {
	selector, ok := e.(*ast.SelectorExpr)
	if !ok || selector.Sel.Name != name {
		return false
	}
	x, ok := selector.X.(*ast.Ident)
	return ok && f.imports[pkg] != "" && x.Name == f.imports[pkg]
}

// values returns the fields of a composite literal.
func values(literal *ast.CompositeLit) map[string]ast.Expr {
	fields := map[string]ast.Expr{}
	for _, element := range literal.Elts {
		if pair, ok := element.(*ast.KeyValueExpr); ok {
			if key, ok := pair.Key.(*ast.Ident); ok {
				fields[key.Name] = pair.Value
			}
		}
	}
	return fields
}

// checkGoSources reports what in the Go code of the app could show another page in a window, or could
// be reached by a page in a browser.
func checkGoSources(files fs.FS) ([]string, error) {
	parsed, err := appFiles(files)
	if err != nil {
		return nil, err
	}
	var problems []string
	windows, guards := 0, 0
	for _, f := range parsed {
		report := func(node ast.Node, problem string) {
			problems = append(problems, f.name+":"+strconv.Itoa(f.set.Position(node.Pos()).Line)+": "+problem)
		}
		if _, ok := f.imports[attackPackage]; ok {
			report(f.file, "imports the test tool with the attacker page")
		}
		if f.imports[applicationPackage] == "." {
			report(f.file, "imports Wails without a name, which this test cannot read")
		}
		// The types of window options that are written as a literal, where their fields can be read.
		literals := map[ast.Expr]bool{}
		ast.Inspect(f.file, func(node ast.Node) bool {
			switch n := node.(type) {
			case *ast.CompositeLit:
				switch {
				case f.is(n.Type, applicationPackage, "WebviewWindowOptions"):
					literals[n.Type] = true
					fields := values(n)
					// With "?screen", the page of the app shows the screen of another computer.
					if url, ok := fields["URL"].(*ast.BasicLit); !ok || url.Value != `"/"` && url.Value != `"/?screen"` {
						report(n, `a window must have URL: "/" or "/?screen"`)
					}
					if _, ok := fields["HTML"]; ok {
						report(n, "a window must not have HTML of its own")
					}
				case f.is(n.Type, updaterPackage, "Config"):
					// Without it, the updater opens a window of its own.
					if window := values(n)["Window"]; window == nil || !f.is(window, updaterPackage, "WindowNone") {
						report(n, "the updater must have Window: updater.WindowNone")
					}
				}
			case *ast.SelectorExpr:
				switch {
				case f.is(n, applicationPackage, "WebviewWindowOptions") && !literals[n]:
					report(n, "write the options of a window where it is made, so that this test can read its address")
				case f.is(n, applicationPackage, "NewWindow"):
					report(n, "make a window with app.Window.NewWithOptions")
				case slices.Contains([]string{"SetURL", "SetHTML", "NewEmbeddedWebView"}, n.Sel.Name):
					report(n, n.Sel.Name+" shows another page")
				case n.Sel.Name == "KeepOnOwnPages":
					guards++
				}
			case *ast.Ident:
				// Messages of this kind come from any frame of any page in the window.
				if n.Name == "RawMessageHandler" {
					report(n, "a RawMessageHandler takes messages from any page in the window")
				}
			case *ast.CallExpr:
				call, ok := n.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				if manager, ok := call.X.(*ast.SelectorExpr); ok && manager.Sel.Name == "Window" {
					switch call.Sel.Name {
					case "New":
						report(n, `make a window with NewWithOptions and URL: "/"`)
					case "NewWithOptions":
						windows++
						literal, ok := n.Args[0].(*ast.CompositeLit)
						if !ok || !f.is(literal.Type, applicationPackage, "WebviewWindowOptions") {
							report(n, "write the options of a window where it is made, so that this test can read its address")
						}
					}
				}
				if f.name != forwardedPorts && f.name != agentBridge && f.name != remoteAccess && f.name != signIn && listens(f, n, call) {
					report(n, "listens on the network: a web page in a browser can reach that. Add it to the test with the attacker page, and to this one")
				}
			}
			return true
		})
	}
	if windows == 0 {
		problems = append(problems, "found no window, so this test checks nothing")
	}
	if windows != guards && !guardsEveryWindow(parsed) {
		problems = append(problems, "every window needs webguard.KeepOnOwnPages: "+strconv.Itoa(windows)+" windows, "+strconv.Itoa(guards)+" calls")
	}
	return problems, nil
}

// guardsEveryWindow reports whether a function gives webguard.KeepOnOwnPages to app.Window.OnCreate,
// which Wails calls for every window before it runs, and is called before the first window is made. It
// only knows this one shape, so that nothing can make the guard depend on something:
//
//	func guard(app *application.App) {
//		app.Window.OnCreate(func(w application.Window) {
//			if window, ok := w.(*application.WebviewWindow); ok {
//				webguard.KeepOnOwnPages(window)
//			}
//		})
//	}
func guardsEveryWindow(parsed []parsedFile) bool {
	guards := map[string]bool{}
	functions := func(visit func(f parsedFile, fn *ast.FuncDecl)) {
		for _, f := range parsed {
			for _, d := range f.file.Decls {
				if fn, ok := d.(*ast.FuncDecl); ok && fn.Recv == nil && fn.Body != nil {
					visit(f, fn)
				}
			}
		}
	}
	functions(func(f parsedFile, fn *ast.FuncDecl) {
		if len(fn.Body.List) == 0 {
			return
		}
		call := windowCall(fn.Body.List[0], "OnCreate")
		if call == nil || len(call.Args) != 1 {
			return
		}
		callback, ok := call.Args[0].(*ast.FuncLit)
		if !ok || len(callback.Body.List) != 1 {
			return
		}
		// Every window is a WebviewWindow, so this is no condition.
		check, ok := callback.Body.List[0].(*ast.IfStmt)
		if !ok {
			return
		}
		assign, ok := check.Init.(*ast.AssignStmt)
		if !ok || len(assign.Lhs) != 2 || len(assign.Rhs) != 1 {
			return
		}
		assertion, ok := assign.Rhs[0].(*ast.TypeAssertExpr)
		if !ok {
			return
		}
		pointer, ok := assertion.Type.(*ast.StarExpr)
		if !ok || !f.is(pointer.X, applicationPackage, "WebviewWindow") || !sameName(check.Cond, assign.Lhs[1]) {
			return
		}
		for _, statement := range check.Body.List {
			call := called(statement)
			if call == nil {
				return
			}
			if f.is(call.Fun, webguardPackage, "KeepOnOwnPages") && len(call.Args) == 1 && sameName(call.Args[0], assign.Lhs[0]) {
				guards[f.file.Name.Name+"."+fn.Name.Name] = true
			}
		}
	})
	found := false
	functions(func(f parsedFile, fn *ast.FuncDecl) {
		guarded := false
		for _, statement := range fn.Body.List {
			if call := called(statement); call != nil {
				if name, ok := call.Fun.(*ast.Ident); ok && guards[f.file.Name.Name+"."+name.Name] {
					guarded = true
				}
			}
			if assign, ok := statement.(*ast.AssignStmt); ok && len(assign.Rhs) == 1 && windowCall(&ast.ExprStmt{X: assign.Rhs[0]}, "NewWithOptions") != nil {
				found = found || guarded
			}
		}
	})
	return found
}

// called returns the call that a statement consists of, or nil.
func called(statement ast.Stmt) *ast.CallExpr {
	if s, ok := statement.(*ast.ExprStmt); ok {
		call, _ := s.X.(*ast.CallExpr)
		return call
	}
	return nil
}

// windowCall returns the call of a method of app.Window that a statement consists of, or nil.
func windowCall(statement ast.Stmt, method string) *ast.CallExpr {
	call := called(statement)
	if call == nil {
		return nil
	}
	fun, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || fun.Sel.Name != method {
		return nil
	}
	if manager, ok := fun.X.(*ast.SelectorExpr); !ok || manager.Sel.Name != "Window" {
		return nil
	}
	return call
}

func sameName(a, b ast.Expr) bool {
	x, ok := a.(*ast.Ident)
	y, ok2 := b.(*ast.Ident)
	return ok && ok2 && x.Name == y.Name
}

// listens reports whether a call opens a port.
func listens(f parsedFile, call *ast.CallExpr, fun *ast.SelectorExpr) bool {
	switch {
	case f.is(fun, "net", "Listen"):
		// A Unix socket is out of reach of a browser.
		network, ok := call.Args[0].(*ast.BasicLit)
		return !ok || network.Value != `"unix"`
	case f.is(fun, "net", "ListenTCP"), f.is(fun, "net/http/httptest", "NewServer"), f.is(fun, "crypto/tls", "Listen"):
		return true
	}
	return fun.Sel.Name == "ListenAndServe" || fun.Sel.Name == "ListenAndServeTLS"
}

// checkPageSources reports what in the page of the app would put another page into it.
func checkPageSources(files fs.FS) ([]string, error) {
	var problems []string
	checked := 0
	for _, folder := range []string{"frontend/src", "frontend/static"} {
		// There may be no folder of static files.
		if _, err := fs.Stat(files, folder); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		err := fs.WalkDir(files, folder, func(name string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			if !slices.Contains([]string{".svelte", ".ts", ".js", ".mjs", ".html", ".svg", ".css"}, path.Ext(name)) {
				return nil
			}
			body, err := fs.ReadFile(files, name)
			if err != nil {
				return err
			}
			checked++
			for i, line := range strings.Split(string(body), "\n") {
				if found := otherPage.FindString(line); found != "" {
					problems = append(problems, name+":"+strconv.Itoa(i+1)+": "+strconv.Quote(found)+" can show another page inside the app")
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	if checked == 0 {
		problems = append(problems, "found no source of the page, so this test checks nothing")
	}
	return problems, nil
}

func TestAppOnlyShowsItsOwnPage(t *testing.T) {
	repository := os.DirFS("../../..")
	// These are exceptions of the checks, so one that was moved would let something else through.
	for _, name := range []string{attackFolder, forwardedPorts, agentBridge, remoteAccess, signIn, strings.TrimPrefix(attackPackage, "foxterm/"), strings.TrimPrefix(webguardPackage, "foxterm/")} {
		if _, err := fs.Stat(repository, name); err != nil {
			t.Error(err)
		}
	}
	for _, check := range []func(fs.FS) ([]string, error){checkGoSources, checkPageSources} {
		problems, err := check(repository)
		if err != nil {
			t.Fatal(err)
		}
		for _, problem := range problems {
			t.Error(problem)
		}
	}
	for _, name := range []string{"Taskfile.yml", "build/config.yml", ".github/workflows/build.yml"} {
		body, err := fs.ReadFile(repository, name)
		if err != nil {
			t.Fatal(err)
		}
		if tag := serverTag.Find(body); tag != nil {
			t.Errorf("%s builds with %q, which adds a server on TCP to the app", name, tag)
		}
	}
}

// The checks above must notice what they are for.
func TestPageChecksFail(t *testing.T) {
	const window = `package main
import "github.com/wailsapp/wails/v3/pkg/application"
import "foxterm/internal/adapter/webguard"
func run(app *application.App) {
	w := app.Window.NewWithOptions(application.WebviewWindowOptions{URL: "/"})
	webguard.KeepOnOwnPages(w)
}
`
	goFiles := func(extra string) fstest.MapFS {
		files := fstest.MapFS{"app.go": {Data: []byte(window)}}
		if extra != "" {
			files["more.go"] = &fstest.MapFile{Data: []byte("package main\n" + extra)}
		}
		return files
	}
	if problems, err := checkGoSources(goFiles("")); err != nil || len(problems) != 0 {
		t.Fatalf("a single window on \"/\": %v, %v", problems, err)
	}
	const wails = `import "github.com/wailsapp/wails/v3/pkg/application"` + "\n"
	const guarded = "\nfunc g(w *application.WebviewWindow) { webguard.KeepOnOwnPages(w) }"
	for name, extra := range map[string]string{
		"another address":  wails + `func f(app *application.App) { app.Window.NewWithOptions(application.WebviewWindowOptions{URL: "https://example.com/"}) }` + guarded,
		"another path":     wails + `func f(app *application.App) { app.Window.NewWithOptions(application.WebviewWindowOptions{URL: "/other"}) }` + guarded,
		"another query":    wails + `func f(app *application.App) { app.Window.NewWithOptions(application.WebviewWindowOptions{URL: "/?other"}) }` + guarded,
		"no address":       wails + `func f(app *application.App) { app.Window.NewWithOptions(application.WebviewWindowOptions{}) }` + guarded,
		"address variable": wails + `func f(app *application.App, u string) { app.Window.NewWithOptions(application.WebviewWindowOptions{URL: u}) }` + guarded,
		"own HTML":         wails + `func f(app *application.App) { app.Window.NewWithOptions(application.WebviewWindowOptions{URL: "/", HTML: "x"}) }` + guarded,
		"options variable": wails + `func f(app *application.App, o application.WebviewWindowOptions) { app.Window.NewWithOptions(o) }` + guarded,
		"default window":   wails + `func f(app *application.App) { app.Window.New() }`,
		"NewWindow":        wails + `func f() { application.NewWindow(application.WebviewWindowOptions{URL: "/"}) }`,
		"unguarded":        wails + `func f(app *application.App) { app.Window.NewWithOptions(application.WebviewWindowOptions{URL: "/"}) }`,
		"SetURL":           wails + `func f(w *application.WebviewWindow) { w.SetURL("https://example.com/") }`,
		"SetHTML":          wails + `func f(w *application.WebviewWindow) { w.SetHTML("x") }`,
		"embedded view":    wails + `func f(w *application.WebviewWindow) { application.NewEmbeddedWebView(w, application.EmbeddedWebViewOptions{}) }`,
		"raw messages":     wails + `var o = application.Options{RawMessageHandler: nil}`,
		"updater window":   `import "github.com/wailsapp/wails/v3/pkg/updater"` + "\nvar c = updater.Config{}",
		"attack tool":      `import _ "foxterm/internal/attack"`,
		"TCP":              `import "net"` + "\n" + `func f() { net.Listen("tcp", "127.0.0.1:0") }`,
		"ListenTCP":        `import "net"` + "\nfunc f() { net.ListenTCP(\"tcp\", nil) }",
		"HTTP server":      `import "net/http"` + "\n" + `func f() { http.ListenAndServe("localhost:1", nil) }`,
	} {
		if problems, err := checkGoSources(goFiles(extra)); err != nil || len(problems) == 0 {
			t.Errorf("%s was not noticed: %v", name, err)
		}
	}
	// One guard for all windows, of which one opens later.
	const everyWindow = `package main
import "github.com/wailsapp/wails/v3/pkg/application"
import "foxterm/internal/adapter/webguard"
func run(app *application.App) {
	guard(app)
	w := app.Window.NewWithOptions(application.WebviewWindowOptions{URL: "/"})
	w.Show()
}
func guard(app *application.App) {
	app.Window.OnCreate(func(w application.Window) {
		if window, ok := w.(*application.WebviewWindow); ok {
			webguard.KeepOnOwnPages(window)
		}
	})
}
func later(app *application.App) { app.Window.NewWithOptions(application.WebviewWindowOptions{URL: "/?screen"}) }
`
	if problems, err := checkGoSources(fstest.MapFS{"app.go": {Data: []byte(everyWindow)}}); err != nil || len(problems) != 0 {
		t.Errorf("a guard for every window: %v, %v", problems, err)
	}
	for name, change := range map[string][2]string{
		"never called":       {"\tguard(app)\n", ""},
		"called too late":    {"\tguard(app)\n\tw := app.Window.NewWithOptions(application.WebviewWindowOptions{URL: \"/\"})\n", "\tw := app.Window.NewWithOptions(application.WebviewWindowOptions{URL: \"/\"})\n\tguard(app)\n"},
		"called on a branch": {"\tguard(app)\n", "\tif app != nil { guard(app) }\n"},
		"only some windows":  {"; ok {", "; ok && window.Name() == \"\" {"},
		"gives up before":    {"\t\tif window", "\t\tif w.Name() != \"\" { return }\n\t\tif window"},
		"a branch inside":    {"\t\t\twebguard.KeepOnOwnPages(window)", "\t\t\tif window.Name() == \"\" { webguard.KeepOnOwnPages(window) }"},
		"another window":     {"KeepOnOwnPages(window)", "KeepOnOwnPages(main)"},
		"not when created":   {"OnCreate", "OnClose"},
	} {
		source := strings.Replace(everyWindow, change[0], change[1], 1)
		if source == everyWindow {
			t.Fatalf("%s changes nothing", name)
		}
		if problems, err := checkGoSources(fstest.MapFS{"app.go": {Data: []byte(source)}}); err != nil || len(problems) == 0 {
			t.Errorf("a guard that is %q was not noticed: %v", name, err)
		}
	}
	if problems, _ := checkGoSources(fstest.MapFS{}); len(problems) == 0 {
		t.Error("a repository without a window passed")
	}

	pageFiles := func(line string) fstest.MapFS {
		return fstest.MapFS{
			"frontend/src/app.html":  {Data: []byte("<!doctype html>\n" + line)},
			"frontend/static/x.css":  {Data: []byte("")},
			"frontend/src/other.png": {Data: []byte("iframe")},
		}
	}
	if problems, err := checkPageSources(pageFiles("<div>frame</div>")); err != nil || len(problems) != 0 {
		t.Errorf("a harmless page: %v, %v", problems, err)
	}
	for _, line := range []string{
		`<iframe src="https://example.com"></iframe>`,
		`<IFrame />`,
		`document.createElement('iframe')`,
		`document.createElement("object")`,
		`<webview src="x">`,
		`<embed src="x">`,
		`await Window.SetURL(address)`,
	} {
		if problems, err := checkPageSources(pageFiles(line)); err != nil || len(problems) == 0 {
			t.Errorf("%q was not noticed: %v", line, err)
		}
	}
	if !serverTag.MatchString("go build -tags production,server -o x .") || !serverTag.MatchString("go build -tags=mcp .") || serverTag.MatchString("go build -tags production -o x .") {
		t.Error("the build tags are not read right")
	}
}
