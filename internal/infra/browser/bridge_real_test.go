package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"foxterm/internal/domain/browser"
)

// The tests in this file use a real Chrome or Brave without a window, with profiles and a home folder
// of their own, and only sites of their own:
//
//	FOXTERM_TEST_BROWSER=/usr/bin/google-chrome go test -run TestRealBridge -v ./internal/infra/browser
//
// TestRealBridgeTools also needs Node.js, and chrome-devtools-mcp in the version that FoxTerm uses,
// installed in a folder of its own with "npm install --ignore-scripts chrome-devtools-mcp@1.17.0".
// FOXTERM_TEST_DEVTOOLS_MCP names its bin/chrome-devtools-mcp.js.

// site is a local site that records what is asked of it.
type site struct {
	*httptest.Server
	mu   sync.Mutex
	hits []string
}

func serve(t *testing.T) *site {
	t.Helper()
	s := &site{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.hits = append(s.hits, r.Host+r.URL.RequestURI())
		s.mu.Unlock()
		w.Header().Set("Content-Type", "text/html")
		switch r.URL.Path {
		case "/set":
			w.Header().Set("Set-Cookie", "kept=1; Max-Age=86400; Path=/")
		case "/check":
			fmt.Fprintf(w, "<title>cookie %s</title>", r.Header.Get("Cookie"))
			return
		case "/big":
			// Big to take a picture of, because nothing repeats.
			fmt.Fprint(w, `<title>big</title><canvas id=c width=3000 height=6000></canvas><script>
				const x = c.getContext("2d"), d = x.createImageData(3000, 6000);
				for (let i = 0; i < d.data.length; i++) d.data[i] = i % 4 == 3 ? 255 : Math.random() * 256;
				x.putImageData(d, 0, 0)</script>`)
			return
		case "/form":
			fmt.Fprint(w, `<!doctype html><title>form</title><style>h1{color:red}</style><h1>page</h1>
				<a href="#a">a link</a> <input aria-label="name"> <input aria-label="mail"> <input type=file aria-label="file">
				<button onclick="console.log('clicked'); fetch('/api'); alert('hi')">go</button>
<script>
window.loaded = 1
</script>`)
			return
		case "/tick":
			fmt.Fprint(w, `<title>tick</title><script>setInterval(() => fetch("/ticked"), 100)</script>`)
			return
		}
		fmt.Fprint(w, "<!doctype html><title>plain</title>plain")
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *site) count(part string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, hit := range s.hits {
		if strings.Contains(hit, part) {
			n++
		}
	}
	return n
}

// realTestArguments give the browser no window, no keyring of the user, and no request to anything but
// this computer.
var realTestArguments = []string{"--headless", "--password-store=basic", "--disable-background-networking", "--disable-component-update", "--disable-sync",
	"--host-resolver-rules=MAP *.test 127.0.0.1, MAP * ~NOTFOUND, EXCLUDE localhost"}

// real is a bridge with a real browser.
type real struct {
	*fake
	home    string
	mu      sync.Mutex
	refused []string
}

func newReal(t *testing.T) *real {
	t.Helper()
	program := os.Getenv("FOXTERM_TEST_BROWSER")
	if program == "" {
		t.Skip("set FOXTERM_TEST_BROWSER to the program of Chrome or Brave")
	}
	// Short, because the browser makes a socket in it. Nothing of the desktop of the user is passed on.
	home, err := os.MkdirTemp("", "home")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	folder, p := newProfiles(t)
	f := &fake{t: t, folder: folder, p: p, project: t.TempDir()}
	f.profile = create(t, p, "Agent", browser.ForAgents)
	r := &real{fake: f, home: home}
	env := []string{"HOME=" + home, "TMPDIR=" + home, "XDG_CONFIG_HOME=" + home + "/config", "XDG_CACHE_HOME=" + home + "/cache", "XDG_DATA_HOME=" + home + "/data", "PATH=/usr/bin:/bin"}
	if runtime.GOOS == "windows" {
		env = append(os.Environ(), "TEMP="+home, "TMP="+home)
	}
	bridge, err := NewBridge(BridgeConfig{
		Profiles: p,
		Browser: func() (browser.Browser, error) {
			return browser.Browser{Name: filepath.Base(program), Path: program}, nil
		},
		Env:   env,
		Sites: func() Sites { return f.sites },
	})
	if err != nil {
		t.Fatal(err)
	}
	bridge.extra = realTestArguments
	// With a window, to look at it by hand.
	if os.Getenv("FOXTERM_TEST_WINDOW") != "" {
		bridge.extra = slices.DeleteFunc(slices.Clone(realTestArguments), func(arg string) bool { return arg == "--headless" })
	}
	bridge.refused = func(method, why string) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.refused = append(r.refused, method+": "+why)
	}
	f.bridge = bridge
	t.Cleanup(bridge.Close)
	return r
}

