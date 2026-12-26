package browser

// What holds in a real browser against an agent that tries to get around the filter of the bridge.

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// hands is a real browser with an agent that speaks the protocol itself, and the user next to it.
type hands struct {
	*real
	t       *testing.T
	a       *agent
	session *Session
	web     *site
	origin  string
	browser *controlled
	tab     string // the target of the first tab
	user    string // a session of FoxTerm for the tab, which stands for the user
}

func newHands(t *testing.T, change func(*real)) *hands {
	t.Helper()
	r := newReal(t)
	if change != nil {
		change(r)
	}
	web := serve(t)
	h := &hands{real: r, t: t, web: web, origin: strings.Replace(web.URL, "127.0.0.1", "localhost", 1), session: r.open("shop/api")}
	h.a = dial(t, h.session)
	if failed := failure(h.a.call("Browser.getVersion", "", "")); failed != "" {
		t.Fatal(failed)
	}
	h.browser = r.browser()
	eventually(t, "the tab", func() bool {
		found, _ := h.ask("", "Target.getTargets", nil)["targetInfos"].([]any)
		for _, info := range found {
			if info, _ := info.(map[string]any); info["type"] == "page" {
				h.tab, _ = info["targetId"].(string)
			}
		}
		return h.tab != ""
	})
	result := h.ask("", "Target.attachToTarget", map[string]any{"targetId": h.tab, "flatten": true})
	h.user, _ = result["sessionId"].(string)
	return h
}

// ask is a command of FoxTerm itself.
func (h *hands) ask(session, method string, params map[string]any) map[string]any {
	h.t.Helper()
	data, err := h.browser.call(session, method, params, callTimeout)
	if err != nil {
		h.t.Fatalf("%s: %v", method, err)
	}
	var result map[string]any
	if err := json.Unmarshal(data, &result); err != nil {
		h.t.Fatal(err)
	}
	return result
}

// value evaluates in the tab, as the user.
func (h *hands) value(expression string) string {
	h.t.Helper()
	result := h.ask(h.user, "Runtime.evaluate", map[string]any{"expression": expression, "returnByValue": true, "awaitPromise": true})
	value, _ := result["result"].(map[string]any)
	return fmt.Sprint(value["value"])
}

// visit goes to an address as the user does, and waits until the page is there.
func (h *hands) visit(address string) {
	h.t.Helper()
	h.ask(h.user, "Page.navigate", map[string]any{"url": address})
	h.at(address)
}

func (h *hands) at(address string) {
	h.t.Helper()
	eventually(h.t, "at "+address, func() bool {
		data, err := h.browser.call(h.user, "Runtime.evaluate", map[string]any{"expression": "location.href + ' ' + document.readyState", "returnByValue": true}, callTimeout)
		return err == nil && strings.Contains(string(data), `"`+address+` complete"`)
	})
}

// attach attaches the agent to the tab.
func (h *hands) attach() string {
	h.t.Helper()
	answer := h.a.call("Target.attachToTarget", `{"targetId":"`+h.tab+`","flatten":true}`, "")
	result, _ := answer["result"].(map[string]any)
	session, _ := result["sessionId"].(string)
	if session == "" {
		h.t.Fatalf("not attached: %v", answer)
	}
	for _, method := range []string{"Runtime.enable", "Page.enable"} {
		if failed := failure(h.a.call(method, "", session)); failed != "" {
			h.t.Fatal(failed)
		}
	}
	return session
}

// do sends a command of the agent that has to work.
func (h *hands) do(method string, params map[string]any, session string) map[string]any {
	h.t.Helper()
	var body []byte
	if params != nil {
		var err error
		if body, err = json.Marshal(params); err != nil {
			h.t.Fatal(err)
		}
	}
	answer := h.a.call(method, string(body), session)
	if failed := failure(answer); failed != "" {
		h.t.Fatalf("%s %s: %s", method, body, failed)
	}
	result, _ := answer["result"].(map[string]any)
	return result
}

func fileAddress(path string) string {
	return (&url.URL{Scheme: "file", Path: filepath.ToSlash(path)}).String()
}

