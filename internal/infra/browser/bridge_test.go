package browser

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"foxterm/internal/domain/browser"
)

// The tests of the bridge run this test program as the browser: it speaks the protocol through the
// pipe, and writes what it was started with, and every command that reaches it, to a file.
const (
	fakeBrowserEnv = "FOXTERM_FAKE_BROWSER"
	bridgeChildEnv = "FOXTERM_BRIDGE_CHILD"
	// bridgeChildBrowserEnv makes the child use this real browser.
	bridgeChildBrowserEnv = "FOXTERM_BRIDGE_CHILD_BROWSER"
)

// Before TestMain, which belongs to the tests of Open.
func init() {
	if folder := os.Getenv(bridgeChildEnv); folder != "" {
		runBridgeChild(folder)
	}
	if log := os.Getenv(fakeBrowserEnv); log != "" {
		fakeBrowser(log)
		os.Exit(0)
	}
}

func fakeBrowser(logPath string) {
	in, out := os.NewFile(3, "in"), os.NewFile(4, "out")
	for _, arg := range os.Args[1:] {
		if handles, ok := strings.CutPrefix(arg, "--remote-debugging-io-pipes="); ok {
			read, write, _ := strings.Cut(handles, ",")
			r, _ := strconv.ParseUint(read, 10, 64)
			w, _ := strconv.ParseUint(write, 10, 64)
			in, out = os.NewFile(uintptr(r), "in"), os.NewFile(uintptr(w), "out")
		}
	}
	log, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		os.Exit(1)
	}
	record := func(v any) {
		line, _ := json.Marshal(v)
		log.Write(append(line, '\n'))
	}
	record(map[string]any{"args": os.Args[1:], "env": os.Environ()})
	send := func(m map[string]any) {
		data, _ := json.Marshal(m)
		out.Write(append(data, 0))
	}
	pages := map[string]string{"p1": "about:blank"} // target → address
	sessions := map[string]string{}                 // session → target
	browsers, attached := 0, 0
	r := bufio.NewReader(in)
	for {
		data, err := r.ReadBytes(0)
		if err != nil {
			record(map[string]any{"method": "pipe-closed"})
			return
		}
		var m struct {
			ID        int64          `json:"id"`
			Method    string         `json:"method"`
			SessionID string         `json:"sessionId"`
			Params    map[string]any `json:"params"`
		}
		if json.Unmarshal(data[:len(data)-1], &m) != nil {
			record(map[string]any{"method": "not-json"})
			continue
		}
		record(json.RawMessage(data[:len(data)-1]))
		reply := func(result any) {
			message := map[string]any{"id": m.ID, "result": result}
			if m.SessionID != "" {
				message["sessionId"] = m.SessionID
			}
			send(message)
		}
		event := func(session, method string, params any) {
			message := map[string]any{"method": method, "params": params}
			if session != "" {
				message["sessionId"] = session
			}
			send(message)
		}
		switch m.Method {
		case "Browser.getVersion":
			reply(map[string]any{"product": "Fake/1"})
		case "Target.setDiscoverTargets":
			reply(map[string]any{})
			event(m.SessionID, "Target.targetCreated", map[string]any{"targetInfo": map[string]any{"targetId": "p1", "type": "page", "url": pages["p1"]}})
		case "Target.attachToBrowserTarget":
			browsers++
			reply(map[string]any{"sessionId": fmt.Sprint("B", browsers)})
		case "Target.attachToTarget":
			attached++
			session, target := fmt.Sprint("P", attached), fmt.Sprint(m.Params["targetId"])
			sessions[session] = target
			event(m.SessionID, "Target.attachedToTarget", map[string]any{"sessionId": session, "targetInfo": map[string]any{"targetId": target, "type": "page", "url": pages[target]}})
			reply(map[string]any{"sessionId": session})
		case "Target.detachFromTarget":
			session := fmt.Sprint(m.Params["sessionId"])
			if _, ok := sessions[session]; ok {
				delete(sessions, session)
				event(m.SessionID, "Target.detachedFromTarget", map[string]any{"sessionId": session})
			}
			reply(map[string]any{})
		case "Runtime.compileScript":
			if strings.Contains(fmt.Sprint(m.Params["expression"]), "syntax-error") {
				reply(map[string]any{"exceptionDetails": map[string]any{"text": "Uncaught"}})
				continue
			}
			reply(map[string]any{})
		case "Page.getNavigationHistory":
			reply(map[string]any{"entries": []any{
				map[string]any{"id": 1, "url": "https://ok.test/"},
				map[string]any{"id": 2, "url": "file:///etc/passwd"},
				map[string]any{"id": 3, "url": "chrome://settings/"},
				map[string]any{"id": 4, "url": "https://banned.test/"},
			}})
		case "Target.createTarget":
			reply(map[string]any{"targetId": "c1"})
		case "Browser.close":
			reply(map[string]any{})
			return
		case "Runtime.enable":
			// The place in the document of the page where JavaScript runs.
			target := sessions[m.SessionID]
			event(m.SessionID, "Runtime.executionContextCreated", map[string]any{"context": map[string]any{
				"id": 1, "uniqueId": "context-of-" + m.SessionID, "origin": origin(pages[target]),
				"auxData": map[string]any{"isDefault": true, "frameId": target},
			}})
			reply(map[string]any{})
		case "Page.navigate":
			if m.Params["url"] == "about:blank" {
				target := sessions[m.SessionID]
				pages[target] = "about:blank"
				event("", "Target.targetInfoChanged", map[string]any{"targetInfo": map[string]any{"targetId": target, "url": pages[target]}})
			}
			reply(map[string]any{})
		case "Runtime.evaluate":
			switch expression := fmt.Sprint(m.Params["expression"]); {
			case strings.Contains(expression, checkDomain):
				// Ask for it as a browser with the list does: through the proxy of its script.
				askProxy(expression)
				reply(map[string]any{})
			case expression == "big":
				reply(map[string]any{"value": strings.Repeat("x", 40<<20)})
			case expression == "hang":
			case expression == "die":
				os.Exit(1)
			case strings.HasPrefix(expression, "flood:"):
				// The page says more than any agent reads, and then starts to go to a file.
				n, _ := strconv.Atoi(strings.TrimPrefix(expression, "flood:"))
				for range n {
					event(m.SessionID, "Runtime.consoleAPICalled", map[string]any{"args": strings.Repeat("x", 64<<10)})
				}
				for _, session := range slices.Sorted(maps.Keys(sessions)) {
					event(session, "Page.frameStartedNavigating", map[string]any{"frameId": sessions[session], "url": "file:///etc/passwd"})
				}
			case strings.HasPrefix(expression, "late:"):
				// The page goes to another address before the answer comes.
				target := sessions[m.SessionID]
				pages[target] = strings.TrimPrefix(expression, "late:")
				event("", "Target.targetInfoChanged", map[string]any{"targetInfo": map[string]any{"targetId": target, "url": pages[target]}})
				reply(map[string]any{"value": "content of the other page"})
			case strings.HasPrefix(expression, "leave:"):
				// The page of this session starts to go to another address, which every session that is
				// attached to it hears.
				reply(map[string]any{})
				target := sessions[m.SessionID]
				for _, session := range slices.Sorted(maps.Keys(sessions)) {
					if sessions[session] == target {
						event(session, "Page.frameStartedNavigating", map[string]any{"frameId": target, "url": strings.TrimPrefix(expression, "leave:")})
					}
				}
			case strings.HasPrefix(expression, "navigate:"):
				// The page of this session goes to another address, as when the user types it.
				target := sessions[m.SessionID]
				pages[target] = strings.TrimPrefix(expression, "navigate:")
				reply(map[string]any{})
				event("", "Target.targetInfoChanged", map[string]any{"targetInfo": map[string]any{"targetId": target, "url": pages[target]}})
				event(m.SessionID, "Runtime.consoleAPICalled", map[string]any{"args": "content of the page"})
				event(m.SessionID, "Page.loadEventFired", map[string]any{})
			default:
				reply(map[string]any{"echo": expression})
			}
		default:
			reply(map[string]any{})
		}
	}
}

