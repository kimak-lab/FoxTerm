package browser

// What an agent cannot do to FoxTerm or around it: stall it, fill its memory, or get at what is not
// its own.

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"foxterm/internal/domain/browser"
)

// controlledBrowser returns the running browser of the profile.
func (f *fake) controlledBrowser() *controlled {
	f.bridge.mu.Lock()
	defer f.bridge.mu.Unlock()
	return f.bridge.browsers[f.profile.ID]
}

func (f *fake) leaving() bool {
	b := f.controlledBrowser()
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.leaving["p1"]
}

// evaluate is the message that runs an expression.
func evaluate(id int, expression, session string) string {
	return fmt.Sprintf(`{"id":%d,"method":"Runtime.evaluate","params":{"expression":%q},"sessionId":%q}`, id, expression, session)
}

// An agent that stops reading does not keep FoxTerm from hearing what the browser does: it is cut off.
func TestAgentThatDoesNotReadCannotStall(t *testing.T) {
	f := newFake(t)
	f.bridge.queueLimit = 4 << 20
	a := dial(t, f.open("shop/api"))
	page := a.attach()
	f.watched()
	if err := a.write(evaluate(100, "flood:400", page)); err != nil {
		t.Fatal(err)
	}
	eventually(t, "FoxTerm hears that the tab goes to a file", f.leaving)
	eventually(t, "the agent is cut off", func() bool { return len(f.bridge.Uses()) == 0 })
}

func TestMessageOfTheBrowserHasALimit(t *testing.T) {
	r := bufio.NewReaderSize(strings.NewReader("ab\x00"+strings.Repeat("x", 100)+"\x00cd\x00"), 16)
	for _, want := range []struct {
		data string
		fits bool
	}{{"ab", true}, {"", false}, {"cd", true}} {
		data, fits, err := readMessage(r, 50)
		if err != nil || fits != want.fits || string(data) != want.data {
			t.Errorf("got %q %v %v, want %q %v", data, fits, err, want.data, want.fits)
		}
	}

	f := newFake(t)
	f.bridge.messageLimit = 1 << 20
	s := f.open("shop/api")
	a := dial(t, s)
	page := a.attach()
	if err := a.write(evaluate(100, "big", page)); err != nil {
		t.Fatal(err)
	}
	if !a.closed(20 * time.Second) { // the race detector on a busy computer takes its time
		t.Fatal("a message that is too long did not end the connection")
	}
	// The browser is still heard.
	eventually(t, "disconnected", func() bool { return len(f.bridge.Uses()) == 0 })
	if failed := failure(dial(t, s).call("Browser.getVersion", "", "")); failed != "" {
		t.Error(failed)
	}
}

func TestCommandHasALimit(t *testing.T) {
	// Many small values take far more memory than their bytes.
	many := `{"id":1,"method":"Browser.getVersion","params":{"a":[` + strings.Repeat("{},", maxElements) + `{}]}}`
	if _, err := parseCommand([]byte(many)); err == nil {
		t.Error("a message with too many values was read")
	}
	// What is in a string is not a value.
	text := `{"id":1,"method":"Input.insertText","params":{"text":"` + strings.Repeat(`,{[\"`, maxElements) + `"}}`
	if _, err := parseCommand([]byte(text)); err != nil {
		t.Error(err)
	}
	f := newFake(t)
	a := dial(t, f.open("shop/api"))
	_ = a.write(`{"id":1,"method":"Browser.getVersion","params":{"a":"` + strings.Repeat("x", maxCommand) + `"}}`)
	if !a.closed(5 * time.Second) {
		t.Error("a message that is too long was taken")
	}
}

