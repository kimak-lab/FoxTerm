package webguard

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestOwn(t *testing.T) {
	for _, c := range []struct {
		goos, address string
		own           bool
	}{
		{"linux", "wails://localhost/", true},
		{"linux", "wails://localhost", true},
		{"linux", "wails://localhost:9245/?again#here", true},
		{"darwin", "wails://localhost/", true},
		{"windows", "http://wails.localhost/", true},
		{"windows", "http://wails.localhost:9245/index.html", true},
		// Elsewhere than on Windows, this would be a server on this computer.
		{"linux", "http://wails.localhost/", false},
		{"windows", "wails://localhost/", false},
		{"windows", "https://wails.localhost/", false},
		{"windows", "http://wails.localhost.example.com/", false},
		{"windows", "http://wails.localhost@example.com/", false},
		{"windows", "http://user@wails.localhost/", false},
		{"linux", "wails://localhost.example.com/", false},
		{"linux", "wails://example.com/", false},
		{"linux", "http://127.0.0.1:8765/", false},
		{"linux", "http://localhost/", false},
		{"linux", "https://example.com/", false},
		{"linux", "file:///etc/passwd", false},
		{"linux", "data:text/html,x", false},
		{"linux", "blob:wails://localhost/1234", false},
		{"linux", "javascript:alert(1)", false},
		{"linux", "about:blank", false},
		{"linux", "null", false},
		{"linux", "", false},
	} {
		if got := own(c.goos, c.address); got != c.own {
			t.Errorf("own(%s, %q) = %v", c.goos, c.address, got)
		}
	}
}

func TestMayNavigate(t *testing.T) {
	for _, c := range []struct {
		goos, address string
		may           bool
	}{
		{"linux", "wails://localhost/", true},
		{"linux", "wails://localhost", true},
		{"linux", "wails://localhost:9245/?again#here", true},
		{"darwin", "wails://localhost/", true},
		{"windows", "http://wails.localhost/", true},
		{"windows", "http://wails.localhost:9245/#here", true},
		{"linux", "wails://localhost/index.html", false},
		{"linux", "wails://localhost/nothing", false},
		{"linux", "wails://localhost/wails/runtime?object=0", false},
		{"linux", "wails://localhost//", false},
		{"windows", "http://wails.localhost/_app/start.js", false},
		{"linux", "https://example.com/", false},
		{"linux", "file:///", false},
		{"linux", "about:blank", false},
		{"linux", "", false},
	} {
		if got := mayNavigate(c.goos, c.address); got != c.may {
			t.Errorf("mayNavigate(%s, %q) = %v", c.goos, c.address, got)
		}
	}
}

func TestMiddleware(t *testing.T) {
	var reached bool
	handler := Middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	for _, c := range []struct {
		name, method, path, client string
		pass                       bool
	}{
		{"an image in the markup", "GET", "/wails/runtime?object=0&method=0&args=%7B%7D", "", false},
		{"a form, or a fetch without the header", "POST", "/wails/runtime?object=0&method=0", "", false},
		{"an encoded path", "GET", "/wails/%72untime", "", false},
		{"another method", "GET", "/wails/runtime", "abc", false},
		{"what a browser asks before a call of another site", "OPTIONS", "/wails/runtime", "", false},
		{"the runtime of the page", "POST", "/wails/runtime", "abc", true},
		{"the page", "GET", "/", "", true},
		{"the runtime itself", "GET", "/wails/runtime.js", "", true},
	} {
		r := httptest.NewRequest(c.method, c.path, nil)
		if c.client != "" {
			r.Header.Set("x-wails-client-id", c.client)
		}
		w := httptest.NewRecorder()
		reached = false
		handler.ServeHTTP(w, r)
		if reached != c.pass || (w.Code == http.StatusForbidden) == c.pass {
			t.Errorf("%s: passed %v with status %d, want passed %v", c.name, reached, w.Code, c.pass)
		}
	}
}