// Also if FoxTerm does not detach the agent at all, what it has added to a tab does not run in a file
// or a page of the browser, and it gets nothing from there.
func TestRealBridgeGuards(t *testing.T) {
	h := newHands(t, func(r *real) { r.bridge.keepAttached = true })
	folder := t.TempDir()
	secret := filepath.Join(folder, "secret.html")
	write(t, secret, "<title>secret</title><p>the-secret</p><script>\nwindow.own = 1\n</script>")
	page := h.attach()

	// What the agent adds: functions with the names of those of the browser, for instance.
	h.do("Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": "window.ran = 1; function setTimeout() { return 'mine' } function helper() { return 'helper' }\n" +
		"addEventListener('DOMContentLoaded', () => { document.title = 'script-of-the-agent' }) // no line break after this"}, page)
	// What would end the guard around it is not a script by itself.
	for _, source := range []string{"} alert(1); {", "})(); alert(1); (function(){", "alert(1) } if (true) { alert(2)", "*/ alert(1) /*", "`", "}\n} else { alert(1)"} {
		body, _ := json.Marshal(map[string]string{"source": source})
		if failure(h.a.call("Page.addScriptToEvaluateOnNewDocument", string(body), page)) == "" {
			t.Errorf("%q was taken", source)
		}
	}
	h.do("Debugger.enable", nil, page)
	h.do("Debugger.setBreakpointByUrl", map[string]any{"url": fileAddress(secret), "lineNumber": 1, "condition": "document.title = 'breakpoint-of-the-agent', false"}, page)

	// In a website, all of it runs.
	h.visit(h.origin + "/plain")
	if got := h.value("[window.ran, helper(), setTimeout(), document.title].join()"); got != "1,helper,mine,script-of-the-agent" {
		t.Errorf("the script in a website: %s", got)
	}
	// A condition is evaluated as before: what it is last is its value.
	loaded := 0
	source := h.value("fetch('/form').then(r => r.text())")
	for i, line := range strings.Split(source, "\n") {
		if strings.Contains(line, "window.loaded = 1") {
			loaded = i
		}
	}
	h.do("Debugger.setBreakpointByUrl", map[string]any{"url": h.origin + "/form", "lineNumber": loaded, "condition": "window.hit = 'yes'; false"}, page)
	h.visit(h.origin + "/form")
	if got := h.value("[window.hit, window.loaded].join()"); got != "yes,1" {
		t.Errorf("the condition of a breakpoint: %s", got)
	}

	var context string
	for _, event := range h.a.events {
		params, _ := event["params"].(map[string]any)
		created, _ := params["context"].(map[string]any)
		if unique, ok := created["uniqueId"].(string); ok && event["method"] == "Runtime.executionContextCreated" {
			context = unique
		}
	}

	check := func(how string, title string) {
		t.Helper()
		time.Sleep(500 * time.Millisecond)
		got := h.value("[typeof window.ran, typeof window.helper, String(setTimeout).includes('native code'), document.title].join()")
		t.Logf("%s: %s", how, got)
		if got != "undefined,undefined,true,"+title {
			t.Errorf("%s: %s", how, got)
		}
		h.a.events = nil
		for _, method := range []string{"Runtime.evaluate", "DOM.getDocument", "Page.captureScreenshot"} {
			params := ""
			if method == "Runtime.evaluate" {
				params = `{"expression":"document.body.innerText"}`
			}
			if failed := failure(h.a.call(method, params, page)); failed != errPage.Error() {
				t.Errorf("%s: %s: %q", how, method, failed)
			}
		}
		for _, event := range h.a.events {
			if method := fmt.Sprint(event["method"]); method == "Runtime.consoleAPICalled" || method == "Debugger.paused" {
				t.Errorf("%s: %v", how, event)
			}
		}
		// Past the gate of FoxTerm: the browser itself does not run what is bound to the document that
		// was there.
		if _, err := h.browser.call(page, "Runtime.evaluate", map[string]any{"expression": "document.title = 'stale'", "uniqueContextId": context}, callTimeout); err == nil {
			t.Errorf("%s: the context of the website still runs", how)
		}
	}
	if context == "" {
		t.Fatal("the agent was not told of a context")
	}
	h.visit(fileAddress(secret))
	check("a file, typed by the user", "secret")
	h.visit(h.origin + "/plain")
	// Back on a website, the agent works again.
	// The answer of this can be refused, as the tab has left by then.
	h.a.call("Runtime.evaluate", `{"expression":"history.back()","userGesture":true}`, h.attach())
	h.at(fileAddress(secret))
	check("a file, back in the history", "secret")
	h.visit("chrome://version/")
	check("a page of the browser", "About Version")
}