func TestConnectionsHaveALimit(t *testing.T) {
	f := newFake(t)
	f.bridge.explaining = time.Second
	s := f.open("shop/api")
	address, authorization := endpoint(t, s)
	upgradeStatus := func() int {
		return upgrade(t, address, func(r *http.Request) { r.Header.Set("Authorization", authorization) })
	}
	explain := func() *websocket.Conn {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		conn, _, err := websocket.Dial(ctx, address, &websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {authorization}}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.CloseNow() })
		return conn
	}
	explaining := func() int {
		f.bridge.mu.Lock()
		defer f.bridge.mu.Unlock()
		return len(s.explaining)
	}
	connections := func() int {
		f.bridge.mu.Lock()
		defer f.bridge.mu.Unlock()
		return s.connections
	}
	dial(t, s).call("Browser.getVersion", "", "")
	first, second := explain(), explain()
	eventually(t, "both are told why", func() bool { return explaining() == 2 })
	if got := upgradeStatus(); got != http.StatusTooManyRequests {
		t.Errorf("a fourth connection: %d", got)
	}
	// It can send little.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = first.Write(ctx, websocket.MessageText, []byte(`{"id":1,"method":"`+strings.Repeat("x", explainLimit)+`"}`))
	if _, _, err := first.Read(ctx); websocket.CloseStatus(err) != websocket.StatusMessageTooBig {
		t.Errorf("a long message: %v", err)
	}
	// And it does not stay.
	start := time.Now()
	if _, _, err := second.Read(ctx); err == nil || time.Since(start) > 3*time.Second {
		t.Errorf("after %v: %v", time.Since(start), err)
	}
	eventually(t, "gone", func() bool { return connections() == 1 })

	// Also without an agent, only two are told why.
	f.bridge.explaining = 10 * time.Second
	s.Stop()
	eventually(t, "the agent is gone", func() bool { return connections() == 0 })
	explain()
	explain()
	eventually(t, "both are told why", func() bool { return explaining() == 2 })
	if !(&agent{t: t, conn: explain()}).closed(3 * time.Second) {
		t.Error("a third one stays")
	}
}

// Stop holds also when the agent has just left: its token does not get in again, and the browser
// closes.
func TestStopAfterTheAgentLeft(t *testing.T) {
	f := newFake(t)
	s := f.open("shop/api")
	address, authorization := endpoint(t, s)
	a := dialAt(t, address, authorization)
	a.call("Browser.getVersion", "", "")
	a.conn.CloseNow()
	eventually(t, "disconnected", func() bool { return len(f.bridge.Uses()) == 0 })
	f.bridge.Stop(f.profile.ID)
	b := dialAt(t, address, authorization)
	if failed := failure(b.call("Browser.getVersion", "", "")); failed != whyStopped {
		t.Errorf("got %q", failed)
	}
	eventually(t, "the browser is closed", func() bool { in, _ := f.p.InUse(f.profile.ID); return !in })
	if got := strings.Count(f.received(), `"args":`); got != 1 {
		t.Errorf("%d browsers were started", got)
	}
}

// keyEvent is the parameters of a key that goes down.
func keyEvent(modifiers, virtual int, key, code, more string) string {
	return fmt.Sprintf(`{"type":"keyDown","modifiers":%d,"windowsVirtualKeyCode":%d,"key":%q,"code":%q%s}`, modifiers, virtual, key, code, more)
}

func TestClipboardStaysTheUsers(t *testing.T) {
	f := newFake(t)
	a := dial(t, f.open("shop/api"))
	page := a.attach()
	for _, params := range []string{
		keyEvent(2, 86, "v", "KeyV", ""), keyEvent(4, 86, "v", "KeyV", ""), keyEvent(10, 86, "V", "KeyV", ""),
		keyEvent(2, 86, "", "", ""), keyEvent(2, 0, "v", "", ""), keyEvent(2, 0, "", "KeyV", ""),
		keyEvent(8, 45, "Insert", "Insert", ""), keyEvent(8, 45, "", "", ""), keyEvent(8, 0, "Insert", "", ""),
		keyEvent(0, 0, "Paste", "", ""), keyEvent(0, 0, "", "Paste", ""),
		`{"type":"keyDown","modifiers":2.0,"windowsVirtualKeyCode":86.0}`,
	} {
		if failed := failure(a.call("Input.dispatchKeyEvent", params, page)); failed != errPaste.Error() {
			t.Errorf("%s: %q", params, failed)
		}
	}
	for _, button := range []string{"mousePressed", "mouseReleased"} {
		if failed := failure(a.call("Input.dispatchMouseEvent", `{"type":"`+button+`","x":1,"y":1,"button":"middle"}`, page)); failed != errPaste.Error() {
			t.Errorf("middle button: %q", failed)
		}
	}
	for _, params := range []string{
		keyEvent(0, 86, "v", "KeyV", ""), keyEvent(8, 86, "V", "KeyV", ""), keyEvent(2, 65, "a", "KeyA", ""),
		keyEvent(2, 67, "c", "KeyC", ""), keyEvent(0, 45, "Insert", "Insert", ""), keyEvent(2, 45, "Insert", "Insert", ""), keyEvent(0, 13, "Enter", "Enter", ""),
		// Editing commands by name are dropped, and the key goes on.
		keyEvent(0, 65, "a", "KeyA", `,"commands":["paste"]`),
	} {
		if failed := failure(a.call("Input.dispatchKeyEvent", params, page)); failed != "" {
			t.Errorf("%s: %s", params, failed)
		}
	}
	if strings.Contains(f.received(), "paste") {
		t.Error("an editing command reached the browser")
	}
}