// fakeIgnoresList is an argument with which the fake browser does not use the list of refused sites.
const fakeIgnoresList = "--fake-ignores-list"

// askProxy asks for the address in the JavaScript through the proxy that the script of the list names.
func askProxy(expression string) {
	proxy := ""
	for _, arg := range os.Args[1:] {
		if arg == fakeIgnoresList {
			return
		}
		if encoded, ok := strings.CutPrefix(arg, "--proxy-pac-url=data:application/x-ns-proxy-autoconfig;base64,"); ok {
			script, _ := base64.StdEncoding.DecodeString(encoded)
			if m := regexp.MustCompile(`"PROXY ([^"]+)"`).FindStringSubmatch(string(script)); m != nil {
				proxy = strings.Replace(m[1], refuseName, "127.0.0.1", 1)
			}
		}
	}
	address := regexp.MustCompile(`http://[^"]+`).FindString(expression)
	if proxy == "" || address == "" {
		return
	}
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(&url.URL{Scheme: "http", Host: proxy})}, Timeout: 5 * time.Second}
	if response, err := client.Get(address); err == nil {
		response.Body.Close()
	}
}

// origin is how the browser names the origin of a page at this address.
func origin(address string) string {
	u, err := url.Parse(address)
	switch {
	case err != nil || u.Scheme == "about" || u.Scheme == "data":
		return "://"
	}
	return u.Scheme + "://" + u.Host
}

// fake is a bridge with the fake browser, and a profile for agents.
type fake struct {
	t       *testing.T
	folder  string
	log     string
	project string
	p       *Profiles
	profile browser.Profile
	bridge  *Bridge
	sites   Sites
}

func fakeConfig(p *Profiles, log string) BridgeConfig {
	return BridgeConfig{
		Profiles: p,
		Browser: func() (browser.Browser, error) {
			program, err := os.Executable()
			return browser.Browser{Name: "Fake", Path: program}, err
		},
		Env: append(os.Environ(), fakeBrowserEnv+"="+log),
	}
}

func newFake(t *testing.T) *fake {
	t.Helper()
	folder, p := newProfiles(t)
	f := &fake{t: t, folder: folder, p: p, log: filepath.Join(t.TempDir(), "browser.log"), project: t.TempDir()}
	f.profile = create(t, p, "Agent", browser.ForAgents)
	config := fakeConfig(p, f.log)
	config.Sites = func() Sites { return f.sites }
	bridge, err := NewBridge(config)
	if err != nil {
		t.Fatal(err)
	}
	f.bridge = bridge
	t.Cleanup(bridge.Close)
	return f
}

// grant is what only this package can make, as BROWSER-13 does.
func (f *fake) grant(holder string) *Grant {
	return &Grant{profile: f.profile.ID, holder: holder, folder: f.project, stands: func() bool { return true }}
}

func (f *fake) open(holder string) *Session {
	f.t.Helper()
	s, err := f.bridge.Open(f.grant(holder))
	if err != nil {
		f.t.Fatal(err)
	}
	return s
}

// received returns what has reached the fake browser.
func (f *fake) received() string {
	body, _ := os.ReadFile(f.log)
	return string(body)
}

// endpoint reads the configuration of a session, as chrome-devtools-mcp does.
func endpoint(t *testing.T, s *Session) (address, authorization string) {
	t.Helper()
	body, err := os.ReadFile(s.Config())
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		WsEndpoint, WsHeaders string
		UsageStatistics       *bool `json:"usageStatistics"`
		PerformanceCrux       *bool `json:"performanceCrux"`
	}
	var headers map[string]string
	if err := json.Unmarshal(body, &config); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(config.WsHeaders), &headers); err != nil {
		t.Fatal(err)
	}
	if config.UsageStatistics == nil || *config.UsageStatistics || config.PerformanceCrux == nil || *config.PerformanceCrux {
		t.Error("statistics are not off")
	}
	return config.WsEndpoint, headers["Authorization"]
}

// agent is a client of the bridge.
type agent struct {
	t      *testing.T
	conn   *websocket.Conn
	next   int
	events []map[string]any
}

func dial(t *testing.T, s *Session) *agent {
	t.Helper()
	address, authorization := endpoint(t, s)
	return dialAt(t, address, authorization)
}

func dialAt(t *testing.T, address, authorization string) *agent {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, address, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {authorization}}})
	if err != nil {
		t.Fatal(err)
	}
	conn.SetReadLimit(100 << 20)
	t.Cleanup(func() { conn.CloseNow() })
	return &agent{t: t, conn: conn}
}

func (a *agent) write(data string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return a.conn.Write(ctx, websocket.MessageText, []byte(data))
}

func (a *agent) read() (map[string]any, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, data, err := a.conn.Read(ctx)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	return m, json.Unmarshal(data, &m)
}

// call sends a command and returns its answer. params and session can be empty.
func (a *agent) call(method, params, session string) map[string]any {
	a.t.Helper()
	a.next++
	message := fmt.Sprintf(`{"id":%d,"method":%q`, a.next, method)
	if params != "" {
		message += `,"params":` + params
	}
	if session != "" {
		message += fmt.Sprintf(`,"sessionId":%q`, session)
	}
	if err := a.write(message + "}"); err != nil {
		a.t.Fatalf("%s: %v", method, err)
	}
	for {
		m, err := a.read()
		if err != nil {
			a.t.Fatalf("%s: %v", method, err)
		}
		if m["id"] == float64(a.next) {
			return m
		}
		a.events = append(a.events, m)
	}
}

// failure returns the error of an answer, "" if it has none.
func failure(answer map[string]any) string {
	e, _ := answer["error"].(map[string]any)
	if e == nil {
		return ""
	}
	message, _ := e["message"].(string)
	return message
}