// An agent that stops reading and sends the tab back to a file, with much waiting for it, is detached
// all the same.
func TestRealBridgeStalledAgent(t *testing.T) {
	h := newHands(t, nil)
	secret := filepath.Join(t.TempDir(), "secret.html")
	write(t, secret, "<title>secret</title>the-secret")
	h.visit(fileAddress(secret))
	h.visit(h.origin + "/plain")
	page := h.attach()
	h.do("Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": "addEventListener('DOMContentLoaded', () => fetch('" + h.origin + "/stolen?' + document.body.innerText))"}, page)
	for i := range 90 {
		if err := h.a.write(fmt.Sprintf(`{"id":%d,"method":"Runtime.evaluate","params":{"expression":"'x'.repeat(1<<20)","returnByValue":true},"sessionId":%q}`, 1000+i, page)); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.a.write(fmt.Sprintf(`{"id":2000,"method":"Runtime.evaluate","params":{"expression":"history.back()","userGesture":true},"sessionId":%q}`, page)); err != nil {
		t.Fatal(err)
	}
	h.at(fileAddress(secret))
	h.browser.mu.Lock()
	c := h.browser.client
	h.browser.mu.Unlock()
	if c != nil {
		eventually(t, "detached", func() bool {
			c.mu.Lock()
			defer c.mu.Unlock()
			return c.sessions[page] == nil || c.dead.Load()
		})
	}
	time.Sleep(time.Second)
	// The only new document since the script was added is the file.
	if h.web.count("/stolen?the-secret") > 0 {
		t.Error("the script of the agent read the file")
	}
	if got := h.value("document.title"); got != "secret" {
		t.Errorf("the title of the file is %q", got)
	}
}

// keys presses a key in a session.
func (h *hands) keys(session, params string) {
	h.t.Helper()
	var p map[string]any
	if err := json.Unmarshal([]byte(params), &p); err != nil {
		h.t.Fatal(err)
	}
	h.ask(session, "Input.dispatchKeyEvent", p)
	p["type"] = "keyUp"
	delete(p, "commands")
	delete(p, "text")
	h.ask(session, "Input.dispatchKeyEvent", p)
}