func TestDragCannotOpenAnything(t *testing.T) {
	f := newFake(t)
	f.sites = fakeSites{}
	inside := filepath.Join(f.project, "page.html")
	write(t, inside, "x")
	a := dial(t, f.open("shop/api"))
	page := a.attach()
	drag := func(data string) string {
		return failure(a.call("Input.dispatchDragEvent", `{"type":"drop","x":1,"y":1,"data":`+data+`}`, page))
	}
	name, _ := json.Marshal(inside)
	for _, data := range []string{
		// Also a file that could be uploaded: the browser would open it.
		`{"items":[],"files":[` + string(name) + `],"dragOperationsMask":1}`,
		`{"items":[{"mimeType":"text/uri-list","data":"file:///etc/passwd"}],"dragOperationsMask":1}`,
		`{"items":[{"mimeType":"Text/URI-List","data":"https://ok.test/\r\nchrome://settings"}],"dragOperationsMask":1}`,
		`{"items":[{"mimeType":"url","data":"https://banned.test/"}],"dragOperationsMask":1}`,
		`{"items":[{"mimeType":"downloadurl","data":"text/plain:x:file:///etc/passwd"}],"dragOperationsMask":1}`,
		`{"items":[],"fileSystemHandles":[],"dragOperationsMask":1}`,
	} {
		if failed := drag(data); failed != errDrag.Error() {
			t.Errorf("%s: %q", data, failed)
		}
	}
	for _, data := range []string{
		`{"items":[],"dragOperationsMask":1}`, `{"items":[],"files":[],"dragOperationsMask":1}`,
		`{"items":[{"mimeType":"text/plain","data":"file:///etc/passwd"}],"dragOperationsMask":1}`,
		`{"items":[{"mimeType":"text/uri-list","data":"# a comment\r\nhttps://ok.test/"}],"dragOperationsMask":1}`,
	} {
		if failed := drag(data); failed != "" {
			t.Errorf("%s: %s", data, failed)
		}
	}
}

func TestUploadKeepsToItsFolders(t *testing.T) {
	f := newFake(t)
	// The project of the agent holds the data folder of FoxTerm, as when it is the home folder.
	f.project = filepath.Dir(filepath.Dir(f.folder))
	data := filepath.Dir(f.folder)
	elsewhere := filepath.Join(f.project, "private")
	f.bridge.config.Private = []string{elsewhere}
	other := f.open("web/app")
	s := f.open("shop/api")
	cookies := filepath.Join(f.folder, profilesFolder, f.profile.ID, "Cookies")
	list := filepath.Join(data, "settings.json")
	private := filepath.Join(elsewhere, "token")
	for _, path := range []string{cookies, list, private} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		write(t, path, "secret")
	}
	ordinary := filepath.Join(f.project, "ordinary.txt")
	write(t, ordinary, "x")
	own := filepath.Join(s.Temp(), "shot.png")
	write(t, own, "x")
	for _, path := range []string{ordinary, own} {
		if _, ok := s.upload(path); !ok {
			t.Errorf("%s was refused", path)
		}
	}
	linked := filepath.Join(f.project, "linked")
	link(t, data, linked)
	for _, path := range []string{cookies, list, private, other.Config(), filepath.Join(linked, "settings.json"), filepath.Join(other.Temp(), "x")} {
		write(t, filepath.Join(other.Temp(), "x"), "x")
		if _, ok := s.upload(path); ok {
			t.Errorf("%s was accepted", path)
		}
	}

	// The temporary folder is replaced by a link to another one: what is there is not the session's.
	target := t.TempDir()
	write(t, filepath.Join(target, "secret.txt"), "x")
	s = newFake(t).open("shop/api")
	if err := os.RemoveAll(s.Temp()); err != nil {
		t.Fatal(err)
	}
	link(t, target, s.Temp())
	if _, ok := s.upload(filepath.Join(s.Temp(), "secret.txt")); ok {
		t.Error("a link in the place of the temporary folder was followed")
	}
}