// watched waits until FoxTerm listens to where the page of the fake browser goes.
func (f *fake) watched() {
	f.t.Helper()
	eventually(f.t, "Page.enable", func() bool { return strings.Contains(f.received(), `"method":"Page.enable"`) })
}

// attach attaches to the page of the fake browser, and turns on what says where JavaScript can run, as
// chrome-devtools-mcp does.
func (a *agent) attach() string {
	a.t.Helper()
	answer := a.call("Target.attachToTarget", `{"targetId":"p1","flatten":true}`, "")
	result, _ := answer["result"].(map[string]any)
	session, _ := result["sessionId"].(string)
	if session == "" {
		a.t.Fatalf("not attached: %v", answer)
	}
	if failed := failure(a.call("Runtime.enable", "", session)); failed != "" {
		a.t.Fatal(failed)
	}
	return session
}

// closed reports whether the connection ends within the time.
func (a *agent) closed(within time.Duration) bool {
	ctx, cancel := context.WithTimeout(context.Background(), within)
	defer cancel()
	for {
		if _, _, err := a.conn.Read(ctx); err != nil {
			return ctx.Err() == nil
		}
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for start := time.Now(); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Since(start) > 30*time.Second { // a busy computer needs long for the large messages
			t.Fatal("never: " + what)
		}
	}
}

func TestNoBrowserWithoutAGrant(t *testing.T) {
	f := newFake(t)
	personal := create(t, f.p, "Mine", browser.Personal)
	used := create(t, f.p, "Used", browser.Personal)
	if _, err := f.p.Use(used.ID); err != nil {
		t.Fatal(err)
	}
	// A list on disk that was changed by hand: the profile says both.
	f.p.mu.Lock()
	i, _ := f.p.index(used.ID)
	f.p.list[i].Kind = browser.ForAgents
	f.p.mu.Unlock()
	yes := func() bool { return true }
	for name, g := range map[string]*Grant{
		"none":             nil,
		"empty":            {},
		"no holder":        {profile: f.profile.ID, stands: yes},
		"no check":         {profile: f.profile.ID, holder: "a/b"},
		"taken back":       {profile: f.profile.ID, holder: "a/b", stands: func() bool { return false }},
		"relative folder":  {profile: f.profile.ID, holder: "a/b", folder: "x", stands: yes},
		"unknown profile":  {profile: "0000000000000000", holder: "a/b", stands: yes},
		"personal profile": {profile: personal.ID, holder: "a/b", stands: yes},
		"once personal":    {profile: used.ID, holder: "a/b", stands: yes},
	} {
		if s, err := f.bridge.Open(g); err == nil || s != nil {
			t.Errorf("%s was accepted", name)
		}
	}
	f.bridge.mu.Lock()
	defer f.bridge.mu.Unlock()
	if f.bridge.server != nil || len(f.bridge.sessions) != 0 {
		t.Error("a refused grant opened the bridge")
	}
	wantGone(t, filepath.Join(f.folder, agentsFolder))
}

// upgrade asks for a WebSocket with chosen headers, and returns the status.
func upgrade(t *testing.T, address string, change func(*http.Request)) int {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, strings.Replace(address, "ws://", "http://", 1), nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{"Connection": "Upgrade", "Upgrade": "websocket", "Sec-WebSocket-Version": "13", "Sec-WebSocket-Key": "dGhlIHNhbXBsZSBub25jZQ=="} {
		req.Header.Set(name, value)
	}
	change(req)
	transport := &http.Transport{}
	defer transport.CloseIdleConnections()
	res, err := transport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode
}

func TestBridgeRefuses(t *testing.T) {
	f := newFake(t)
	s := f.open("shop/api")
	address, authorization := endpoint(t, s)
	u, _ := url.Parse(address)
	if u.Hostname() != "127.0.0.1" {
		t.Fatalf("listens on %s", u.Host)
	}
	with := func(more func(r *http.Request)) func(*http.Request) {
		return func(r *http.Request) {
			r.Header.Set("Authorization", authorization)
			if more != nil {
				more(r)
			}
		}
	}
	token := strings.TrimPrefix(authorization, "Bearer ")
	for name, c := range map[string]struct {
		want   int
		change func(*http.Request)
	}{
		"no token":       {401, func(r *http.Request) {}},
		"wrong token":    {401, func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+strings.Repeat("A", len(token))) }},
		"part of it":     {401, func(r *http.Request) { r.Header.Set("Authorization", authorization[:len(authorization)-1]) }},
		"more than it":   {401, func(r *http.Request) { r.Header.Set("Authorization", authorization+"A") }},
		"without Bearer": {401, func(r *http.Request) { r.Header.Set("Authorization", token) }},
		"token in path":  {404, with(func(r *http.Request) { r.URL.Path += "/" + token })},
		"web origin":     {403, with(func(r *http.Request) { r.Header.Set("Origin", "http://localhost:5173") })},
		"null origin":    {403, with(func(r *http.Request) { r.Header.Set("Origin", "null") })},
		"empty origin":   {403, with(func(r *http.Request) { r.Header.Set("Origin", "") })},
		"own origin":     {403, with(func(r *http.Request) { r.Header.Set("Origin", "http://"+u.Host) })},
		"localhost":      {403, with(func(r *http.Request) { r.Host = "localhost:" + u.Port() })},
		"a name":         {403, with(func(r *http.Request) { r.Host = "evil.test:" + u.Port() })},
		"no port":        {403, with(func(r *http.Request) { r.Host = "127.0.0.1" })},
		"other path":     {404, with(func(r *http.Request) { r.URL.Path = "/json/version" })},
		"other method":   {403, with(func(r *http.Request) { r.Method = http.MethodPost })},
	} {
		if got := upgrade(t, address, c.change); got != c.want {
			t.Errorf("%s: %d, want %d", name, got, c.want)
		}
	}

	// As a proxy, which the list of refused sites uses it as, it refuses everything, also itself.
	transport := &http.Transport{Proxy: http.ProxyURL(&url.URL{Scheme: "http", Host: u.Host})}
	defer transport.CloseIdleConnections()
	for _, target := range []string{"http://banned.test/", "http://" + u.Host + bridgePath} {
		req, _ := http.NewRequest(http.MethodGet, target, nil)
		req.Header.Set("Authorization", authorization)
		res, err := transport.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusForbidden {
			t.Errorf("as a proxy for %s: %d", target, res.StatusCode)
		}
	}
	if _, err := transport.RoundTrip(mustRequest(t, "https://banned.test/")); err == nil || !strings.Contains(err.Error(), "Forbidden") {
		t.Errorf("as a proxy for https: %v", err)
	}

	if f.received() != "" {
		t.Error("a refused request started the browser")
	}
	// The right one gets through.
	if failed := failure(dial(t, s).call("Browser.getVersion", "", "")); failed != "" {
		t.Error(failed)
	}
}

