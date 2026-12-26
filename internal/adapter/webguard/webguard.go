// Package webguard closes what the Content Security Policy of the page cannot.
//
// The page calls Go on paths of its own address. In desktop builds, Wails 3.2.0 answers such a call
// with any method and from any page, and reads the call from the address if there is no body. So markup
// alone, such as an image, could call every method of the app. Middleware only lets through what the
// runtime of Wails sends.
//
// A policy also does not say where a window may go, and another page in the window of the app would
// get its events. KeepOnOwnPages stops that.
package webguard

import (
	"net/http"
	"net/url"
	"runtime"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"
)

const (
	// runtimePath is where Wails answers calls from the page.
	runtimePath = "/wails/runtime"
	// streamPath is what every path of the streams of Wails starts with. The browser panel is one.
	streamPath = "/wails/stream/"
	// streamHeader names the page that opens a stream. The runtime of Wails always sends it.
	streamHeader = "x-wails-stream-session"
	// clientHeader names the page that calls. The runtime of Wails always sends it, and no markup can.
	clientHeader = "x-wails-client-id"
)

// Middleware is for the assets of the app. It refuses calls that do not come from the runtime of the
// page.
func Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == runtimePath && !fromRuntime(runtime.GOOS, serverBuild, r) ||
			strings.HasPrefix(r.URL.Path, streamPath) && !fromStream(runtime.GOOS, serverBuild, r) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func fromRuntime(goos string, server bool, r *http.Request) bool {
	if r.Method != http.MethodPost || r.Header.Get(clientHeader) == "" {
		return false
	}
	// A script of another site can set the header, and WebKitGTK sends such a call without asking
	// first: it only keeps the answer from the script. So the origin counts too. A webview does not
	// always send the origin of its own page, but does send that of another site. A server build is
	// reached over real HTTP, and Wails checks the origin there.
	origin := r.Header.Get("Origin")
	return server || origin == "" || own(goos, origin)
}

// fromStream is fromRuntime for the streams, which the runtime asks for with GET and POST. A server
// build opens them as WebSockets, which cannot set headers, and Wails checks their origin.
func fromStream(goos string, server bool, r *http.Request) bool {
	if server {
		return true
	}
	origin := r.Header.Get("Origin")
	return (r.Method == http.MethodGet || r.Method == http.MethodPost) && r.Header.Get(streamHeader) != "" &&
		(origin == "" || own(goos, origin))
}

// own reports whether an address, or an origin, belongs to the pages of the app on a system. The port
// does not matter: Wails answers these addresses itself, whatever the port.
func own(goos, address string) bool {
	u, err := url.Parse(address)
	if err != nil || u.User != nil || u.Opaque != "" {
		return false
	}
	if goos == "windows" {
		return u.Scheme == "http" && u.Hostname() == "wails.localhost"
	}
	return u.Scheme == "wails" && u.Hostname() == "localhost"
}

// mayNavigate reports whether the window of the app may go to an address: the page of the app, with
// any query or fragment. The other paths of the app are not pages, and there is no way back from them.
// Not even /index.html is one: the page knows no such route, and says so.
func mayNavigate(goos, address string) bool {
	u, err := url.Parse(address)
	return err == nil && own(goos, address) && (u.Path == "" || u.Path == "/")
}

// KeepOnOwnPages cancels every navigation of a window that leaves the page of the app: from a link,
// markup, a script, or something dropped on the window. Links that the app opens in the browser are not
// navigations of the window. Call it before the app runs. A server build has no window, so there it
// does nothing.
func KeepOnOwnPages(window *application.WebviewWindow) {
	keepOnOwnPages(window)
}
