package browser

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// These tests start a real Chrome or Brave without a window with a list of refused sites (see
// bridge_real_test.go for how to run them). The refused sites are local servers. Every way for a page
// to reach a site is tried twice: without the list, to show that it works, and with it, where nothing
// may arrive. FoxTerm itself drives the pages here, so that only the browser stands between them and
// the sites, not the filter of what agents may ask.

// target is a server of a site that may be refused. It counts everything that reaches it.
type target struct {
	port        string
	mu          sync.Mutex
	hits        []string
	connections int
	datagrams   int
}

func (s *target) reached() (hits []string, connections, datagrams int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.hits), s.connections, s.datagrams
}

func (s *target) hit(part string) bool {
	hits, _, _ := s.reached()
	return slices.ContainsFunc(hits, func(h string) bool { return strings.Contains(h, part) })
}

// listen starts a server on the addresses, all with the same port, which also counts what arrives by
// UDP there.
func listen(t *testing.T, handler func(w http.ResponseWriter, r *http.Request), addresses ...string) *target {
	t.Helper()
	s := &target{port: "0"}
	server := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			s.mu.Lock()
			s.hits = append(s.hits, r.Host+r.URL.RequestURI())
			s.mu.Unlock()
			handler(w, r)
		}),
		ConnState: func(_ net.Conn, state http.ConnState) {
			if state == http.StateNew {
				s.mu.Lock()
				s.connections++
				s.mu.Unlock()
			}
		},
	}
	t.Cleanup(func() { _ = server.Close() })
	for _, address := range addresses {
		l, err := net.Listen("tcp", net.JoinHostPort(address, s.port))
		if err != nil {
			t.Fatal(err)
		}
		_, s.port, _ = net.SplitHostPort(l.Addr().String())
		go func() { _ = server.Serve(l) }()
		udp, err := net.ListenPacket("udp", net.JoinHostPort(address, s.port))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = udp.Close() })
		go func() {
			buffer := make([]byte, 2048)
			for {
				if _, _, err := udp.ReadFrom(buffer); err != nil {
					return
				}
				s.mu.Lock()
				s.datagrams++
				s.mu.Unlock()
			}
		}()
	}
	return s
}

// refusedPages is what a listed site serves: anything, to anyone, and what stays in the browser.
func refusedPages(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	switch r.URL.Path {
	case "/sw.js":
		w.Header().Set("Content-Type", "text/javascript")
		fmt.Fprint(w, `self.addEventListener("install", (e) => e.waitUntil(caches.open("x").then((c) => c.add("/kept"))));
			self.addEventListener("activate", (e) => e.waitUntil(clients.claim()));
			self.addEventListener("fetch", (e) => e.respondWith(caches.match(e.request).then((r) => r || fetch(e.request))));`)
		return
	case "/cached", "/cached.js":
		w.Header().Set("Cache-Control", "max-age=86400")
	}
	if strings.HasSuffix(r.URL.Path, ".js") {
		w.Header().Set("Content-Type", "text/javascript")
		fmt.Fprint(w, "/* refused */")
		return
	}
	w.Header().Set("Content-Type", "text/html")
	fmt.Fprint(w, "<!doctype html><title>refused</title>the content of the refused site")
}

// allowedPages is the site that the pages of the tests come from.
func allowedPages(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	switch r.URL.Path {
	case "/redirect":
		http.Redirect(w, r, q.Get("to"), http.StatusFound)
		return
	case "/worker.js", "/shared.js", "/service.js":
		w.Header().Set("Content-Type", "text/javascript")
		body := map[string]string{
			"/worker.js":  `onmessage = (e) => fetch(e.data, {mode: "no-cors"}).catch(() => {});`,
			"/shared.js":  `onconnect = (c) => c.ports[0].onmessage = (e) => fetch(e.data, {mode: "no-cors"}).catch(() => {});`,
			"/service.js": `self.addEventListener("activate", (e) => e.waitUntil(clients.claim())); self.addEventListener("message", (e) => e.waitUntil(fetch(e.data, {mode: "no-cors"}).catch(() => {})));`,
		}
		fmt.Fprint(w, body[r.URL.Path])
		return
	}
	w.Header().Set("Content-Type", "text/html")
	fmt.Fprint(w, "<!doctype html><title>allowed</title>allowed")
}