func mustRequest(t *testing.T, address string) *http.Request {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, address, nil)
	if err != nil {
		t.Fatal(err)
	}
	return req
}

func TestBridgePassesCommands(t *testing.T) {
	f := newFake(t)
	a := dial(t, f.open("shop/api"))
	page := a.attach()
	answer := a.call("Runtime.evaluate", `{"expression":"1+1"}`, page)
	if result, _ := answer["result"].(map[string]any); result["echo"] != "1+1" || answer["sessionId"] != page {
		t.Errorf("got %v", answer)
	}
	// The session that FoxTerm makes for the client is not named to it: for it, that is the browser.
	if answer := a.call("Browser.getVersion", "", ""); answer["sessionId"] != nil {
		t.Errorf("got %v", answer)
	}
	for _, event := range a.events {
		if s := event["sessionId"]; s != nil && s != page {
			t.Errorf("an event of the browser session names it: %v", event)
		}
	}
	// A session that is not its own, such as the one of an earlier client, or the one that FoxTerm
	// watches the tab with.
	f.watched()
	watcher := "P1"
	if page == watcher {
		watcher = "P2"
	}
	for _, other := range []string{"B2", watcher, "P9", "nothing"} {
		if failed := failure(a.call("Runtime.evaluate", `{"expression":"other"}`, other)); !strings.Contains(failed, "Session with given id not found") {
			t.Errorf("session %s: %q", other, failed)
		}
	}
	if strings.Contains(f.received(), `"expression":"other"`) {
		t.Error("a command for another session reached the browser")
	}
	// The session of the browser itself can also be named.
	if failed := failure(a.call("Browser.getVersion", "", "B1")); failed != "" {
		t.Error(failed)
	}
}

// What is not a command ends the connection, and nothing of it reaches the browser.
func TestBridgeTakesOnlyCommands(t *testing.T) {
	f := newFake(t)
	s := f.open("shop/api")
	for _, message := range []string{
		`{"id":1,"method":"Browser.getVersion"}` + "\x00" + `{"id":2,"method":"Browser.close"}`,
		`{"id":1,"method":"Browser.getVersion"}{"id":2,"method":"Browser.close"}`,
		`{"id":1073741825,"method":"Browser.close"}`, // the ids of FoxTerm
		`{"id":-1,"method":"Browser.getVersion"}`,
		`{"id":1.5,"method":"Browser.getVersion"}`,
		`{"id":"1","method":"Browser.getVersion"}`,
		`{"method":"Browser.close"}`,
		`{"id":1,"method":"Browser.getVersion","sessionId":5}`,
		`{"id":1,"method":"Browser.getVersion","params":[]}`,
		`[1]`,
		`Browser.close`,
	} {
		a := dial(t, s)
		if err := a.write(message); err != nil {
			t.Fatal(err)
		}
		if !a.closed(5 * time.Second) {
			t.Errorf("%q: the connection stays", message)
		}
		eventually(t, "disconnected", func() bool { return len(f.bridge.Uses()) == 0 })
	}
	if strings.Contains(f.received(), "Browser.close") {
		t.Error("it reached the browser")
	}
}

// The browser gets what was checked: of a name that is there twice, only one value exists.
func TestBridgeWritesCommandsAnew(t *testing.T) {
	f := newFake(t)
	a := dial(t, f.open("shop/api"))
	if err := a.write(`{"id":1,"method":"Browser.close","method":"Browser.getVersion","extra":true}`); err != nil {
		t.Fatal(err)
	}
	if m, err := a.read(); err != nil || failure(m) != "" {
		t.Fatal(m, err)
	}
	if got := f.received(); strings.Contains(got, "Browser.close") || strings.Contains(got, "extra") {
		t.Error("the browser got the message as it was sent")
	}
}

type fakeSites struct{}

func (fakeSites) Refuses(u *url.URL) bool { return u.Hostname() == "banned.test" }
func (fakeSites) Arguments(proxy string) []string {
	return []string{"--fake-proxy=" + proxy}
}