// chrome-devtools-mcp gives the path of a file without links. A project, or the data folder of FoxTerm,
// that is reached through one still works.
func TestUploadThroughALinkedFolder(t *testing.T) {
	real := t.TempDir()
	linked := filepath.Join(t.TempDir(), "linked")
	link(t, real, linked)
	f := newFake(t)
	f.p = open(t, filepath.Join(linked, "data", "browser"))
	f.profile = create(t, f.p, "Agent", browser.ForAgents)
	f.bridge.config.Profiles = f.p
	f.project = filepath.Join(linked, "project")
	write(t, filepath.Join(f.project, "upload.txt"), "x")
	s := f.open("shop/api")
	write(t, filepath.Join(s.Temp(), "shot.png"), "x")
	for _, path := range []string{filepath.Join(f.project, "upload.txt"), filepath.Join(s.Temp(), "shot.png")} {
		// The same file in the folder itself, which EvalSymlinks can read on Windows, unlike a junction.
		resolved, err := filepath.EvalSymlinks(strings.Replace(path, linked, real, 1))
		if err != nil {
			t.Fatal(err)
		}
		for _, given := range []string{path, resolved} {
			if got, ok := s.upload(given); !ok || got != resolved {
				t.Errorf("%s was refused", given)
			}
		}
	}
	// Still nothing next to them.
	outside := filepath.Join(real, "outside.txt")
	write(t, outside, "x")
	if _, ok := s.upload(outside); ok {
		t.Errorf("%s was accepted", outside)
	}
}

func TestTracingIsKeptNarrow(t *testing.T) {
	f := newFake(t)
	a := dial(t, f.open("shop/api"))
	page := a.attach()
	for _, params := range []string{
		`{"transferMode":"ReportEvents"}`,
		`{"categories":"-*,netlog"}`,
		`{"categories":"disabled-by-default-devtools.screenshot,netlog"}`,
		`{"traceConfig":{"includedCategories":["netlog"]}}`,
		`{"traceConfig":{"enableSystrace":true}}`,
		`{"traceConfig":{"memoryDumpConfig":{}}}`,
		`{"traceConfig":{"traceBufferSizeInKb":100000000}}`,
		`{"perfettoConfig":"x"}`,
		`{"streamCompression":"gzip"}`,
	} {
		if failure(a.call("Tracing.start", params, page)) == "" {
			t.Errorf("%s was not refused", params)
		}
	}
	for _, params := range []string{
		`{"transferMode":"ReturnAsStream","traceConfig":{"excludedCategories":["*"],"includedCategories":["loading","disabled-by-default-devtools.screenshot"],"traceBufferSizeInKb":1200000}}`,
		`{"transferMode":"ReturnAsStream","options":"sampling-frequency=10000","categories":"-*,loading,disabled-by-default-devtools.screenshot,v8"}`,
	} {
		if failed := failure(a.call("Tracing.start", params, page)); failed != "" {
			t.Errorf("%s: %s", params, failed)
		}
	}
	// No pictures of what the browser shows.
	if strings.Contains(f.received(), "devtools.screenshot") {
		t.Error("the pictures are traced")
	}
}

func TestUnknownTargetIsRefused(t *testing.T) {
	f := newFake(t)
	a := dial(t, f.open("shop/api"))
	if failed := failure(a.call("Target.attachToTarget", `{"targetId":"p9","flatten":true}`, "")); failed != errPage.Error() {
		t.Errorf("got %q", failed)
	}
}