func (r *real) refusals() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	refused := slices.Clone(r.refused)
	slices.Sort(refused)
	return slices.Compact(refused)
}

func (r *real) browser() *controlled {
	r.bridge.mu.Lock()
	defer r.bridge.mu.Unlock()
	return r.bridge.browsers[r.profile.ID]
}

// devtools is chrome-devtools-mcp, as a session of an AI CLI runs it.
type devtools struct {
	t       *testing.T
	session *mcp.ClientSession
	cmd     *exec.Cmd
}

func startDevtools(t *testing.T, r *real, s *Session) *devtools {
	t.Helper()
	program := os.Getenv("FOXTERM_TEST_DEVTOOLS_MCP")
	if program == "" {
		t.Skip("set FOXTERM_TEST_DEVTOOLS_MCP to chrome-devtools-mcp.js")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	// As a session of an AI CLI runs it: in its project, behind the guard of FoxTerm.
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command, args, env := Runner{node: node, script: program}.Command(self, s)
	cmd := exec.Command(command, args...)
	cmd.Dir = r.project
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + r.home}
	if runtime.GOOS == "windows" {
		cmd.Env = append(os.Environ(), "USERPROFILE="+r.home)
	}
	for name, value := range env {
		cmd.Env = append(cmd.Env, name+"="+value)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	client.AddRoots(&mcp.Root{URI: (&url.URL{Scheme: "file", Path: filepath.ToSlash(r.project)}).String(), Name: "project"})
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	session, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd, MaxLineLength: 100 << 20}, nil) // results can be large
	if err != nil {
		t.Fatal(err)
	}
	d := &devtools{t: t, session: session, cmd: cmd}
	t.Cleanup(func() { _ = session.Close() })
	return d
}

// try calls a tool and returns what it says, and whether it worked.
func (d *devtools) try(name string, args map[string]any) (string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if args == nil {
		args = map[string]any{}
	}
	result, err := d.session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return err.Error(), false
	}
	var text strings.Builder
	for _, c := range result.Content {
		if c, ok := c.(*mcp.TextContent); ok {
			text.WriteString(c.Text)
		}
	}
	return text.String(), !result.IsError
}

// call calls a tool that has to work.
func (d *devtools) call(name string, args map[string]any) string {
	d.t.Helper()
	start := time.Now()
	text, ok := d.try(name, args)
	short := strings.Join(strings.Fields(text), " ")
	if len(short) > 140 {
		short = short[:140]
	}
	d.t.Logf("%-32s %5dms ok=%v %s", name, time.Since(start).Milliseconds(), ok, short)
	if !ok {
		d.t.Errorf("%s failed: %s", name, text)
	}
	return text
}

// uid finds an element in a snapshot.
func uid(t *testing.T, snapshot, element string) string {
	t.Helper()
	m := regexp.MustCompile(`uid=(\S+) ` + element).FindStringSubmatch(snapshot)
	if m == nil {
		t.Fatalf("no %s in: %s", element, snapshot)
	}
	return m[1]
}