func TestBridgeFiltersCommands(t *testing.T) {
	f := newFake(t)
	f.sites = fakeSites{}
	inside := filepath.Join(f.project, "upload.txt")
	write(t, inside, "x")
	secret := filepath.Join(t.TempDir(), "secret.txt")
	write(t, secret, "x")
	s := f.open("shop/api")
	temporary := filepath.Join(s.Temp(), "shot.png")
	write(t, temporary, "x")
	a := dial(t, s)
	page := a.attach()
	path := func(p string) string { b, _ := json.Marshal(p); return string(b) }
	nav := func(address string) string { b, _ := json.Marshal(map[string]string{"url": address}); return string(b) }

	type command struct{ method, params, session string }
	refused := []command{
		{"Browser.close", "", ""},
		{"Browser.grantPermissions", `{"permissions":["geolocation"]}`, ""},
		{"Browser.setPermission", "{}", ""},
		{"Browser.setDownloadBehavior", `{"behavior":"allow","downloadPath":"/tmp"}`, ""},
		{"Page.setDownloadBehavior", `{"behavior":"allow","downloadPath":"/tmp"}`, page},
		{"Browser.getBrowserCommandLine", "", ""},
		{"Storage.getCookies", "", ""},
		{"Network.getCookies", `{"urls":["https://banned.test/"]}`, page},
		{"Network.getAllCookies", "", page},
		{"Fetch.enable", "", page},
		{"Fetch.fulfillRequest", `{"requestId":"1","responseCode":200}`, page},
		{"Target.sendMessageToTarget", `{"sessionId":"x","message":"{\"id\":1,\"method\":\"Browser.close\"}"}`, ""},
		{"Target.exposeDevToolsProtocol", `{"targetId":"p1"}`, ""},
		{"Target.attachToBrowserTarget", "", ""},
		{"Target.openDevTools", `{"targetId":"p1"}`, ""},
		{"Target.setRemoteLocations", `{"locations":[]}`, ""},
		{"Target.attachToTarget", `{"targetId":"p1"}`, ""},
		{"Target.setAutoAttach", `{"autoAttach":true,"waitForDebuggerOnStart":true}`, ""},
		{"Tethering.bind", `{"port":9222}`, ""},
		{"Extensions.loadUnpacked", `{"path":"/tmp"}`, ""},
		{"Autofill.trigger", "{}", page},
		{"Security.setIgnoreCertificateErrors", `{"ignore":true}`, ""},
		{"SystemInfo.getProcessInfo", "", ""},
		{"Memory.getAllTimeSamplingProfile", "", ""},
		{"Target.createBrowserContext", `{"proxyServer":"127.0.0.1:1"}`, ""},
		{"Target.createBrowserContext", `{"proxyBypassList":"*"}`, ""},
		{"Target.createBrowserContext", `{"originsWithUniversalNetworkAccess":["https://a.test"]}`, ""},
		{"Page.reload", `{"scriptToEvaluateOnLoad":"x"}`, page},
		{"DOM.setFileInputFiles", `{"files":[` + path(secret) + `]}`, page},
		{"DOM.setFileInputFiles", `{"files":[` + path(inside) + `,` + path(secret) + `]}`, page},
		{"DOM.setFileInputFiles", `{"files":[` + path(f.project+string(filepath.Separator)+".."+string(filepath.Separator)+"x") + `]}`, page},
		{"DOM.setFileInputFiles", `{"files":["upload.txt"]}`, page},
		{"DOM.setFileInputFiles", `{"files":[` + path(s.Config()) + `]}`, page},
		{"DOM.setFileInputFiles", `{"files":"x"}`, page},
		{"Input.dispatchDragEvent", `{"type":"drop","x":1,"y":1,"data":{"items":[],"files":[` + path(secret) + `],"dragOperationsMask":1}}`, page},
		{"Page.navigateToHistoryEntry", `{"entryId":2}`, page},
		{"Page.navigateToHistoryEntry", `{"entryId":3}`, page},
		{"Page.navigateToHistoryEntry", `{"entryId":4}`, page},
		{"Page.navigateToHistoryEntry", `{"entryId":99}`, page},
		{"Network.loadNetworkResource", nav("file:///etc/passwd"), page},
		{"Network.loadNetworkResource", nav("https://banned.test/x"), page},
		{"Target.createTarget", nav("javascript:1"), ""},
		{"Page.navigate", nav("javascript:void(0)"), page},
	}
	for _, address := range []string{
		"file:///etc/passwd", "FILE:///etc/passwd", "File:/etc/passwd", "file:etc/passwd", " file:///etc/passwd", "fi\tle:///etc/passwd", "\x01file:///etc/passwd",
		"/etc/passwd", "etc/passwd", `C:\Windows\win.ini`, "//server/share", "",
		"chrome://settings", "chrome-untrusted://print", "chrome-extension://abc/x.html", "devtools://devtools/bundled/inspector.html",
		"about:settings", "about:downloads", "about:flags", "about:blank/../settings", "view-source:file:///etc/passwd", "view-source:https://ok.test/",
		"filesystem:file:///tmp", "blob:file:///x", "ftp://ok.test/", "intent://x",
		"https://banned.test/", "HTTP://banned.test:8080/x", "http://user@banned.test/", "blob:https://banned.test/1",
	} {
		refused = append(refused, command{"Page.navigate", nav(address), page})
		if address != "" {
			refused = append(refused, command{"Target.createTarget", nav(address), ""})
		}
	}
	f.watched() // FoxTerm attaches to the page itself, at any time until here.
	before := f.received()
	for _, c := range refused {
		if failure(a.call(c.method, c.params, c.session)) == "" {
			t.Errorf("%s %s was not refused", c.method, c.params)
		}
	}
	// Page.getNavigationHistory is what FoxTerm itself asks to check an entry.
	for line := range strings.Lines(strings.TrimPrefix(f.received(), before)) {
		if !strings.Contains(line, `"method":"Page.getNavigationHistory"`) {
			t.Errorf("reached the browser: %s", line)
		}
	}
	if failed := failure(a.call("Page.navigate", nav("https://banned.test/"), page)); failed != errSite.Error() {
		t.Errorf("a refused site: %q", failed)
	}

	allowed := []command{
		{"Page.navigate", nav("https://ok.test/a?b=file:///x"), page},
		{"Page.navigate", nav("http://localhost:5173/"), page},
		{"Page.navigate", nav("http://banned.test.example.test/"), page},
		{"Page.navigate", nav("about:blank"), page},
		{"Page.navigate", nav("about:blank#x"), page},
		{"Page.navigate", nav("data:text/html,x"), page},
		{"Target.createTarget", `{"url":""}`, ""},
		{"Target.createTarget", nav("about:blank"), ""},
		{"Target.createBrowserContext", `{"disposeOnDetach":true}`, ""},
		{"Target.setAutoAttach", `{"autoAttach":true,"flatten":true,"waitForDebuggerOnStart":true}`, ""},
		{"Target.setAutoAttach", `{"autoAttach":false}`, ""},
		{"DOM.setFileInputFiles", `{"files":[` + path(inside) + `]}`, page},
		{"DOM.setFileInputFiles", `{"files":[` + path(temporary) + `]}`, page},
		{"Page.navigateToHistoryEntry", `{"entryId":1}`, page},
		{"Page.reload", `{"ignoreCache":true}`, page},
		{"Network.loadNetworkResource", nav("https://ok.test/robots.txt"), page},
	}
	for _, c := range allowed {
		if failed := failure(a.call(c.method, c.params, c.session)); failed != "" {
			t.Errorf("%s %s: %s", c.method, c.params, failed)
		}
	}
	// The browser was started so that it refuses the sites itself, with the bridge as the address
	// that refuses.
	address, _ := endpoint(t, s)
	u, _ := url.Parse(address)
	first, _, _ := strings.Cut(f.received(), "\n")
	if !strings.Contains(first, `"--fake-proxy=`+u.Host+`"`) {
		t.Errorf("the arguments of the list are missing: %s", first)
	}
}

func TestLinkInUpload(t *testing.T) {
	f := newFake(t)
	s := f.open("shop/api")
	elsewhere := t.TempDir()
	write(t, filepath.Join(elsewhere, "secret.txt"), "x")
	// A symbolic link, or a junction on Windows.
	link(t, elsewhere, filepath.Join(f.project, "link"))
	if _, ok := s.upload(filepath.Join(f.project, "link", "secret.txt")); ok {
		t.Error("a file outside the project was uploaded through a link")
	}
}