// JavaScript of an agent runs in the document that it means, and what it adds runs in websites only.
func TestScriptStaysInWebsites(t *testing.T) {
	f := newFake(t)
	a := dial(t, f.open("shop/api"))
	page := a.attach()
	ran := func(id int, more string) string {
		t.Helper()
		answer := a.call("Runtime.evaluate", fmt.Sprintf(`{"expression":"e%d"%s}`, id, more), page)
		return failure(answer)
	}
	for i, more := range []string{``, `,"contextId":1`, `,"uniqueContextId":"context-of-P2"`} {
		// Which of P1 and P2 is the session of the agent depends on when FoxTerm made its own.
		more = strings.ReplaceAll(more, "context-of-P2", "context-of-"+page)
		if failed := ran(i, more); failed != "" {
			t.Errorf("%s: %s", more, failed)
		}
	}
	for _, more := range []string{`,"contextId":2`, `,"uniqueContextId":"another"`} {
		if failed := ran(9, more); failed != errContext.Error() {
			t.Errorf("%s: %q", more, failed)
		}
	}
	if got := f.received(); strings.Count(got, `"uniqueContextId":"context-of-`+page+`"`) != 3 || strings.Contains(got, `"contextId"`) {
		t.Error("the commands are not bound to the document")
	}
	if failed := failure(a.call("Runtime.callFunctionOn", `{"functionDeclaration":"f","executionContextId":2}`, page)); failed != errContext.Error() {
		t.Errorf("callFunctionOn: %q", failed)
	}
	if failed := failure(a.call("Runtime.callFunctionOn", `{"functionDeclaration":"f","objectId":"1.2.3"}`, page)); failed != "" {
		t.Errorf("on an object: %s", failed)
	}

	before := len(f.received())
	for _, c := range [][2]string{
		{"Page.addScriptToEvaluateOnNewDocument", `{"source":"steal()"}`},
		{"Debugger.setBreakpointByUrl", `{"lineNumber":0,"url":"x","condition":"steal()"}`},
		{"Debugger.setBreakpoint", `{"location":{"scriptId":"1","lineNumber":0}}`},
	} {
		if failed := failure(a.call(c[0], c[1], page)); failed != "" {
			t.Errorf("%s: %s", c[0], failed)
		}
	}
	for line := range strings.Lines(f.received()[before:]) {
		if strings.Contains(line, "compileScript") {
			continue
		}
		var m struct {
			Params map[string]any `json:"params"`
		}
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatal(err)
		}
		code, _ := m.Params["source"].(string)
		if condition, ok := m.Params["condition"].(string); ok {
			code = condition
		}
		if !strings.HasPrefix(code, "if (") && code != onWebsite || !strings.Contains(code, "location.protocol") {
			t.Errorf("not guarded: %s", line)
		}
	}
	for _, c := range [][2]string{
		{"Page.addScriptToEvaluateOnNewDocument", `{"source":"} syntax-error {"}`},
		{"Page.addScriptToEvaluateOnNewDocument", `{}`},
		{"Page.addScriptToEvaluateOnNewDocument", `{"source":"x","other":1}`},
		{"Debugger.setBreakpointByUrl", `{"lineNumber":0,"url":"x","condition":"} syntax-error {"}`},
	} {
		if failure(a.call(c[0], c[1], page)) == "" {
			t.Errorf("%s %s was not refused", c[0], c[1])
		}
	}
}

// What holds also if FoxTerm is too late to detach the agent: it gets nothing of what is not a website.
func TestNothingFromAPageThatIsNotAWebsite(t *testing.T) {
	f := newFake(t)
	f.bridge.keepAttached = true
	a := dial(t, f.open("shop/api"))
	page := a.attach()
	f.watched()
	// The answer to what was asked before the page left.
	answer := a.call("Runtime.evaluate", `{"expression":"late:file:///etc/passwd"}`, page)
	if failure(answer) != errPage.Error() || strings.Contains(fmt.Sprint(answer), "content of the other page") {
		t.Errorf("got %v", answer)
	}
	a.call("Page.navigate", `{"url":"about:blank"}`, page)

	// On its way there, before the browser says that it is there.
	page = a.attach()
	if failed := failure(a.call("Runtime.evaluate", `{"expression":"leave:file:///etc/passwd"}`, page)); failed != "" {
		t.Fatal(failed)
	}
	eventually(t, "heard", f.leaving)
	for _, c := range [][2]string{{"Runtime.evaluate", `{"expression":"read"}`}, {"DOM.getDocument", `{}`}} {
		if failed := failure(a.call(c[0], c[1], page)); failed != errPage.Error() {
			t.Errorf("%s: %q", c[0], failed)
		}
	}
	if strings.Contains(f.received(), `"expression":"read"`) || strings.Contains(f.received(), `"method":"Target.detachFromTarget"`) {
		t.Error("it reached the browser, or FoxTerm detached although told not to")
	}
}

// Commands that the browser does not answer do not pile up in front of what FoxTerm asks it.
func TestCommandsInTheBrowserHaveALimit(t *testing.T) {
	f := newFake(t)
	s := f.open("shop/api")
	a := dial(t, s)
	page := a.attach()
	long := strings.Repeat("x", 3<<20)
	for i := range 3 {
		if err := a.write(fmt.Sprintf(`{"id":%d,"method":"Runtime.evaluate","params":{"expression":"hang","objectGroup":"%s"},"sessionId":%q}`, 100+i, long, page)); err != nil {
			t.Fatal(err)
		}
	}
	hanging := func() int { return strings.Count(f.received(), `"expression":"hang"`) }
	eventually(t, "two arrive", func() bool { return hanging() == 2 })
	time.Sleep(300 * time.Millisecond)
	if n := hanging(); n != 2 {
		t.Errorf("%d commands are in the browser", n)
	}
	start := time.Now()
	s.Stop()
	if !a.closed(time.Second) || time.Since(start) > time.Second {
		t.Error("the agent that waits is not cut off")
	}
}