// withList lets the next browser of r start with a list of these sites. The rules of the list for
// resolving names come before those of the test, which give the names under .test to this computer.
// Every other name gets nothing, unless the list has rules of its own: then nothing of the test stands
// in for a rule that the list lacks.
func (r *real) withList(t *testing.T, sites []string, secure ...string) *banList {
	t.Helper()
	var list *banList
	rules := ""
	if len(sites) == 0 {
		r.sites = nil
	} else {
		list = newBanList(sites, false, thisComputer)
		r.sites = list
		for _, option := range list.Arguments("127.0.0.1:1") {
			if given, ok := strings.CutPrefix(option, "--host-resolver-rules="); ok {
				rules = given
			}
		}
	}
	test := "MAP *.test 127.0.0.1, MAP *.test. 127.0.0.1"
	switch {
	case rules != "":
		test = rules + ", " + test
	default:
		test += ", MAP * ~NOTFOUND, EXCLUDE *localhost, EXCLUDE *localhost., EXCLUDE 127.*, EXCLUDE ::*, EXCLUDE 0.0.0.0, EXCLUDE 172.*"
	}
	extra := slices.DeleteFunc(slices.Clone(realTestArguments), func(a string) bool { return strings.HasPrefix(a, "--host-resolver-rules=") })
	extra = append(extra, "--host-resolver-rules="+test)
	if len(secure) > 0 {
		extra = append(extra, "--unsafely-treat-insecure-origin-as-secure="+strings.Join(secure, ","))
	}
	if list != nil && rules != "" {
		// The rules above replace those of the list, so the port of the bridge, which the list takes
		// its own name from, has to be the real one.
		r.bridge.mu.Lock()
		if err := r.bridge.listen(); err != nil {
			t.Fatal(err)
		}
		r.bridge.mu.Unlock()
	}
	r.bridge.extra = extra
	return list
}

// driver is FoxTerm's own use of the browser of a test.
type driver struct {
	t       *testing.T
	browser *controlled
}

// start starts the browser of the profile, with the list that r has, and keeps an agent connected.
func (r *real) start(t *testing.T) (driver, *agent) {
	t.Helper()
	a := dial(t, r.open("shop/api"))
	if failed := failure(a.call("Browser.getVersion", "", "")); failed != "" {
		t.Fatal(failed)
	}
	return driver{t, r.browser()}, a
}

func (d driver) call(session, method string, params map[string]any) json.RawMessage {
	d.t.Helper()
	result, err := d.browser.call(session, method, params, 30*time.Second)
	if err != nil {
		d.t.Fatalf("%s: %v", method, err)
	}
	return result
}

// tab opens a tab at the address, and returns its session and ID.
func (d driver) tab(address string, browserContext ...string) (session, id string) {
	d.t.Helper()
	params := map[string]any{"url": "about:blank"}
	if len(browserContext) > 0 {
		params["browserContextId"] = browserContext[0]
	}
	var made struct {
		TargetID  string `json:"targetId"`
		SessionID string `json:"sessionId"`
	}
	_ = json.Unmarshal(d.call("", "Target.createTarget", params), &made)
	_ = json.Unmarshal(d.call("", "Target.attachToTarget", map[string]any{"targetId": made.TargetID, "flatten": true}), &made)
	d.call(made.SessionID, "Page.navigate", map[string]any{"url": address})
	d.loaded(made.SessionID)
	return made.SessionID, made.TargetID
}

func (d driver) loaded(session string) {
	d.t.Helper()
	eventually(d.t, "the page", func() bool {
		return d.try(session, `location.href !== "about:blank" && document.readyState === "complete"`) == "true"
	})
}

// try runs JavaScript in a page, as if the user had clicked there, and returns its value as JSON.
func (d driver) try(session, expression string) string {
	result, err := d.browser.call(session, "Runtime.evaluate",
		map[string]any{"expression": expression, "userGesture": true, "awaitPromise": true, "returnByValue": true}, 30*time.Second)
	if err != nil {
		return err.Error()
	}
	var value struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		ExceptionDetails *json.RawMessage `json:"exceptionDetails"`
	}
	_ = json.Unmarshal(result, &value)
	if value.ExceptionDetails != nil {
		return "exception " + string(*value.ExceptionDetails)
	}
	return string(value.Result.Value)
}