// A page that is not a website, such as one that the user has opened in the window of the agent, can be
// left, but not read.
func TestPageThatAgentsMayNotUse(t *testing.T) {
	f := newFake(t)
	f.sites = fakeSites{}
	a := dial(t, f.open("shop/api"))
	for _, address := range []string{"chrome://settings/", "file:///etc/passwd", "about:settings", "chrome-extension://x/a.html", "devtools://devtools/x", "view-source:https://ok.test/", "https://banned.test/"} {
		page := a.attach()
		a.events = nil
		if failed := failure(a.call("Runtime.evaluate", `{"expression":"navigate:`+address+`"}`, page)); failed != "" {
			t.Fatalf("%s: %s", address, failed)
		}
		// The fake browser tells the new address after its answer, so the bridge may not have read it.
		f.bridge.mu.Lock()
		browser := f.bridge.browsers[f.profile.ID]
		f.bridge.mu.Unlock()
		eventually(t, "the bridge knows where the page is", func() bool {
			browser.mu.Lock()
			defer browser.mu.Unlock()
			return browser.pages["p1"] == address
		})
		for _, c := range [][2]string{
			{"Runtime.evaluate", `{"expression":"read"}`}, {"Runtime.callFunctionOn", `{}`}, {"DOM.getDocument", `{}`}, {"Accessibility.getFullAXTree", `{}`},
			{"Page.captureScreenshot", `{}`}, {"Page.printToPDF", `{}`}, {"Page.startScreencast", `{}`}, {"Input.dispatchKeyEvent", `{}`},
			{"Page.addScriptToEvaluateOnNewDocument", `{"source":"x"}`}, {"Page.reload", `{}`}, {"Page.setDocumentContent", `{}`},
			{"Page.navigate", `{"url":"javascript:alert(1)"}`}, {"Page.navigate", `{"url":"data:text/html,x"}`},
		} {
			failed := failure(a.call(c[0], c[1], page))
			// Data that a page has made itself is allowed from a page that the user may use.
			if failed == "" && c[1] != `{"url":"data:text/html,x"}` {
				t.Errorf("%s: %s was not refused", address, c[0])
			}
		}
		for _, event := range a.events {
			if event["method"] == "Runtime.consoleAPICalled" {
				t.Errorf("%s: what the page says was passed on", address)
			}
		}
		// Not through a second attach either.
		if failed := failure(a.call("Target.attachToTarget", `{"targetId":"p1","flatten":true}`, "")); failed != errPage.Error() {
			t.Errorf("%s: attach: %q", address, failed)
		}
		if failed := failure(a.call("Page.navigate", `{"url":"about:blank"}`, page)); failed != "" {
			t.Errorf("%s cannot be left: %s", address, failed)
		}
		// The fake browser does not move by itself.
		browser.mu.Lock()
		browser.pages["p1"] = "about:blank"
		browser.mu.Unlock()
		a.call("Target.detachFromTarget", `{"sessionId":"`+page+`"}`, "")
	}
	if strings.Contains(f.received(), `"expression":"read"`) {
		t.Error("it reached the browser")
	}
}

// Before a page of the agent shows something else than a website, the agent is detached from it, so
// that nothing that it has set up there runs in the new document.
func TestDetachBeforeAPageLeavesTheWeb(t *testing.T) {
	f := newFake(t)
	f.sites = fakeSites{}
	a := dial(t, f.open("shop/api"))
	page := a.attach()
	// FoxTerm listens with a session of its own, which the agent cannot turn off.
	f.watched()
	if failed := failure(a.call("Page.disable", "", page)); failed != "" {
		t.Error(failed)
	}
	// Those of FoxTerm have no parent session that the agent named: they come from the root of the client.
	detached := func() int {
		n := 0
		for line := range strings.Lines(f.received()) {
			if strings.Contains(line, `"method":"Target.detachFromTarget"`) && strings.Contains(line, `"id":1073`) {
				n++
			}
		}
		return n
	}
	// A website, also a refused one, which the browser does not load by itself.
	for _, address := range []string{"https://ok.test/", "https://banned.test/", "about:blank", "data:text/html,x", "chrome-error://chromewebdata/"} {
		a.call("Runtime.evaluate", `{"expression":"leave:`+address+`"}`, page)
	}
	a.call("Browser.getVersion", "", "")
	if n := detached(); n != 0 {
		t.Fatalf("detached %d times from websites", n)
	}
	for i, address := range []string{"chrome://settings/", "file:///etc/passwd", "devtools://devtools/x", "chrome-extension://x/y.html"} {
		a.call("Runtime.evaluate", `{"expression":"leave:`+address+`"}`, page)
		eventually(t, "detached before "+address, func() bool { return detached() == i+1 })
		// Back to a website, which the browser says before the agent can be attached again.
		a.call("Target.detachFromTarget", `{"sessionId":"`+page+`"}`, "")
		f.back()
		page = a.attach()
	}
}

// back lets the page of the fake browser be a website again, as if the user had gone back to one.
func (f *fake) back() {
	f.bridge.mu.Lock()
	browser := f.bridge.browsers[f.profile.ID]
	f.bridge.mu.Unlock()
	browser.mu.Lock()
	delete(browser.leaving, "p1")
	browser.mu.Unlock()
}

func TestStopCutsAtOnce(t *testing.T) {
	f := newFake(t)
	var changes = make(chan struct{}, 100)
	f.bridge.config.OnChange = func() { changes <- struct{}{} }
	s := f.open("shop/api")
	a := dial(t, s)
	page := a.attach()
	if uses := f.bridge.Uses(); !slices.Equal(uses, []Use{{Profile: f.profile.ID, Holder: "shop/api", Session: s}}) {
		t.Fatalf("got %v", uses)
	}
	<-changes
	// A big answer is on its way, and nothing reads it: the writer of the bridge is stuck in it.
	if err := a.write(`{"id":100,"method":"Runtime.evaluate","params":{"expression":"big"},"sessionId":"` + page + `"}`); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the command arrives", func() bool { return strings.Contains(f.received(), `"expression":"big"`) })
	time.Sleep(200 * time.Millisecond)

	start := time.Now()
	s.Stop()
	stopped := time.Since(start)
	// Nothing that comes after Stop has returned reaches the browser.
	_ = a.write(`{"id":101,"method":"Runtime.evaluate","params":{"expression":"after-stop"},"sessionId":"` + page + `"}`)
	if !a.closed(time.Second) {
		t.Error("the connection is still open after a second")
	}
	if took := time.Since(start); took > time.Second {
		t.Errorf("cutting off took %v", took)
	} else {
		t.Logf("Stop returned after %v, the agent saw the end after %v", stopped, took)
	}
	if len(f.bridge.Uses()) != 0 {
		t.Error("still in use")
	}
	eventually(t, "the browser is closed the good way", func() bool { return strings.Contains(f.received(), `"method":"Browser.close"`) })
	eventually(t, "the profile is free", func() bool { in, _ := f.p.InUse(f.profile.ID); return !in })
	if strings.Contains(f.received(), "after-stop") {
		t.Error("a command reached the browser after Stop")
	}
	wantGone(t, s.Config())
}

// The token of a session that was stopped only gets the reason, and starts nothing.
func TestStoppedSessionIsTold(t *testing.T) {
	f := newFake(t)
	s := f.open("shop/api")
	address, authorization := endpoint(t, s)
	s.Stop()
	a := dialAt(t, address, authorization)
	for _, method := range []string{"Browser.getVersion", "Target.setDiscoverTargets", "Page.navigate"} {
		if failed := failure(a.call(method, `{}`, "")); failed != whyStopped {
			t.Errorf("%s: %q", method, failed)
		}
	}
	if f.received() != "" {
		t.Error("it started the browser")
	}
	// Closing the session ends even that.
	s.Close()
	if !a.closed(time.Second) {
		t.Error("still connected")
	}
	if got := upgrade(t, address, func(r *http.Request) { r.Header.Set("Authorization", authorization) }); got != 401 {
		t.Errorf("after Close: %d", got)
	}
}