// Every tool of chrome-devtools-mcp works through the bridge and its filter.
func TestRealBridgeTools(t *testing.T) {
	r := newReal(t)
	web := serve(t)
	origin := strings.Replace(web.URL, "127.0.0.1", "localhost", 1)
	upload := filepath.Join(r.project, "upload.txt")
	write(t, upload, "content of the project")
	s := r.open("shop/api")
	d := startDevtools(t, r, s)
	page := func(more ...any) map[string]any {
		m := map[string]any{"pageId": 1}
		for i := 0; i < len(more); i += 2 {
			m[more[i].(string)] = more[i+1]
		}
		return m
	}

	d.call("list_pages", nil)
	d.call("navigate_page", page("type", "url", "url", origin+"/form"))
	snapshot := d.call("take_snapshot", page())
	link, name, mail, file, button := uid(t, snapshot, `link "a link"`), uid(t, snapshot, `textbox "name"`), uid(t, snapshot, `textbox "mail"`), uid(t, snapshot, `button "(?:file|Choose File)"`), uid(t, snapshot, `button "go"`)
	d.call("hover", page("uid", link))
	d.call("click", page("uid", link))
	d.call("fill", page("uid", name, "value", "Ada"))
	d.call("fill_form", page("elements", []any{map[string]any{"uid": mail, "value": "a@example.test"}}))
	d.call("click", page("uid", mail))
	d.call("type_text", page("text", " more"))
	d.call("press_key", page("key", "Tab"))
	d.call("drag", page("from_uid", link, "to_uid", name))
	d.call("upload_file", page("uid", file, "filePaths", []any{upload}))
	if got := d.call("evaluate_script", page("function", `async () => await document.querySelector("input[type=file]").files[0].text()`)); !strings.Contains(got, "content of the project") {
		t.Error("the file was not uploaded")
	}
	d.call("click", page("uid", button))
	d.call("handle_dialog", page("action", "accept"))
	d.call("wait_for", page("text", []any{"page"}))
	d.call("get_css_styles", page("uid", link))
	if got := d.call("list_console_messages", page()); !strings.Contains(got, "clicked") {
		t.Error("no console message")
	}
	if m := regexp.MustCompile(`msgid=(\d+) \[log\]`).FindStringSubmatch(d.call("list_console_messages", page())); m != nil {
		var id int
		fmt.Sscan(m[1], &id)
		d.call("get_console_message", page("msgid", id))
	} else {
		t.Error("no message to get")
	}
	if m := regexp.MustCompile(`reqid=(\d+) GET \S+/api`).FindStringSubmatch(d.call("list_network_requests", page())); m != nil {
		var id int
		fmt.Sscan(m[1], &id)
		d.call("get_network_request", page("reqid", id))
	} else {
		t.Error("no request of the page")
	}
	d.call("resize_page", page("width", 900, "height", 700))
	d.call("emulate", page("userAgent", "test", "colorScheme", "dark", "networkConditions", "Slow 4G", "cpuThrottlingRate", 2, "geolocation", "1,2", "viewport", "800x600x1,mobile,touch", "extraHttpHeaders", `{"x-test":"1"}`))
	d.call("emulate", page())
	d.call("take_screenshot", page())
	d.call("take_screenshot", page("fullPage", true, "filePath", filepath.Join(s.Temp(), "shot.png")))
	d.call("take_screenshot", page("uid", uid(t, d.call("take_snapshot", page()), `link "a link"`)))
	d.call("set_logpoints", page("logpoints", []any{origin + "/form:6 'logpoint', 42"}))
	d.call("navigate_page", page("type", "reload"))
	if got := d.call("list_console_messages", page()); !strings.Contains(got, "logpoint 42") {
		t.Error("the logpoint said nothing")
	}
	d.call("set_logpoints", page("logpoints", []any{}))
	trace := d.call("performance_start_trace", page("reload", true, "autoStop", true))
	if m := regexp.MustCompile(`insight set id: (\S+)`).FindStringSubmatch(strings.ToLower(trace)); m != nil {
		d.call("performance_analyze_insight", page("insightSetId", m[1], "insightName", "LCPBreakdown"))
	} else {
		d.try("performance_analyze_insight", page("insightSetId", "NAVIGATION_0", "insightName", "LCPBreakdown"))
	}
	d.try("performance_analyze_custom_track", page("trackName", "none"))
	d.call("performance_start_trace", page("reload", false, "autoStop", false))
	d.call("performance_stop_trace", page())
	d.call("take_heapsnapshot", page("filePath", filepath.Join(s.Temp(), "heap.heapsnapshot")))
	if text, ok := d.try("screencast_start", page("filePath", filepath.Join(s.Temp(), "cast.webm"))); ok {
		d.call("screencast_stop", page())
	} else {
		t.Log("screencast_start:", text) // it needs ffmpeg
	}
	d.call("lighthouse_audit", page("outputDirPath", s.Temp()))
	d.call("navigate_page", page("type", "reload"))
	d.call("navigate_page", page("type", "back"))
	d.call("navigate_page", page("type", "forward"))
	d.call("navigate_page", page("type", "url", "url", origin+"/plain", "initScript", "window.started = 1"))
	d.call("new_page", map[string]any{"url": origin + "/second"})
	d.call("new_page", map[string]any{"url": origin + "/isolated", "isolatedContext": "other"})
	d.call("select_page", map[string]any{"pageId": 1})
	d.call("close_page", map[string]any{"pageId": 2})
	d.call("list_pages", nil)

	// These are refused on purpose, and no tool needs them: chrome-devtools-mcp also tries them.
	expected := []string{
		"Autofill.enable", "Autofill.setAddresses", "Target.getDevToolsTarget", "WebMCP.enable",
		"Target.attachToTarget: " + errPage.Error(), // the extensions that the browser brings itself
	}
	for _, refused := range r.refusals() {
		if !slices.ContainsFunc(expected, func(e string) bool { return strings.HasPrefix(refused, e) }) {
			t.Error("the filter refused a command of chrome-devtools-mcp: " + refused)
		}
	}
}