func (d driver) run(session, expression string) {
	d.t.Helper()
	if got := d.try(session, expression); strings.HasPrefix(got, "exception") {
		d.t.Errorf("%s: %s", expression, got)
	}
}

// ways tries every way from a page of the allowed site to the site at host. servers gives the port for
// what is measured by itself.
func ways(t *testing.T, d driver, allowed, host string, main, preconnect, stun, turn, transport *target) {
	t.Helper()
	banned := "http://" + host + ":" + main.port
	js := func(s string) string {
		data, _ := json.Marshal(s)
		return string(data)
	}
	redirect := func(path string) string { return allowed + "/redirect?to=" + url.QueryEscape(banned+path) }
	page, _ := d.tab(allowed + "/")
	// What stays in the page, or runs beside it.
	d.run(page, `(async () => {
		const banned = `+js(banned)+`, add = (tag, attributes) => {
			const e = document.createElement(tag); Object.assign(e, attributes); document.body.append(e); return e };
		add("img", {src: banned + "/img"});
		add("img", {src: `+js(redirect("/redirected-img"))+`});
		add("script", {src: banned + "/script.js"});
		add("link", {rel: "stylesheet", href: banned + "/style"});
		add("link", {rel: "prefetch", href: banned + "/prefetch"});
		add("link", {rel: "preload", as: "fetch", href: banned + "/preload"});
		add("link", {rel: "preconnect", href: "http://`+host+`:`+preconnect.port+`"});
		add("iframe", {src: banned + "/iframe"});
		add("iframe", {src: `+js(redirect("/redirected-iframe"))+`});
		const boxed = document.createElement("iframe");
		boxed.setAttribute("sandbox", "allow-scripts");
		boxed.srcdoc = '<script>fetch("' + banned + '/sandboxed", {mode: "no-cors"})<\/script><img src="' + banned + '/sandboxed-img">';
		document.body.append(boxed);
		fetch(banned + "/fetch", {mode: "no-cors"}).catch(() => {});
		fetch(`+js(redirect("/redirected-fetch"))+`, {mode: "no-cors"}).catch(() => {});
		const xhr = new XMLHttpRequest(); xhr.open("GET", banned + "/xhr"); xhr.send();
		navigator.sendBeacon(banned + "/beacon", "x");
		new WebSocket(banned.replace("http", "ws") + "/websocket");
		new EventSource(banned + "/events");
		const rules = document.createElement("script"); rules.type = "speculationrules";
		rules.textContent = JSON.stringify({prerender: [{urls: [banned + "/prerender"]}], prefetch: [{urls: [banned + "/speculative"]}]});
		document.head.append(rules);
		add("a", {href: "/x", ping: banned + "/ping", textContent: "ping", target: "_blank"}).click();
		new Worker("/worker.js").postMessage(banned + "/worker");
		new SharedWorker("/shared.js").port.postMessage(banned + "/shared-worker");
		await navigator.serviceWorker.register("/service.js");
		(await navigator.serviceWorker.ready).active.postMessage(banned + "/service-worker");

		for (const url of ["stun:`+host+`:`+stun.port+`", "turn:`+host+`:`+stun.port+`?transport=udp",
				"turn:`+host+`:`+turn.port+`?transport=tcp", "turns:`+host+`:`+turn.port+`?transport=tcp"]) {
			const peer = new RTCPeerConnection({iceServers: [{urls: url, username: "u", credential: "p"}]});
			peer.createDataChannel("x");
			await peer.setLocalDescription();
		}
		try { new WebTransport("https://`+host+`:`+transport.port+`/transport").ready.catch(() => {}) } catch (e) {}
		return 1 })()`)
	// New tabs and windows, each after a click of its own.
	for _, way := range []string{
		`const a = document.createElement("a"); a.href = ` + js(banned+"/blank") + `; a.target = "_blank"; document.body.append(a); a.click()`,
		`window.open(` + js(banned+"/noopener") + `, "_blank", "noopener")`,
		`window.open(` + js(banned+"/window") + `)`,
		`window.open(` + js(redirect("/redirected-window")) + `, "_blank", "noopener")`,
		`const a = document.createElement("a"); a.href = ` + js(banned+"/download") + `; a.download = "x"; document.body.append(a); a.click()`,
	} {
		d.run(page, "(() => { "+way+"; return 1 })()")
	}
	// The tab itself goes there, in several ways.
	for _, way := range []string{
		`location.href = ` + js(banned+"/location"),
		`location.replace(` + js(redirect("/redirected-location")) + `)`,
		`const a = document.createElement("a"); a.href = ` + js(banned+"/link") + `; document.body.append(a); a.click()`,
		`const m = document.createElement("meta"); m.httpEquiv = "refresh"; m.content = "0;url=" + ` + js(banned+"/refresh") + `; document.head.append(m)`,
		`const f = document.createElement("form"); f.method = "post"; f.action = ` + js(banned+"/form") + `; document.body.append(f); f.submit()`,
		`addEventListener("pagehide", () => fetch(` + js(banned+"/keepalive") + `, {mode: "no-cors", keepalive: true})); location.href = "/left"`,
	} {
		tab, _ := d.tab(allowed + "/")
		d.run(tab, "(() => { "+way+"; return 1 })()")
		time.Sleep(300 * time.Millisecond)
	}
	// A context of its own, as new_page with isolatedContext makes one.
	var made struct {
		BrowserContextID string `json:"browserContextId"`
	}
	_ = json.Unmarshal(d.call("", "Target.createBrowserContext", map[string]any{"disposeOnDetach": true}), &made)
	isolated, _ := d.tab(allowed+"/", made.BrowserContextID)
	d.run(isolated, `(() => { fetch(`+js(banned+"/isolated")+`, {mode: "no-cors"}).catch(() => {}); window.open(`+js(banned+"/isolated-window")+`, "_blank", "noopener"); return 1 })()`)
	// What loads by the address alone.
	d.call(page, "Page.navigate", map[string]any{"url": banned + "/navigate"})
	d.call("", "Target.createTarget", map[string]any{"url": banned + "/create"})
}