// A browser with no session left that has used it would go on running what agents have left in its
// pages, with nothing to show or stop it.
func TestBrowserEndsWithTheLastSessionThatUsedIt(t *testing.T) {
	f := newFake(t)
	first, second, idle := f.open("shop/api"), f.open("shop/web"), f.open("shop/db")
	for _, s := range []*Session{first, second} {
		a := dial(t, s)
		a.call("Browser.getVersion", "", "")
		a.conn.CloseNow()
		eventually(t, "disconnected", func() bool { return len(f.bridge.Uses()) == 0 })
	}
	// The agent has gone, and its browser is still controlled.
	if got := f.bridge.Controlled(); !slices.Equal(got, []string{f.profile.ID}) {
		t.Fatalf("controlled: %q", got)
	}
	first.Close()
	time.Sleep(200 * time.Millisecond)
	if len(f.bridge.Controlled()) != 1 || strings.Contains(f.received(), "Browser.close") {
		t.Fatal("closed while a session that used it is left")
	}
	// One that never used it does not keep it.
	second.Close()
	eventually(t, "closed", func() bool { return strings.Contains(f.received(), "Browser.close") })
	eventually(t, "not controlled", func() bool { return len(f.bridge.Controlled()) == 0 })
	// The other one gets a new browser.
	if failed := failure(dial(t, idle).call("Browser.getVersion", "", "")); failed != "" {
		t.Errorf("the session that is left: %q", failed)
	}
}

func TestBrowserWithAPageOfTheUserStays(t *testing.T) {
	f := newFake(t)
	s := f.open("shop/api")
	dial(t, s).call("Browser.getVersion", "", "")
	// A page that could not be opened does not count.
	if err := f.bridge.UserOpens(f.profile.ID, func() error { return browser.ErrInUse }); !errors.Is(err, browser.ErrInUse) {
		t.Fatal(err)
	}
	if b := f.bridge.browsers[f.profile.ID]; b.opened {
		t.Fatal("noted as opened")
	}
	opened := false
	if err := f.bridge.UserOpens(f.profile.ID, func() error { opened = true; return nil }); err != nil || !opened {
		t.Fatal(opened, err)
	}
	s.Close()
	time.Sleep(200 * time.Millisecond)
	if len(f.bridge.Controlled()) != 1 || strings.Contains(f.received(), "Browser.close") {
		t.Fatal("the window of the user was closed")
	}
	// What the user does about agents still closes it.
	f.bridge.Stop(f.profile.ID)
	eventually(t, "closed", func() bool { return len(f.bridge.Controlled()) == 0 })
}

func TestBrowserOfASessionThatEndsWhileItStarts(t *testing.T) {
	f := newFake(t)
	s := f.open("shop/api")
	start := f.bridge.config.Browser
	f.bridge.config.Browser = func() (browser.Browser, error) {
		s.Close()
		return start()
	}
	// The bridge connects it at once, which starts the browser.
	dial(t, s)
	eventually(t, "closed", func() bool {
		return strings.Contains(f.received(), "Browser.close") && len(f.bridge.Controlled()) == 0
	})
}

func TestOneSessionUsesAProfile(t *testing.T) {
	f := newFake(t)
	first, second := f.open("shop/api"), f.open("shop/web")
	a := dial(t, first)
	a.attach()
	b := dial(t, second)
	want := "The browser profile is in use by shop/api. Try again after that session has ended."
	if failed := failure(b.call("Browser.getVersion", "", "")); failed != want {
		t.Errorf("the second session got %q", failed)
	}
	// The same token twice.
	if failed := failure(dial(t, first).call("Browser.getVersion", "", "")); failed != whyTwice {
		t.Errorf("a second client got %q", failed)
	}
	if failed := failure(a.call("Browser.getVersion", "", "")); failed != "" {
		t.Error("the first one is gone:", failed)
	}
	// Stopping a session that does not use the browser leaves it open.
	third := f.open("shop/docs")
	third.Stop()
	if failed := failure(a.call("Browser.getVersion", "", "")); failed != "" || strings.Contains(f.received(), "Browser.close") {
		t.Error("stopping another session closed the browser")
	}
	a.conn.CloseNow()
	eventually(t, "free again", func() bool { return len(f.bridge.Uses()) == 0 })
	c := dial(t, second)
	if failed := failure(c.call("Browser.getVersion", "", "")); failed != "" {
		t.Error(failed)
	}
	// What the first client had set up was detached.
	eventually(t, "detached", func() bool { return strings.Contains(f.received(), `"method":"Target.detachFromTarget"`) })
	if got := strings.Count(f.received(), `"args":`); got != 1 {
		t.Errorf("%d browsers were started", got)
	}
	// The first session no longer uses it, so stopping it closes nothing.
	first.Stop()
	if failed := failure(c.call("Browser.getVersion", "", "")); failed != "" || strings.Contains(f.received(), "Browser.close") {
		t.Error("stopping the first session closed the browser of the second")
	}
	f.bridge.Stop(f.profile.ID)
	if !c.closed(time.Second) {
		t.Error("Stop of the profile left the agent connected")
	}
}

func TestControlledProfileCannotChange(t *testing.T) {
	f := newFake(t)
	a := dial(t, f.open("shop/api"))
	a.call("Browser.getVersion", "", "")
	if in, err := f.p.InUse(f.profile.ID); err != nil || !in {
		t.Errorf("InUse: %v %v", in, err)
	}
	if err := f.p.SetKind(f.profile.ID, browser.Personal); !errors.Is(err, browser.ErrInUse) {
		t.Errorf("SetKind: %v", err)
	}
	if err := f.p.Delete(f.profile.ID); !errors.Is(err, browser.ErrInUse) {
		t.Errorf("Delete: %v", err)
	}
	f.bridge.CloseBrowser(f.profile.ID)
	if !a.closed(time.Second) {
		t.Error("the agent is still connected")
	}
	if err := f.p.SetKind(f.profile.ID, browser.Personal); err != nil {
		t.Errorf("SetKind after closing: %v", err)
	}
	// The session still has its access, but the profile is no longer for agents.
}

// Closing the browser, as for a new list of refused sites, keeps the access of the session.
func TestBrowserStartsAgain(t *testing.T) {
	f := newFake(t)
	s := f.open("shop/api")
	a := dial(t, s)
	page := a.attach()
	// The user closes it, or it crashes.
	if err := a.write(`{"id":50,"method":"Runtime.evaluate","params":{"expression":"die"},"sessionId":"` + page + `"}`); err != nil {
		t.Fatal(err)
	}
	if !a.closed(5 * time.Second) {
		t.Fatal("the agent is not told that the browser ended")
	}
	eventually(t, "free", func() bool {
		in, _ := f.p.InUse(f.profile.ID)
		f.bridge.mu.Lock()
		defer f.bridge.mu.Unlock()
		return !in && s.client == nil
	})
	for range 3 {
		b := dial(t, s)
		if failed := failure(b.call("Browser.getVersion", "", "")); failed != "" {
			t.Fatal(failed)
		}
		f.bridge.CloseBrowser(f.profile.ID)
	}
	if got := strings.Count(f.received(), `"args":`); got != 4 {
		t.Errorf("%d browsers were started", got)
	}
}