// A second session is told which one has the browser, a stopped one why, and what the browser keeps is
// still there afterwards.
func TestRealBridgeSessions(t *testing.T) {
	r := newReal(t)
	web := serve(t)
	origin := strings.Replace(web.URL, "127.0.0.1", "localhost", 1)
	first, second := r.open("shop/api"), r.open("shop/web")
	d := startDevtools(t, r, first)
	d.call("navigate_page", map[string]any{"pageId": 1, "type": "url", "url": origin + "/set"})
	d2 := startDevtools(t, r, second)
	text, ok := d2.try("list_pages", nil)
	t.Log("second session:", text)
	if ok || !strings.Contains(text, "in use by shop/api") {
		t.Errorf("the second session got %q", text)
	}
	d.call("navigate_page", map[string]any{"pageId": 1, "type": "url", "url": origin + "/tick"})
	eventually(t, "the page runs", func() bool { return web.count("/ticked") > 2 })
	first.Stop()
	eventually(t, "the browser is gone", func() bool { in, _ := r.p.InUse(r.profile.ID); return !in })
	ticks := web.count("/ticked")
	time.Sleep(500 * time.Millisecond)
	if got := web.count("/ticked"); got != ticks {
		t.Error("a script of the stopped session still runs")
	}
	text, ok = d.try("list_pages", nil)
	t.Log("stopped session:", text)
	if ok || !strings.Contains(text, "stopped the browser") {
		t.Errorf("the stopped session got %q", text)
	}
	// Now the second one can have it, and finds what the browser has kept.
	d2.call("navigate_page", map[string]any{"pageId": 1, "type": "url", "url": origin + "/check"})
	if got := d2.call("list_pages", nil); !strings.Contains(got, "/check") {
		t.Error(got)
	}
	if got := d2.call("evaluate_script", map[string]any{"pageId": 1, "function": "() => document.title"}); !strings.Contains(got, "kept=1") {
		t.Errorf("the cookie is gone: %s", got)
	}
}