// waysPaths are the paths that arrive at a site that is not refused. prerender and download depend on
// more than the network, so they are only counted with the list.
var waysPaths = []string{"/img", "/redirected-img", "/script.js", "/style", "/prefetch", "/preload", "/iframe", "/redirected-iframe",
	"/sandboxed", "/sandboxed-img", "/fetch", "/redirected-fetch", "/xhr", "/beacon", "/websocket", "/events", "/ping", "/worker",
	"/shared-worker", "/service-worker", "/blank", "/noopener", "/window", "/redirected-window", "/location", "/redirected-location",
	"/link", "/refresh", "/form", "/keepalive", "/isolated", "/isolated-window", "/navigate", "/create"}

func testWays(t *testing.T, sites []string, allowedHost, host string, addresses []string) {
	for _, listed := range []bool{false, true} {
		t.Run(map[bool]string{false: "without the list", true: "with the list"}[listed], func(t *testing.T) {
			r := newReal(t)
			allowed := listen(t, allowedPages, "127.0.0.1")
			servers := make([]*target, 5)
			for i := range servers {
				servers[i] = listen(t, refusedPages, addresses...)
			}
			origin := "http://" + allowedHost + ":" + allowed.port
			if listed {
				r.withList(t, sites, origin)
			} else {
				r.withList(t, nil, origin)
			}
			d, _ := r.start(t)
			ways(t, d, origin, host, servers[0], servers[1], servers[2], servers[3], servers[4])
			// The ways that are slow are WebRTC and what waits for a page to be idle.
			time.Sleep(4 * time.Second)
			main := servers[0]
			if !listed {
				for _, path := range waysPaths {
					if !main.hit(path) {
						t.Errorf("control: nothing arrived at %s", path)
					}
				}
				for i, name := range []string{"preconnect", "STUN", "TURN over TCP", "WebTransport"} {
					_, connections, datagrams := servers[i+1].reached()
					t.Logf("%s: %d connections, %d datagrams", name, connections, datagrams)
					// Without the flag of the list, WebRTC and WebTransport use UDP. Chrome sends no STUN to the
					// name localhost, so the addresses of this computer show that one.
					// Brave does not preconnect at all.
					brave := strings.Contains(os.Getenv("FOXTERM_TEST_BROWSER"), "brave")
					if name == "STUN" && host == "localhost" || name == "preconnect" && brave {
						continue
					}
					if name != "STUN" && name != "WebTransport" && connections == 0 || (name == "STUN" || name == "WebTransport") && datagrams == 0 {
						t.Errorf("control: nothing arrived for %s", name)
					}
				}
				return
			}
			for i, name := range []string{"pages", "preconnect", "STUN", "TURN over TCP", "WebTransport"} {
				hits, connections, datagrams := servers[i].reached()
				if len(hits) > 0 || connections > 0 || datagrams > 0 {
					t.Errorf("%s: the refused site was reached: %d connections, %d datagrams, %q", name, connections, datagrams, hits)
				}
			}
		})
	}
}

