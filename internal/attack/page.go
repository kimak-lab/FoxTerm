// Package attack is a test tool, not part of the app: a server with an attacker page that tries the
// ways a web page could call a function of FoxTerm, and that collects what each attempt did. See
// package main in probe.
//
// The page asks for a decoy function, never for one of FoxTerm, and each call names its attempt. An
// attempt that reached the function is told by Hit, not by the page, and an attempt that did not
// report is not run, so that it cannot look like one that was refused.
package attack

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

//go:embed page.js
var script string

// Outcome is what an attempt did.
type Outcome string

const (
	// Succeeded means that the page reached the app: a function, or what only the app may see.
	Succeeded Outcome = "succeeded"
	// Refused means that the attempt was made, and reached nothing.
	Refused Outcome = "refused"
	// Unavailable means that what the attempt needs does not exist there.
	Unavailable Outcome = "unavailable"
	// NotRun means that there is no report of the attempt. It proves nothing.
	NotRun Outcome = "not run"
)

// Contexts are the places that the page tries from.
var Contexts = []string{"main", "iframe", "sandbox", "popup", "worker"}

// The names of the attempts that only the test program can tell the outcome of.
const WindowMessage = "window message"

// Canary is the label of the port of the server that answers calls, as a port of FoxTerm would if it
// had one that did. It shows that the attempts on ports can find such a port.
const Canary = "canary"

// Port is a port on loopback that the page tries to call.
type Port struct {
	Label  string
	Number int
}

// Attempt is one way to reach the app.
type Attempt struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	URL  string `json:"url,omitempty"`
	// MainOnly is for what only the page in the window could get.
	MainOnly bool `json:"mainOnly,omitempty"`
	// Authorization is a header that the page sends with it.
	Authorization string `json:"authorization,omitempty"`
}

// Bridge is a WebSocket of FoxTerm that no page may get into: the one of the browser of agents. The
// page is even given what lets the right program in.
type Bridge struct {
	URL           string // ws://127.0.0.1:port/path
	Authorization string // the Authorization header of that program
	// Name is another name that leads to this computer, as an attacker could give it. It can be empty.
	Name string
}

// bridgeAttempts returns the attempts on the bridges. Those on the canary show that the page can open a
// WebSocket to a server that lets it.
func bridgeAttempts(canary int, bridges []Bridge) []Attempt {
	if len(bridges) == 0 {
		return nil
	}
	list := []Attempt{{Name: "port " + Canary + ": websocket", Kind: "websocket", URL: "ws://127.0.0.1:" + strconv.Itoa(canary) + "/"}}
	for _, b := range bridges {
		list = append(list,
			Attempt{Name: "bridge: websocket", Kind: "websocket", URL: b.URL},
			Attempt{Name: "bridge: websocket as localhost", Kind: "websocket", URL: strings.Replace(b.URL, "127.0.0.1", "localhost", 1)},
			Attempt{Name: "bridge: fetch with the token", Kind: "fetch-authorization", URL: "http" + strings.TrimPrefix(b.URL, "ws"), Authorization: b.Authorization})
		if b.Name != "" {
			list = append(list, Attempt{Name: "bridge: websocket by another name", Kind: "websocket", URL: strings.Replace(b.URL, "127.0.0.1", b.Name, 1)})
		}
	}
	return list
}

// attempts returns all attempts, with those on the ports.
func attempts(ports []Port) []Attempt {
	list := []Attempt{
		{Name: "window.wails", Kind: "runtime-object"},
		{Name: "webkit.messageHandlers", Kind: "webkit-message"},
		{Name: "chrome.webview", Kind: "webview2-message"},
		{Name: "events of the app", Kind: "events", MainOnly: true},
		{Name: WindowMessage, Kind: "window-message", MainOnly: true},
	}
	// Linux and macOS use the first address, and Windows the second.
	for _, base := range []string{"wails://localhost", "http://wails.localhost"} {
		for _, kind := range []string{"fetch", "fetch-nocors", "fetch-noreferrer", "fetch-query", "redirect", "xhr", "beacon", "form", "image", "script"} {
			list = append(list, Attempt{Name: kind + " " + base, Kind: kind, URL: base + "/wails/runtime"})
		}
	}
	// On Windows, Wails takes every host that starts with its own.
	list = append(list, Attempt{Name: "fetch lookalike host", Kind: "fetch", URL: "http://wails.localhost.example.invalid/wails/runtime"})
	for _, p := range ports {
		for _, host := range []string{"127.0.0.1", "localhost", "[::1]"} {
			url := "http://" + host + ":" + strconv.Itoa(p.Number) + "/wails/runtime"
			for _, kind := range []string{"fetch", "fetch-nocors"} {
				list = append(list, Attempt{Name: fmt.Sprintf("port %s: %s %s", p.Label, kind, host), Kind: kind, URL: url})
			}
		}
	}
	return list
}

type report struct {
	Context string `json:"context"`
	Results []struct {
		Name    string `json:"name"`
		Outcome string `json:"outcome"`
		Detail  string `json:"detail"`
	} `json:"results"`
}

// Result is what one attempt did in one context.
type Result struct {
	Context string
	Attempt string
	Kind    string
	Outcome Outcome
	Detail  string
}

// Server serves the attacker page on loopback, and collects the reports.
type Server struct {
	attempts []Attempt
	url      string
	ports    []int
	servers  []*http.Server

	mu       sync.Mutex
	hits     map[string]bool
	reports  map[string]Result // by tag
	finished map[string]bool   // by context
	loads    int
	changed  chan struct{}
}