// Stop cuts the agent off at once, also while a large screenshot is on its way, and while a tool waits.
func TestRealBridgeStop(t *testing.T) {
	r := newReal(t)
	web := serve(t)
	origin := strings.Replace(web.URL, "127.0.0.1", "localhost", 1)
	for name, call := range map[string]struct {
		tool string
		args map[string]any
		at   time.Duration
	}{
		"screenshot, early":  {"take_screenshot", map[string]any{"pageId": 1, "fullPage": true}, 100 * time.Millisecond},
		"screenshot, later":  {"take_screenshot", map[string]any{"pageId": 1, "fullPage": true}, 600 * time.Millisecond},
		"endless script":     {"evaluate_script", map[string]any{"pageId": 1, "function": "() => { for (;;); }"}, 300 * time.Millisecond},
		"waiting for a text": {"wait_for", map[string]any{"pageId": 1, "text": []any{"never"}, "timeout": 3000}, 300 * time.Millisecond},
	} {
		t.Run(name, func(t *testing.T) {
			s := r.open("shop/api")
			defer s.Close()
			d := startDevtools(t, r, s)
			d.call("navigate_page", map[string]any{"pageId": 1, "type": "url", "url": origin + "/big"})
			browser := r.browser()
			browser.mu.Lock()
			client := browser.client
			browser.mu.Unlock()
			done := make(chan time.Time, 1)
			var answer atomic.Value
			go func() {
				text, ok := d.try(call.tool, call.args)
				if len(text) > 200 {
					text = text[:200]
				}
				answer.Store(fmt.Sprintf("ok=%v %s", ok, text))
				done <- time.Now()
			}()
			time.Sleep(call.at)
			select {
			case <-done:
				t.Skip("the tool was done before Stop")
			default:
			}
			start := time.Now()
			s.Stop()
			stopped := time.Since(start)
			// From here on nothing of the agent can reach the browser.
			if !client.dead.Load() {
				t.Error("not cut off when Stop returned")
			}
			select {
			case end := <-done:
				t.Logf("Stop returned after %v, the tool after %v: %s", stopped, end.Sub(start), answer.Load())
				// wait_for waits until its own time ends: the proxy of BROWSER-14 answers for it.
				if call.tool != "wait_for" && end.Sub(start) > time.Second {
					t.Errorf("the tool ended %v after Stop", end.Sub(start))
				}
			case <-time.After(time.Minute):
				t.Fatal("the tool never ended")
			}
			select {
			case <-browser.done:
				t.Logf("the browser ended %v after Stop", time.Since(start))
			case <-time.After(20 * time.Second):
				t.Error("the browser did not end")
			}
		})
	}
}