// Nothing that a page does reaches a listed name, or a subdomain of it.
func TestRealSitesName(t *testing.T) {
	testWays(t, []string{"banned.test"}, "localhost", "banned.test", []string{"127.0.0.1"})
}

// Nothing that a page does reaches this computer with localhost on the list: the browser never asks a
// proxy about it, so this is refused by other means.
func TestRealSitesLocalhost(t *testing.T) {
	for _, host := range []string{"localhost", "127.0.0.1", "[::1]"} {
		t.Run(host, func(t *testing.T) {
			addresses := map[string][]string{"localhost": {"127.0.0.1", "::1"}, "127.0.0.1": {"127.0.0.1"}, "[::1]": {"::1"}}[host]
			// The pages come from a name that is not on the list, although its server is here too.
			testWays(t, []string{"localhost"}, "allowed.test", host, addresses)
		})
	}
}

// heard reports whether the browser asks the bridge for a host, which is what it does with a listed
// one. open makes the browser try.
func (r *real) heard(t *testing.T, host string, open func()) bool {
	t.Helper()
	seen := make(chan struct{})
	r.bridge.mu.Lock()
	r.bridge.checks[host] = seen
	r.bridge.mu.Unlock()
	defer func() {
		r.bridge.mu.Lock()
		delete(r.bridge.checks, host)
		r.bridge.mu.Unlock()
	}()
	open()
	select {
	case <-seen:
		return true
	case <-time.After(2 * time.Second):
		return false
	}
}