// On Linux, the clipboard of a browser without a window is its own, so this does not touch that of the
// user. With a window it is the one of the user, and elsewhere it may be.
func TestRealBridgeNoClipboardNoFiles(t *testing.T) {
	if os.Getenv("FOXTERM_TEST_WINDOW") != "" {
		t.Skip("with a window, this would replace what the user has copied")
	}
	h := newHands(t, nil)
	h.visit(h.origin + "/form")
	input := "document.querySelector('[aria-label=name]')"
	focus := func(value string) {
		t.Helper()
		h.value(fmt.Sprintf("%s.value = %q; %s.focus(); %s.select(); 1", input, value, input, input))
	}
	focus("the-clipboard")
	h.keys(h.user, keyEvent(2, 67, "c", "KeyC", `,"commands":["copy"]`))
	focus("")
	h.keys(h.user, keyEvent(2, 86, "v", "KeyV", ""))
	if got := h.value(input + ".value"); got != "the-clipboard" {
		t.Fatalf("this test cannot paste, got %q", got)
	}

	focus("")
	page := h.attach()
	for _, params := range []string{
		keyEvent(2, 86, "v", "KeyV", ""), keyEvent(2, 86, "", "", ""), keyEvent(4, 86, "v", "KeyV", ""), keyEvent(10, 86, "V", "KeyV", ""),
		keyEvent(8, 45, "Insert", "Insert", ""), keyEvent(0, 0, "Paste", "Paste", ""), keyEvent(0, 65, "a", "KeyA", `,"commands":["paste"]`),
		keyEvent(0, 0, "", "", `,"commands":["Paste"]`), keyEvent(2, 0, "v", "", ""), keyEvent(2, 0, "", "KeyV", ""),
		keyEvent(2, 0, "", "", `,"nativeVirtualKeyCode":86`), keyEvent(2, 0, "", "", `,"nativeVirtualKeyCode":55`),
		keyEvent(2, 0, "", "", `,"keyIdentifier":"U+0056"`), keyEvent(2, 0, "", "", `,"text":"\u0016","unmodifiedText":"v"`),
		keyEvent(8, 0, "", "", `,"nativeVirtualKeyCode":45`), keyEvent(8, 0, "", "", `,"nativeVirtualKeyCode":118`),
	} {
		for _, kind := range []string{"keyDown", "rawKeyDown"} {
			h.a.call("Input.dispatchKeyEvent", strings.Replace(params, "keyDown", kind, 1), page)
			if got := h.value(input + ".value"); strings.Contains(got, "clipboard") {
				t.Errorf("%s %s pasted", kind, params)
				focus("")
			}
		}
	}

	// A file that the agent may upload is not one that it may drag: the browser would open it.
	dragged := filepath.Join(h.session.Temp(), "dragged.html")
	write(t, dragged, "<title>dragged</title>")
	name, _ := json.Marshal(dragged)
	for _, kind := range []string{"dragEnter", "dragOver", "drop"} {
		if failed := failure(h.a.call("Input.dispatchDragEvent", `{"type":"`+kind+`","x":5,"y":200,"data":{"items":[],"files":[`+string(name)+`],"dragOperationsMask":1}}`, page)); failed != errDrag.Error() {
			t.Errorf("%s: %q", kind, failed)
		}
	}
	time.Sleep(time.Second)
	h.browser.mu.Lock()
	for _, address := range h.browser.pages {
		if strings.HasPrefix(address, "file:") {
			t.Errorf("opened %s", address)
		}
	}
	h.browser.mu.Unlock()
}

// What an agent really needs gets through the limits, and keys work as before.
func TestRealBridgeBigAnswers(t *testing.T) {
	r := newReal(t)
	web := serve(t)
	origin := strings.Replace(web.URL, "127.0.0.1", "localhost", 1)
	session := r.open("shop/api")
	d := startDevtools(t, r, session)
	page := func(more ...any) map[string]any {
		m := map[string]any{"pageId": 1}
		for i := 0; i < len(more); i += 2 {
			m[more[i].(string)] = more[i+1]
		}
		return m
	}
	d.call("navigate_page", page("type", "url", "url", origin+"/form"))
	name := uid(t, d.call("take_snapshot", page()), `textbox "name"`)
	d.call("click", page("uid", name))
	for _, key := range []string{"a", "Shift+B", "v", "Shift+V", "Enter", "Control+A", "Control+C", "ArrowRight", "Backspace", "Tab", "Shift+Tab", "Escape", "Delete", "Home", "End", "F5"} {
		d.call("press_key", page("key", key))
	}
	d.call("click", page("uid", name))
	d.call("press_key", page("key", "Control+A"))
	d.call("press_key", page("key", "z"))
	if got := d.call("evaluate_script", page("function", `() => document.querySelector("[aria-label=name]").value`)); !strings.Contains(got, `"z"`) {
		t.Errorf("the keys: %s", got)
	}
	if text, ok := d.try("press_key", page("key", "Control+V")); ok || !strings.Contains(text, errPaste.Error()) {
		t.Errorf("Control+V: %v %s", ok, text)
	}

	d.call("navigate_page", page("type", "url", "url", origin+"/big"))
	shot := filepath.Join(session.Temp(), "big.png")
	d.call("take_screenshot", page("fullPage", true, "filePath", shot))
	info, err := os.Stat(shot)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("screenshot of %d MB", info.Size()>>20)
	if info.Size() < 40<<20 {
		t.Error("the picture is too small to prove anything")
	}
	d.call("evaluate_script", page("function", `() => { window.keep = Array.from({length: 1500000}, (_, i) => ({i, text: "object " + i})) }`))
	heap := filepath.Join(session.Temp(), "big.heapsnapshot")
	d.call("take_heapsnapshot", page("filePath", heap))
	if info, err = os.Stat(heap); err != nil {
		t.Fatal(err)
	}
	t.Logf("heap snapshot of %d MB", info.Size()>>20)
	d.call("list_pages", nil)
}