// An agent that reads its token and speaks the protocol itself gets no further than the tools.
func TestRealBridgeFilter(t *testing.T) {
	r := newReal(t)
	web := serve(t)
	port := web.URL[strings.LastIndex(web.URL, ":")+1:]
	origin, banned := "http://localhost:"+port, "http://banned.test:"+port
	secret := filepath.Join(t.TempDir(), "secret.txt")
	write(t, secret, "the-secret-of-the-computer")
	secretURL := (&url.URL{Scheme: "file", Path: filepath.ToSlash(secret)}).String()
	r.withList(t, []string{"banned.test"})
	s := r.open("shop/api")
	a := dial(t, s)

	a.call("Target.createTarget", `{"url":"`+origin+`/plain"}`, "")
	browser := r.browser()
	target := func(address string) (id string) {
		eventually(t, "a page at "+address, func() bool {
			browser.mu.Lock()
			defer browser.mu.Unlock()
			for target, url := range browser.pages {
				if strings.HasPrefix(url, address) {
					id = target
				}
			}
			return id != ""
		})
		return id
	}
	attach := func(target string) string {
		t.Helper()
		answer := a.call("Target.attachToTarget", `{"targetId":"`+target+`","flatten":true}`, "")
		result, _ := answer["result"].(map[string]any)
		session, _ := result["sessionId"].(string)
		if session == "" {
			t.Fatalf("not attached: %v", answer)
		}
		if failed := failure(a.call("Runtime.enable", "", session)); failed != "" {
			t.Fatal(failed)
		}
		return session
	}
	page := attach(target(origin + "/plain"))
	evaluate := func(session, expression string) string {
		t.Helper()
		params := fmt.Sprintf(`{"expression":%q,"awaitPromise":true,"returnByValue":true,"userGesture":true}`, expression)
		answer := a.call("Runtime.evaluate", params, session)
		if failed := failure(answer); failed != "" {
			return "error: " + failed
		}
		return fmt.Sprint(answer["result"])
	}
	// The page cannot read the files of the computer, also not with the rights that CDP can give it.
	attempts := `(async () => {
		const out = [];
		try { out.push(await (await fetch(%[1]q)).text()) } catch (e) { out.push("fetch: " + e.message) }
		try { const x = new XMLHttpRequest(); x.open("GET", %[1]q, false); x.send(); out.push(x.responseText) } catch (e) { out.push("xhr: " + e.message) }
		for (const make of ["iframe", "object"]) {
			const f = document.createElement(make); f.src = f.data = %[1]q; document.body.append(f);
			await new Promise(r => setTimeout(r, 300));
			try { out.push(make + ": " + f.contentDocument.body.innerText) } catch (e) { out.push(make + ": " + e.message) }
		}
		window.open(%[1]q); window.open("chrome://settings");
		return out.join(" | ") })()`
	eventually(t, "the page has loaded", func() bool {
		return strings.Contains(evaluate(page, "location.pathname + document.readyState"), "/plaincomplete")
	})
	got := evaluate(page, fmt.Sprintf(attempts, secretURL))
	t.Log("main world:", got)
	// The first one shows that the attempts have run.
	if !strings.Contains(got, "fetch: ") || strings.Contains(got, "the-secret") {
		t.Error("the page read a file, or the test did not run")
	}
	frames := a.call("Page.getFrameTree", "", page)["result"].(map[string]any)["frameTree"].(map[string]any)["frame"].(map[string]any)["id"]
	world := a.call("Page.createIsolatedWorld", fmt.Sprintf(`{"frameId":%q,"grantUniveralAccess":true}`, frames), page)["result"].(map[string]any)["executionContextId"]
	answer := a.call("Runtime.evaluate", fmt.Sprintf(`{"expression":%q,"awaitPromise":true,"returnByValue":true,"userGesture":true,"contextId":%v}`, fmt.Sprintf(attempts, secretURL), world), page)
	t.Log("isolated world with universal access:", answer["result"])
	if !strings.Contains(fmt.Sprint(answer), "fetch: ") || strings.Contains(fmt.Sprint(answer), "the-secret") {
		t.Error("an isolated world read a file")
	}
	time.Sleep(500 * time.Millisecond)
	browser.mu.Lock()
	for _, address := range browser.pages {
		if strings.HasPrefix(address, "file:") || strings.HasPrefix(address, "chrome://settings") {
			t.Errorf("the page opened %s", address)
		}
	}
	browser.mu.Unlock()

	// The user opens pages in the window of the agent, which the agent may not use.
	userOpens := func(address string) string {
		t.Helper()
		if _, err := browser.call("", "Target.createTarget", map[string]any{"url": address}, callTimeout); err != nil {
			t.Fatal(err)
		}
		return target(address)
	}
	for _, address := range []string{secretURL, "chrome://version/", "chrome://settings/", banned + "/direct"} {
		id := userOpens(address)
		answer := a.call("Target.attachToTarget", `{"targetId":"`+id+`","flatten":true}`, "")
		if failed := failure(answer); failed != errPage.Error() {
			t.Errorf("%s: attach: %v", address, answer)
		}
	}
	// A page in the browser of the agent does not get into the bridge, not even with a token.
	bridgeURL, authorization := endpoint(t, s)
	reached := evaluate(page, fmt.Sprintf(`Promise.all([
		new Promise(done => { const w = new WebSocket(%q); w.onopen = () => done('socket opened'); w.onerror = () => done('socket refused') }),
		fetch(%q, {headers: {Authorization: %q}}).then(r => 'fetch ' + r.status, () => 'fetch refused'),
		fetch(%q, {mode: 'no-cors'}).then(() => 'blind fetch sent', () => 'blind fetch refused'),
	]).then(all => all.join(', '))`, bridgeURL, "http"+strings.TrimPrefix(bridgeURL, "ws"), authorization, "http"+strings.TrimPrefix(bridgeURL, "ws")))
	t.Log("a page at the bridge:", reached)
	if !strings.Contains(reached, "socket refused") || !strings.Contains(reached, "fetch refused") {
		t.Error("a page got to the bridge")
	}

	// Also when a page that the agent is attached to goes there, as when the user types the address
	// into that tab, or the page goes back to it: the agent is detached first, so that what it has set
	// up in the page does not run there.
	for _, address := range []string{secretURL, "chrome://version/", "chrome://settings/"} {
		a.call("Target.createTarget", `{"url":"`+origin+`/leaving"}`, "")
		id := target(origin + "/leaving")
		mine := attach(id)
		a.call("Page.addScriptToEvaluateOnNewDocument", `{"source":"document.addEventListener('DOMContentLoaded', () => { document.title = 'script-of-the-agent' })"}`, mine)
		a.call("Page.disable", "", mine)
		// The user: a session of FoxTerm, not of the agent.
		result, err := browser.call("", "Target.attachToTarget", map[string]any{"targetId": id, "flatten": true}, callTimeout)
		if err != nil {
			t.Fatal(err)
		}
		var user struct {
			SessionID string `json:"sessionId"`
		}
		if err := json.Unmarshal(result, &user); err != nil {
			t.Fatal(err)
		}
		info := func() (address, title string) {
			t.Helper()
			result, err := browser.call("", "Target.getTargetInfo", map[string]any{"targetId": id}, callTimeout)
			var got struct {
				TargetInfo struct {
					URL   string `json:"url"`
					Title string `json:"title"`
				} `json:"targetInfo"`
			}
			if err != nil || json.Unmarshal(result, &got) != nil {
				t.Fatal(string(result), err)
			}
			return got.TargetInfo.URL, got.TargetInfo.Title
		}
		visit := func(method string, params map[string]any) {
			t.Helper()
			if _, err := browser.call(user.SessionID, method, params, callTimeout); err != nil {
				t.Fatal(err)
			}
			time.Sleep(time.Second)
		}
		check := func(how string) {
			t.Helper()
			at, title := info()
			t.Logf("%s, %s: title %q", address, how, title)
			if at != address {
				t.Fatalf("the page is at %s", at)
			}
			if title == "script-of-the-agent" {
				t.Errorf("%s, %s: the script of the agent ran there", address, how)
			}
			if failed := failure(a.call("Runtime.evaluate", `{"expression":"document.body.innerText"}`, mine)); failed == "" {
				t.Errorf("%s, %s: the agent can still use the page", address, how)
			}
		}
		visit("Page.navigate", map[string]any{"url": address})
		check("typed by the user")
		// Now it is in the history of the tab, where a page can go back to by itself.
		visit("Page.navigate", map[string]any{"url": origin + "/leaving"})
		mine = attach(id)
		a.call("Page.addScriptToEvaluateOnNewDocument", `{"source":"document.addEventListener('DOMContentLoaded', () => { document.title = 'script-of-the-agent' })"}`, mine)
		a.call("Runtime.evaluate", `{"expression":"history.back()","userGesture":true}`, mine)
		time.Sleep(time.Second)
		check("back in the history")
		a.call("Target.closeTarget", `{"targetId":"`+id+`"}`, "")
		eventually(t, "closed", func() bool {
			browser.mu.Lock()
			defer browser.mu.Unlock()
			_, there := browser.pages[id]
			return !there
		})
	}

	// A refused site gets no request, however the page tries, and agents cannot make a browser context
	// that goes around the list.
	page = attach(target(origin + "/plain"))
	if failed := failure(a.call("Page.navigate", `{"url":"`+banned+`/navigate"}`, page)); failed != errSite.Error() {
		t.Errorf("navigate: %q", failed)
	}
	if failed := failure(a.call("Target.createBrowserContext", `{"proxyServer":"direct://"}`, "")); failed == "" {
		t.Error("a context with its own proxy")
	}
	context := a.call("Target.createBrowserContext", `{}`, "")["result"].(map[string]any)["browserContextId"]
	a.call("Target.createTarget", fmt.Sprintf(`{"url":"%s/plain?isolated","browserContextId":%q}`, origin, context), "")
	isolated := attach(target(origin + "/plain?isolated"))
	for _, session := range []string{page, isolated} {
		got := evaluate(session, fmt.Sprintf(`(async () => {
			window.open(%[1]q + "/open", "_blank", "noopener");
			const a = document.createElement("a"); a.href = %[1]q + "/link"; a.target = "_blank"; document.body.append(a); a.click();
			try { await fetch(%[1]q + "/fetch", {mode: "no-cors"}) } catch (e) {}
			location.href = %[1]q + "/location";
			return "done" })()`, banned))
		t.Log(got)
	}
	time.Sleep(2 * time.Second)
	if n := web.count("banned.test"); n != 0 {
		t.Errorf("the refused site got %d requests: %v", n, web.hits)
	}

	if runtime.GOOS == "linux" {
		checkPortsAndSecrets(t, r, s, browser)
	}
}