func TestCallOfAnotherOrigin(t *testing.T) {
	for _, c := range []struct {
		goos, origin string
		server, pass bool
	}{
		{"linux", "", false, true},
		{"linux", "wails://localhost", false, true},
		{"windows", "http://wails.localhost", false, true},
		{"linux", "http://127.0.0.1:8765", false, false},
		{"windows", "https://example.com", false, false},
		{"linux", "null", false, false},
		// Wails checks the origin of a server build.
		{"linux", "http://127.0.0.1:8080", true, true},
	} {
		r := httptest.NewRequest("POST", runtimePath, nil)
		r.Header.Set(clientHeader, "abc")
		if c.origin != "" {
			r.Header.Set("Origin", c.origin)
		}
		if got := fromRuntime(c.goos, c.server, r); got != c.pass {
			t.Errorf("%s, origin %q, server %v: %v", c.goos, c.origin, c.server, got)
		}
	}
}

// The browser panel is a stream of Wails, which only the runtime of the page may open.
func TestStreams(t *testing.T) {
	var reached bool
	handler := Middleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	for _, c := range []struct {
		name, method, path, session, origin string
		pass                                bool
	}{
		{"an image in the markup", "GET", "/wails/stream/poll", "", "", false},
		{"a form, or a fetch without the header", "POST", "/wails/stream/send", "", "", false},
		{"an encoded path", "GET", "/wails/%73tream/poll", "", "", false},
		{"another path below it", "GET", "/wails/stream/else", "", "", false},
		{"another method", "OPTIONS", "/wails/stream/send", "abc", "", false},
		{"another site", "POST", "/wails/stream/send", "abc", "https://example.com", false},
		{"a sandboxed frame", "POST", "/wails/stream/send", "abc", "null", false},
		{"the runtime asks", "GET", "/wails/stream/poll", "abc", "", true},
		{"the runtime sends", "POST", "/wails/stream/send", "abc", "", true},
	} {
		r := httptest.NewRequest(c.method, c.path, nil)
		if c.session != "" {
			r.Header.Set("x-wails-stream-session", c.session)
		}
		if c.origin != "" {
			r.Header.Set("Origin", c.origin)
		}
		w := httptest.NewRecorder()
		reached = false
		handler.ServeHTTP(w, r)
		if !serverBuild && (reached != c.pass || (w.Code == http.StatusForbidden) == c.pass) {
			t.Errorf("%s: passed %v with status %d, want passed %v", c.name, reached, w.Code, c.pass)
		}
	}
	// The page of the app, on every system.
	for goos, origin := range map[string]string{"linux": "wails://localhost", "darwin": "wails://localhost", "windows": "http://wails.localhost"} {
		r := httptest.NewRequest("POST", streamPath+"send", nil)
		r.Header.Set(streamHeader, "abc")
		r.Header.Set("Origin", origin)
		if !fromStream(goos, false, r) {
			t.Errorf("%s: the page of the app is refused", goos)
		}
	}
}

type fakeWrapper struct{ webview *int }

func (*fakeWrapper) EmbeddedPolicy(func(string) bool) (func(), error) { return nil, nil }

func TestWebView2Of(t *testing.T) {
	type window struct{ chromium *fakeWrapper }
	type outer struct{ impl any }

	wrapper := &fakeWrapper{webview: new(int)}
	view, err := webView2Of(&outer{impl: &window{chromium: wrapper}})
	if err != nil || view != embeddedPolicy(wrapper) {
		t.Errorf("got %p and %v, want the wrapper %p", view, err, wrapper)
	}
	view, err = webView2Of(&outer{impl: &window{chromium: &fakeWrapper{}}})
	if err != nil || view != nil {
		t.Errorf("a wrapper without a WebView2: got %p and %v, want nothing", view, err)
	}

	type withoutRules struct{ webview *int }
	for name, of := range map[string]any{
		"nothing":           nil,
		"no window yet":     &outer{},
		"no wrapper":        &outer{impl: &window{}},
		"another field":     &outer{impl: &struct{ chromium int }{}},
		"no WebView2 field": &outer{impl: &struct{ chromium *struct{ n int } }{&struct{ n int }{}}},
		"no rules":          &outer{impl: &struct{ chromium *withoutRules }{&withoutRules{new(int)}}},
	} {
		if view, err := webView2Of(of); err == nil || view != nil {
			t.Errorf("%s: got %p and %v, want an error", name, view, err)
		}
	}
}