// Every way of writing a listed host is refused, and nothing else is. The browser itself says which host
// an address leads to.
func TestRealSitesSpellings(t *testing.T) {
	r := newReal(t)
	allowed := listen(t, allowedPages, "127.0.0.1")
	list := r.withList(t, []string{"banned.test", "xn--bcher-kva.test", "192.0.2.1", "2001:db8::1", "169.254.77.1"}, "http://localhost:"+allowed.port)
	d, _ := r.start(t)
	page, _ := d.tab("http://localhost:" + allowed.port + "/")
	// The browser navigates to the address, as for one that is typed or linked.
	tab, _ := d.tab("http://localhost:" + allowed.port + "/")
	ask := func(address string) func() {
		// What the address before has asked for has arrived by then.
		time.Sleep(300 * time.Millisecond)
		// The answer is not waited for: an address that nothing is at keeps the browser busy.
		return func() { _, _ = d.browser.call(tab, "Page.navigate", map[string]any{"url": address}, time.Second) }
	}
	host := func(address string) string {
		data, _ := json.Marshal(address)
		got := d.try(page, `new URL(`+string(data)+`).hostname`)
		name, _ := strconv.Unquote(got)
		return strings.Trim(name, "[]")
	}
	refused := []string{
		"http://banned.test/", "http://BANNED.Test/", "http://banned.test./", "https://banned.test/", "ws://banned.test/",
		"http://banned.test:8443/", "http://a.b.banned.test/", "http://%62anned.test/", "http://ｂａｎｎｅｄ。ｔｅｓｔ/",
		"http://user:password@banned.test/", `http://banned.test\@other.test/`, "http:////banned.test/",
		"http://bücher.test/", "http://BÜCHER.test/", "http://xn--bcher-kva.test/",
		"http://192.0.2.1/", "http://192.0.2.1./", "http://3221225985/", "http://0xc0.0.2.1/", "http://0300.0.2.1/", "http://192.0.513/",
		"http://１９２.0.2.1/", "http://[::ffff:192.0.2.1]/", "http://[2001:db8::1]/", "http://[2001:DB8:0:0:0:0:0:1]:81/",
		"http://169.254.77.1/",
	}
	for _, address := range refused {
		u, err := url.Parse(withoutPath(address))
		// What Go cannot read is refused too, so only what it reads tells something.
		if canonical := host(address); err == nil && !list.Refuses(u) {
			t.Errorf("the filter lets %s through (%s)", address, canonical)
		}
		if strings.HasPrefix(address, "ws:") {
			continue // not an address to navigate to: see the ways above
		}
		if strings.Contains(address, "169.254.") {
			continue // never asked of a proxy: see below
		}
		if canonical := host(address); !r.heard(t, canonical, ask(address)) {
			t.Errorf("%s (%s) was not refused", address, canonical)
		}
	}
	for _, address := range []string{"http://other.test/", "http://banned.test.other.test/", "http://notbanned.test/", "http://banned.testing.test/",
		"http://banned.test@other.test/", "http://192.0.2.10/", "http://[2001:db8::2]/", "http://bucher.test/"} {
		u, _ := url.Parse(address)
		if list.Refuses(u) {
			t.Errorf("the filter refuses %s", address)
		}
		if r.heard(t, host(address), ask(address)) {
			t.Errorf("%s was refused", address)
		}
	}
	// A link-local address is never asked of a proxy. The rule for resolving it is what refuses it.
	for _, address := range []string{"http://169.254.77.1/", "http://[::ffff:169.254.77.1]/", "http://[0:0:0:0:0:FFFF:a9fe:4d01]:81/"} {
		result := d.call(page, "Page.navigate", map[string]any{"url": address})
		if !strings.Contains(string(result), "ERR_NAME_NOT_RESOLVED") {
			t.Errorf("link-local %s: %s", address, result)
		}
	}
}

// With localhost on the list, every name and address of this computer is refused.
func TestRealSitesThisComputer(t *testing.T) {
	addresses := []string{"127.0.0.1", "::1"}
	_, others := thisComputer()
	for _, a := range others {
		// Only addresses that are not of a network outside: those of containers.
		if a.Is4() && netip.MustParsePrefix("172.16.0.0/12").Contains(a) {
			addresses = append(addresses, a.String())
			break
		}
	}
	for _, listed := range []bool{false, true} {
		t.Run(fmt.Sprint(listed), func(t *testing.T) {
			r := newReal(t)
			allowed := listen(t, allowedPages, "127.0.0.1")
			server := listen(t, refusedPages, addresses...)
			if listed {
				r.withList(t, []string{"localhost"})
			} else {
				r.withList(t, nil)
			}
			d, _ := r.start(t)
			page, _ := d.tab("http://allowed.test:" + allowed.port + "/")
			hosts := []string{"localhost", "LocalHost.", "a.localhost", "127.0.0.1", "127.1", "2130706433", "0x7f.0.0.1", "0177.0.0.1",
				"[::1]", "[0:0:0:0:0:0:0:1]", "[::ffff:127.0.0.1]", "0.0.0.0", "0", "[::]", "[::ffff:0.0.0.0]"}
			if len(addresses) > 2 {
				hosts = append(hosts, addresses[2])
			}
			if name, err := os.Hostname(); err == nil && listed {
				hosts = append(hosts, name)
			}
			var arrived []string
			for i, host := range hosts {
				path := "/" + strconv.Itoa(i)
				d.run(page, fmt.Sprintf(`fetch("http://%s:%s%s", {mode: "no-cors", signal: AbortSignal.timeout(3000)}).then(() => 1, () => 0)`, host, server.port, path))
				tab, _ := d.tab("http://allowed.test:" + allowed.port + "/")
				d.run(tab, fmt.Sprintf(`(() => { window.open("http://%s:%s%s-window", "_blank", "noopener"); new WebSocket("ws://%s:%s%s-socket"); location.href = "http://%s:%s%s-location"; return 1 })()`,
					host, server.port, path, host, server.port, path, host, server.port, path))
				time.Sleep(500 * time.Millisecond)
				if hits, _, _ := server.reached(); slices.ContainsFunc(hits, func(h string) bool {
					_, after, _ := strings.Cut(h, "/")
					return after == path[1:] || strings.HasPrefix(after, path[1:]+"-")
				}) {
					arrived = append(arrived, host)
				}
			}
			hits, connections, datagrams := server.reached()
			t.Logf("arrived: %q", arrived)
			if listed && (len(hits) > 0 || connections > 0 || datagrams > 0) {
				t.Errorf("this computer was reached: %d connections, %d datagrams, %q", connections, datagrams, hits)
			}
			if !listed && len(arrived) < 10 {
				t.Errorf("control: only %q arrive: %q", arrived, hits)
			}
		})
	}
}