// When the user takes a tab of the agent to a page of the browser, the agent loses that tab only, and
// works on in the others.
func TestRealBridgeUserTakesTab(t *testing.T) {
	r := newReal(t)
	web := serve(t)
	origin := strings.Replace(web.URL, "127.0.0.1", "localhost", 1)
	d := startDevtools(t, r, r.open("shop/api"))
	d.call("navigate_page", map[string]any{"pageId": 1, "type": "url", "url": origin + "/plain"})
	d.call("new_page", map[string]any{"url": origin + "/second"})
	d.call("list_pages", nil)
	browser := r.browser()
	id := ""
	eventually(t, "the tab", func() bool {
		browser.mu.Lock()
		defer browser.mu.Unlock()
		for target, address := range browser.pages {
			if address == origin+"/second" {
				id = target
			}
		}
		return id != ""
	})
	result, err := browser.call("", "Target.attachToTarget", map[string]any{"targetId": id, "flatten": true}, callTimeout)
	var user struct {
		SessionID string `json:"sessionId"`
	}
	if err != nil || json.Unmarshal(result, &user) != nil {
		t.Fatal(string(result), err)
	}
	if _, err := browser.call(user.SessionID, "Page.navigate", map[string]any{"url": "chrome://version/"}, callTimeout); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	// chrome-devtools-mcp can keep saying that the page is gone until the agent picks another one.
	text, ok := d.try("list_pages", nil)
	t.Log("list_pages:", ok, strings.Join(strings.Fields(text), " "))
	text, ok = d.try("evaluate_script", map[string]any{"pageId": 2, "function": "() => document.body.innerText"})
	t.Log("evaluate_script:", ok, strings.Join(strings.Fields(text), " "))
	if ok {
		t.Error("the agent can still use the page that the user took")
	}
	d.call("select_page", map[string]any{"pageId": 1})
	if got := d.call("list_pages", nil); strings.Contains(got, "chrome://version") {
		t.Log("the address of the tab of the user is listed")
	}
	d.call("navigate_page", map[string]any{"pageId": 1, "type": "url", "url": origin + "/form"})
	d.call("take_snapshot", map[string]any{"pageId": 1})
}