// The guards rely on parts of Wails that it does not promise to keep. After an upgrade, check them again.
func TestWailsAsExpected(t *testing.T) {
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}}", "github.com/wailsapp/wails/v3").Output()
	if err != nil {
		t.Fatal(err)
	}
	dir := strings.TrimSpace(string(out))
	source := func(path string) string {
		b, err := os.ReadFile(filepath.Join(dir, path))
		if err != nil {
			t.Fatal(err)
		}
		return strings.ReplaceAll(string(b), "\r\n", "\n")
	}

	// fields returns the names and types of a struct, with an embedded struct as its type only.
	fields := func(path, name string) []string {
		file, err := parser.ParseFile(token.NewFileSet(), path, source(path), 0)
		if err != nil {
			t.Fatal(err)
		}
		var found []string
		ast.Inspect(file, func(n ast.Node) bool {
			spec, ok := n.(*ast.TypeSpec)
			if !ok || spec.Name.Name != name {
				return true
			}
			for _, f := range spec.Type.(*ast.StructType).Fields.List {
				if len(f.Names) == 0 {
					found = append(found, types.ExprString(f.Type))
				}
				for _, n := range f.Names {
					found = append(found, n.Name+" "+types.ExprString(f.Type))
				}
			}
			return false
		})
		return found
	}
	has := func(path, name, field string) {
		if got := fields(path, name); !slices.Contains(got, field) {
			t.Errorf("%s in %s has no field %q: %v", name, path, field, got)
		}
	}
	const edge = "internal/webview2/pkg/edge/"
	has("pkg/application/webview_window.go", "WebviewWindow", "impl webviewWindowImpl")
	has("pkg/application/webview_window_windows.go", "windowsWebviewWindow", "chromium *edge.Chromium")
	has(edge+"chromium.go", "Chromium", "webview *ICoreWebView2")
	// The rule about navigation is set before anything that can fail, and the handler that Wails adds
	// to each WebView2 follows it.
	if !strings.Contains(source(edge+"embedded_policy_windows.go"),
		"func (e *Chromium) EmbeddedPolicy(allow func(string) bool) (func(), error) {\n\te.NavigationPolicy = allow\n") {
		t.Error("EmbeddedPolicy of Wails has changed")
	}
	chromium := source(edge + "chromium.go")
	if !strings.Contains(chromium, "AddNavigationStarting(e.navigationStarting,") ||
		!strings.Contains(chromium, "!e.allowEmbeddedNavigation(args)") {
		t.Error("Wails does not ask the rule about navigations")
	}

	// On macOS, the guard adds a method to this class, which must not have one of its own.
	if !strings.Contains(source("pkg/application/webview_window_darwin.h"), "@interface WebviewWindowDelegate : ") {
		t.Error("the delegate of the windows on macOS has another name")
	}
	if strings.Contains(source("pkg/application/webview_window_darwin.m"), "decidePolicyForNavigationAction") {
		t.Error("Wails decides about navigations on macOS now")
	}
	// Middleware guards this path, and the runtime names itself with this header.
	transport := source("pkg/application/transport_http.go")
	if !strings.Contains(transport, `case "`+runtimePath+`":`) || !strings.Contains(transport, `"`+clientHeader+`"`) {
		t.Error("Wails answers calls from the page differently")
	}
	// And the streams, on every path with this prefix.
	streams := source("pkg/application/stream_transport.go")
	if !strings.Contains(streams, `"`+streamPath+`"`) || !strings.Contains(streams, `"`+streamHeader+`"`) ||
		!strings.Contains(source("pkg/application/application.go"), "strings.HasPrefix(path, streamPath)") {
		t.Error("Wails serves its streams differently")
	}
}