// What a listed site has left in the profile, in the cache and in a service worker, is not shown, and a
// browser that agents use is started again with the new list.
func TestRealSitesStored(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Log("on Windows, a file that is still open would show here")
	}
	for _, sw := range []bool{false, true} {
		t.Run(fmt.Sprint("service worker ", sw), func(t *testing.T) {
			r := newReal(t)
			allowed := listen(t, allowedPages, "127.0.0.1")
			server := listen(t, refusedPages, "127.0.0.1")
			banned := "http://banned.test:" + server.port
			origin := "http://localhost:" + allowed.port
			r.withList(t, nil, origin, banned)
			d, a := r.start(t)
			page, _ := d.tab(banned + "/cached")
			d.run(page, `fetch("/cached.js").then((r) => r.text())`)
			if sw {
				d.run(page, `navigator.serviceWorker.register("/sw.js").then(() => navigator.serviceWorker.ready).then(() => 1)`)
				eventually(t, "the stored page", func() bool { return server.hit("/kept") })
			}
			// The page that was stored: by the service worker, or else in the cache.
			kept := map[bool]string{false: "/cached", true: "/kept"}[sw]
			read := func() (page1, script string) {
				tab, _ := d.tab(origin + "/")
				d.run(tab, `(() => { location.href = "`+banned+kept+`"; return 1 })()`)
				time.Sleep(time.Second)
				page1 = d.try(tab, `document.body.innerText`)
				other, _ := d.tab(origin + "/")
				script = d.try(other, `fetch("`+banned+`/cached.js", {cache: "force-cache"}).then((r) => r.text(), () => "refused")`)
				return page1, script
			}
			before := len(func() []string { hits, _, _ := server.reached(); return hits }())
			if got, _ := read(); !strings.Contains(got, "content of the refused site") {
				t.Fatalf("control: %s", got)
			}
			hits, _, _ := server.reached()
			t.Logf("control: %d requests for what was stored", len(hits)-before)
			r.withList(t, []string{"banned.test"}, origin, banned)
			r.bridge.CloseBrowsers()
			before = len(hits)
			// The same session works on, with a browser that has the list.
			a.conn.CloseNow()
			d, _ = r.start(t)
			got, script := read()
			if strings.Contains(got, "content of the refused site") || strings.Contains(script, "refused */") {
				t.Errorf("what was stored is still shown: %s, %s", got, script)
			}
			if hits, _, _ := server.reached(); len(hits) != before {
				t.Errorf("the refused site was asked again: %q", hits[before:])
			}
		})
	}
}

// A browser that does not use the list, as with a proxy that a policy or an extension chooses, is not
// given to an agent.
func TestRealSitesIgnored(t *testing.T) {
	r := newReal(t)
	r.withList(t, []string{"banned.test"})
	r.bridge.checking = 2 * time.Second
	// As a proxy that overrides the script would.
	r.bridge.extra = append(r.bridge.extra, "--proxy-pac-url=data:application/x-ns-proxy-autoconfig;base64,"+
		base64.StdEncoding.EncodeToString([]byte(`function FindProxyForURL() { return "DIRECT" }`)))
	a := dial(t, r.open("shop/api"))
	failed := failure(a.call("Browser.getVersion", "", ""))
	if !strings.Contains(failed, "does not use the list") {
		t.Errorf("got %q", failed)
	}
	if r.browser() != nil {
		t.Error("the browser is still there")
	}
	// The profile is free again.
	if used, err := r.p.InUse(r.profile.ID); used || err != nil {
		t.Error(used, err)
	}
}