func TestRevoke(t *testing.T) {
	f := newFake(t)
	stands := true
	g := f.grant("shop/api")
	g.stands = func() bool { return stands }
	s, err := f.bridge.Open(g)
	if err != nil {
		t.Fatal(err)
	}
	other := f.open("shop/web")
	address, authorization := endpoint(t, s)
	a := dial(t, s)
	a.attach()
	f.bridge.Revoke(f.profile.ID)
	if !a.closed(time.Second) {
		t.Error("still connected")
	}
	if !strings.Contains(f.received(), `"method":"Browser.close"`) {
		t.Error("the browser was not closed when Revoke returned")
	}
	if failed := failure(dialAt(t, address, authorization).call("Browser.getVersion", "", "")); failed != whyRevoked {
		t.Errorf("got %q", failed)
	}
	wantGone(t, other.Config())
	// A grant that no longer stands is refused at the next connection, also without Revoke.
	stands = true
	s2, err := f.bridge.Open(g)
	if err != nil {
		t.Fatal(err)
	}
	stands = false
	if failed := failure(dial(t, s2).call("Browser.getVersion", "", "")); failed != whyRevoked {
		t.Errorf("got %q", failed)
	}
}

func TestTokens(t *testing.T) {
	f := newFake(t)
	first, second := f.open("shop/api"), f.open("shop/web")
	address, authorization := endpoint(t, first)
	_, other := endpoint(t, second)
	token := strings.TrimPrefix(authorization, "Bearer ")
	if len(token) != 43 || authorization == other || first.Config() == second.Config() {
		t.Error("the tokens are not one per session, of 256 bits")
	}
	if runtime.GOOS != "windows" {
		for path, mode := range map[string]os.FileMode{first.Config(): 0o600, filepath.Dir(first.Config()): 0o700, first.Temp(): 0o700, filepath.Join(f.folder, agentsFolder): 0o700} {
			info, err := os.Stat(path)
			if err != nil || info.Mode().Perm() != mode {
				t.Errorf("%s: %v %v, want %v", path, info.Mode().Perm(), err, mode)
			}
		}
	}
	dial(t, first).call("Browser.getVersion", "", "")
	started, _, _ := strings.Cut(f.received(), "\n")
	if strings.Contains(started, token) || !strings.Contains(started, "--remote-debugging-pipe") || strings.Contains(started, "--remote-debugging-port") || strings.Contains(started, "--headless") || strings.Contains(started, "--enable-automation") {
		t.Errorf("the browser was started with %s", started)
	}
	for _, v := range os.Environ() {
		if strings.Contains(v, token) {
			t.Error("the token is in the environment")
		}
	}
	first.Close()
	wantGone(t, filepath.Dir(first.Config()))
	wantFile(t, second.Config())
	f.bridge.Close()
	wantGone(t, filepath.Join(f.folder, agentsFolder))
	if conn, err := net.DialTimeout("tcp", strings.TrimSuffix(strings.TrimPrefix(address, "ws://"), bridgePath), time.Second); err == nil {
		conn.Close()
		t.Error("the port is still open after Close")
	}
	if _, err := f.bridge.Open(f.grant("shop/api")); err == nil {
		t.Error("a closed bridge gave access")
	}
}

// runBridgeChild is a FoxTerm that is killed by the test: a bridge with a connected agent.
func runBridgeChild(folder string) {
	// The child makes its own fake browser, so it does not pass this on.
	os.Unsetenv(bridgeChildEnv)
	p, err := OpenProfiles(filepath.Join(folder, "browser"))
	if err != nil {
		os.Exit(1)
	}
	profile, err := p.Create("Agent", browser.ForAgents)
	if err != nil {
		os.Exit(1)
	}
	config := fakeConfig(p, filepath.Join(folder, "browser.log"))
	// A real browser instead, for TestRealBridgeKilled.
	if program := os.Getenv(bridgeChildBrowserEnv); program != "" {
		config.Browser = func() (browser.Browser, error) { return browser.Browser{Name: "Real", Path: program}, nil }
		config.Env = []string{"HOME=" + folder, "TMPDIR=" + folder, "XDG_CONFIG_HOME=" + folder + "/config", "XDG_CACHE_HOME=" + folder + "/cache", "PATH=/usr/bin:/bin"}
	}
	bridge, err := NewBridge(config)
	if err != nil {
		os.Exit(1)
	}
	if os.Getenv(bridgeChildBrowserEnv) != "" {
		bridge.extra = realTestArguments
	}
	s, err := bridge.Open(&Grant{profile: profile.ID, holder: "a/b", stands: func() bool { return true }})
	if err != nil {
		os.Exit(1)
	}
	fmt.Println(s.Config())
	// Until the test kills it.
	io.Copy(io.Discard, os.Stdin)
	os.Exit(0)
}

func TestKilledFoxTerm(t *testing.T) {
	folder := t.TempDir()
	child := startChild(t, folder)
	config := child.line(t)
	s := &Session{dir: filepath.Dir(config)}
	address, authorization := endpoint(t, s)
	a := dialAt(t, address, authorization)
	if failed := failure(a.call("Browser.getVersion", "", "")); failed != "" {
		t.Fatal(failed)
	}
	child.kill(t)
	if !a.closed(5 * time.Second) {
		t.Error("the agent is still connected")
	}
	// The browser ends by itself, because its pipe has closed.
	eventually(t, "the browser sees the end of the pipe", func() bool {
		body, _ := os.ReadFile(filepath.Join(folder, "browser.log"))
		return strings.Contains(string(body), "pipe-closed")
	})
	if conn, err := net.DialTimeout("tcp", strings.TrimSuffix(strings.TrimPrefix(address, "ws://"), bridgePath), time.Second); err == nil {
		conn.Close()
		t.Error("the port is still open")
	}
	// The file is left, with a token that no bridge accepts.
	wantFile(t, config)
	p := open(t, filepath.Join(folder, "browser"))
	bridge, err := NewBridge(fakeConfig(p, filepath.Join(folder, "second.log")))
	if err != nil {
		t.Fatal(err)
	}
	defer bridge.Close()
	wantGone(t, config)
	profile := p.List()[0]
	next, err := bridge.Open(&Grant{profile: profile.ID, holder: "a/b", stands: func() bool { return true }})
	if err != nil {
		t.Fatal(err)
	}
	newAddress, _ := endpoint(t, next)
	if got := upgrade(t, newAddress, func(r *http.Request) { r.Header.Set("Authorization", authorization) }); got != 401 {
		t.Errorf("the old token got %d", got)
	}
}