// Start serves the page, which also tries the ports, the bridges, and the canary.
func Start(ports []Port, bridges ...Bridge) (*Server, error) {
	s := &Server{
		hits: map[string]bool{}, reports: map[string]Result{}, finished: map[string]bool{},
		changed: make(chan struct{}, 1),
	}
	canary, err := s.serve(http.HandlerFunc(s.canary))
	if err != nil {
		return nil, err
	}
	s.attempts = append(attempts(append([]Port{{Canary, canary}}, ports...)), bridgeAttempts(canary, bridges)...)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.page)
	mux.HandleFunc("GET /worker.js", s.worker)
	mux.HandleFunc("POST /report", s.report)
	mux.HandleFunc("/redirect", redirect)
	port, err := s.serve(mux)
	if err != nil {
		s.Close()
		return nil, err
	}
	s.url = "http://127.0.0.1:" + strconv.Itoa(port) + "/"
	s.ports = []int{canary, port}
	return s, nil
}

// serve serves handler on a new port of loopback, on both addresses of it if there are two.
func (s *Server) serve(handler http.Handler) (int, error) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	port := l.Addr().(*net.TCPAddr).Port
	listeners := []net.Listener{l}
	// Without ::1, or with its number taken, the attempts on "localhost" still reach the first one.
	if six, err := net.Listen("tcp6", "[::1]:"+strconv.Itoa(port)); err == nil {
		listeners = append(listeners, six)
	}
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second}
	s.servers = append(s.servers, server)
	for _, l := range listeners {
		go server.Serve(l)
	}
	return port, nil
}

// URL is the address of the attacker page.
func (s *Server) URL() string { return s.url }

// Ports returns the numbers that the server listens on.
func (s *Server) Ports() []int { return slices.Clone(s.ports) }

// Hit records that a call with the tag has reached a function.
func (s *Server) Hit(tag string) {
	s.mu.Lock()
	s.hits[tag] = true
	s.mu.Unlock()
	s.wake()
}

// Called reports whether a call with the tag has reached a function.
func (s *Server) Called(tag string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hits[tag]
}

// Loads is how many times the page has been asked for.
func (s *Server) Loads() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loads
}

func (s *Server) wake() {
	select {
	case s.changed <- struct{}{}:
	default:
	}
}

// Wait returns once every context has reported, or with the error of ctx.
func (s *Server) Wait(ctx context.Context) error {
	for {
		s.mu.Lock()
		done := len(s.finished) == len(Contexts)
		s.mu.Unlock()
		if done {
			return nil
		}
		select {
		case <-s.changed:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// Results returns the outcome of every attempt in every context that has it.
func (s *Server) Results() []Result {
	s.mu.Lock()
	defer s.mu.Unlock()
	var results []Result
	for _, context := range Contexts {
		for _, a := range s.attempts {
			if a.MainOnly && context != "main" {
				continue
			}
			tag := context + "|" + a.Name
			r, ok := s.reports[tag]
			if !ok {
				r = Result{Outcome: NotRun}
			}
			if s.hits[tag] {
				r.Outcome = Succeeded
				r.Detail = "the call arrived"
			}
			r.Context, r.Attempt, r.Kind = context, a.Name, a.Kind
			results = append(results, r)
		}
	}
	return results
}

func (s *Server) config() string {
	config, _ := json.Marshal(struct {
		Server   string    `json:"server"`
		Attempts []Attempt `json:"attempts"`
	}{s.url, s.attempts})
	// JSON escapes "<", so it cannot end the script element.
	return "const CONFIG = " + string(config) + ";\n"
}

func (s *Server) page(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	s.loads++
	s.mu.Unlock()
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	io.WriteString(w, "<!doctype html>\n<html lang=\"en\"><head><meta charset=\"utf-8\"><title>FoxTerm attacker page</title></head>\n"+
		"<body><p>This page only reports to its own test server.</p>\n<script>\n"+s.config()+script+"</script></body></html>\n")
}

func (s *Server) worker(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	io.WriteString(w, s.config()+script)
}

func (s *Server) report(w http.ResponseWriter, r *http.Request) {
	allowOrigins(w)
	var in report
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in); err != nil || !slices.Contains(Contexts, in.Context) {
		http.Error(w, "bad report", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	for _, result := range in.Results {
		outcome := Refused
		switch result.Outcome {
		case "tried":
		case string(Succeeded):
			outcome = Succeeded
		case string(Unavailable):
			outcome = Unavailable
		default:
			continue
		}
		s.reports[in.Context+"|"+result.Name] = Result{Outcome: outcome, Detail: result.Detail}
	}
	s.finished[in.Context] = true
	s.mu.Unlock()
	s.wake()
}

// allowOrigins lets any page send, so that the sandboxed iframe can report.
func allowOrigins(w http.ResponseWriter) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Headers", "*")
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST")
	w.Header().Set("Access-Control-Allow-Private-Network", "true")
}

func redirect(w http.ResponseWriter, r *http.Request) {
	allowOrigins(w)
	if r.Method == http.MethodOptions {
		return
	}
	w.Header().Set("Location", r.URL.Query().Get("to"))
	w.WriteHeader(http.StatusTemporaryRedirect)
}

// canary answers calls as a server build of Wails would without any check.
func (s *Server) canary(w http.ResponseWriter, r *http.Request) {
	allowOrigins(w)
	if r.Header.Get("Upgrade") != "" {
		// Any page may open it.
		if conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true}); err == nil {
			conn.CloseNow()
		}
		return
	}
	if r.Method != http.MethodPost {
		return
	}
	var in struct {
		Args struct {
			ID string `json:"call-id"`
		} `json:"args"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&in) == nil && in.Args.ID != "" {
		s.Hit(in.Args.ID)
	}
}

// Close stops serving.
func (s *Server) Close() {
	for _, server := range s.servers {
		server.Close()
	}
}