// With chrome-devtools-mcp, as an agent uses it: a listed site is refused with a reason, the agent can go
// on after a link has led it to one, and a change of the list holds from its next command.
func TestRealSitesTools(t *testing.T) {
	r := newReal(t)
	web := listen(t, allowedPages, "127.0.0.1")
	server := listen(t, refusedPages, "127.0.0.1")
	origin := "http://localhost:" + web.port
	banned := "http://banned.test:" + server.port
	// The list as the app keeps it.
	grants := OpenGrants(r.p, func(string) (string, bool) { return "", false })
	r.bridge.config.Sites = grants.Sites
	ban(t, grants, "banned.test")
	r.withList(t, []string{"banned.test"})
	d := startDevtools(t, r, r.open("shop/api"))
	open := func(address string) (string, bool) {
		return d.try("navigate_page", map[string]any{"pageId": 1, "type": "url", "url": address})
	}
	d.call("navigate_page", map[string]any{"pageId": 1, "type": "url", "url": origin + "/first"})
	if text, _ := open(banned + "/navigate"); !strings.Contains(text, errSite.Error()) {
		t.Errorf("navigate: %s", text)
	}
	if text, ok := d.try("new_page", map[string]any{"url": banned + "/new"}); ok || !strings.Contains(text, errSite.Error()) {
		t.Errorf("new page: %v %s", ok, text)
	}
	// Followed by the page itself.
	text, _ := d.try("evaluate_script", map[string]any{"pageId": 1, "function": `() => { location.href = "` + banned + `/followed"; return 1 }`})
	t.Log("followed:", text)
	time.Sleep(time.Second)
	text, ok := d.try("take_snapshot", map[string]any{"pageId": 1})
	t.Log("snapshot:", ok, text)
	if strings.Contains(text, "content of the refused site") || strings.Contains(text, "FoxTerm, Settings") {
		t.Errorf("the agent reads the refused page: %s", text)
	}
	d.call("navigate_page", map[string]any{"pageId": 1, "type": "url", "url": origin + "/back-to-work"})
	if got := d.call("take_snapshot", map[string]any{"pageId": 1}); !strings.Contains(got, "allowed") {
		t.Error("the agent does not work on:", got)
	}
	if hits, connections, _ := server.reached(); connections != 0 {
		t.Errorf("the refused site was reached: %q", hits)
	}

	// The user takes the site off the list: it opens from the next command on.
	if err := grants.Unban("banned.test"); err != nil {
		t.Fatal(err)
	}
	r.withList(t, nil)
	r.bridge.CloseBrowsers()
	// The browser is another one, whose pages have other numbers. The tool says so.
	page := func() int {
		text, _ := d.try("list_pages", nil)
		m := regexp.MustCompile(`(\d+): .*\[selected\]`).FindStringSubmatch(text)
		if m == nil {
			t.Fatal("no page:", text)
		}
		n, _ := strconv.Atoi(m[1])
		return n
	}
	id := page()
	d.call("navigate_page", map[string]any{"pageId": id, "type": "url", "url": banned + "/now"})
	if !server.hit("/now") {
		t.Error("the site is still refused")
	}
	// And back on: the site is refused again, also if the page is in the cache now.
	ban(t, grants, "banned.test")
	r.withList(t, []string{"banned.test"})
	r.bridge.CloseBrowsers()
	id = page()
	text, _ = d.try("navigate_page", map[string]any{"pageId": id, "type": "url", "url": banned + "/now"})
	if !strings.Contains(text, errSite.Error()) {
		t.Errorf("after banning again: %s", text)
	}
	d.call("navigate_page", map[string]any{"pageId": id, "type": "url", "url": origin + "/last"})
}
