package browser

// The panel with Chrome or Brave, without a window:
//
//	FOXTERM_TEST_BROWSER=/usr/bin/google-chrome go test -run TestRealPanel -v ./internal/infra/browser
//
// With FOXTERM_TEST_MEASURE=1, TestRealPanelRate also says how many pictures a second come, and what
// they cost.

import (
	"bytes"
	"image/jpeg"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"foxterm/internal/domain/browser"
)

const panelPage = `<!doctype html><meta charset=utf-8><title>&lt;b&gt;bold&lt;/b&gt; &amp; title</title>
<style>body{margin:0;height:3000px;font:16px sans-serif}
*{position:absolute;margin:0;padding:0}head,head *{position:static}
input{left:10px;top:10px;width:300px;height:30px}button{left:10px;top:60px;width:100px;height:30px}
a{left:10px;width:200px;height:30px;display:block}p{left:10px;top:260px;height:30px}</style>
<input id=i autocomplete=off>
<button onclick="alert('<i>hi</i>'); document.title='answered'">alert</button>
<a style="top:110px" href="/two" target="_blank">new tab</a>
<a style="top:160px" href="/file">download</a>
<a style="top:210px" href="/two">next</a>
<p ondblclick="document.title='double'">copy</p>
<script>
i.addEventListener('input', () => document.title = 'typed ' + i.value)
i.addEventListener('paste', () => document.title = 'paste event')
addEventListener('scroll', () => document.title = 'scrolled ' + (scrollY > 0))
</script>`

func panelSite(t *testing.T) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		switch r.URL.Path {
		case "/":
			_, _ = w.Write([]byte(panelPage))
		case "/two":
			_, _ = w.Write([]byte(`<title>two</title><h1>two</h1>`))
		case "/file":
			w.Header().Set("Content-Disposition", `attachment; filename="panel-download.bin"`)
			_, _ = w.Write([]byte("downloaded"))
		case "/animate":
			_, _ = w.Write([]byte(`<title>animate</title><body style="margin:0;font:14px sans-serif"><div id=b style="position:absolute;width:200px;height:200px;background:#333"></div>
<script>for (let n = 0; n < 40; n++) document.body.insertAdjacentHTML('beforeend', '<p style="margin:200px 0 0 10px">' + 'The quick brown fox jumps over the lazy dog. '.repeat(20))
let x = 0; const step = () => { x = (x + 4) % 500; b.style.left = x + 'px'; requestAnimationFrame(step) }; step()</script>`))
		case "/key":
			_, _ = w.Write([]byte(`<title>key</title><body style="margin:0;background:#000"><script>let on = false
addEventListener('keydown', () => { on = !on; document.body.style.background = on ? '#fff' : '#000' })</script>`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func (c *panelConn) click(x, y float64) {
	c.say(map[string]any{"type": "mouse", "event": "move", "x": x, "y": y})
	c.say(map[string]any{"type": "mouse", "event": "down", "x": x, "y": y, "button": "left", "buttons": 1, "clicks": 1})
	c.say(map[string]any{"type": "mouse", "event": "up", "x": x, "y": y, "button": "left", "clicks": 1})
}

func (c *panelConn) press(key, code string, keyCode, modifiers int) {
	for _, event := range []string{"down", "up"} {
		c.say(map[string]any{"type": "key", "event": event, "key": key, "code": code, "keyCode": keyCode, "modifiers": modifiers})
	}
}

// shows returns the tab of the pictures.
func (c *panelConn) shows() panelTab {
	state := c.now()
	if i := slices.IndexFunc(state.Tabs, func(t panelTab) bool { return t.ID == state.Tab }); i >= 0 {
		return state.Tabs[i]
	}
	return panelTab{}
}

func (c *panelConn) titled(title string) {
	c.t.Helper()
	for start := time.Now(); c.shows().Title != title; time.Sleep(10 * time.Millisecond) {
		if time.Since(start) > 10*time.Second {
			c.t.Fatalf("never titled %q: %+v %+v", title, c.now(), c.news)
		}
	}
}

func (c *panelConn) picture() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.last
}

func (c *panelConn) size() (int, int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	config, err := jpeg.DecodeConfig(bytes.NewReader(c.last))
	if err != nil {
		return 0, 0
	}
	return config.Width, config.Height
}

func (c *panelConn) sized(width, height int) {
	c.t.Helper()
	eventually(c.t, "pictures of "+strconv.Itoa(width)+"×"+strconv.Itoa(height), func() bool { w, h := c.size(); return w == width && h == height })
}

// newPanelReal is newReal with names that only lead to this computer, and its addresses.
func newPanelReal(t *testing.T) *real {
	t.Helper()
	r := newReal(t)
	r.bridge.extra = append(slices.DeleteFunc(slices.Clone(realTestArguments), func(a string) bool { return strings.HasPrefix(a, "--host-resolver-rules=") }),
		"--host-resolver-rules=MAP *.test 127.0.0.1, MAP * ~NOTFOUND, EXCLUDE localhost, EXCLUDE 127.*")
	return r
}

func openPage(t *testing.T, r *real, profile, address string) (*panelConn, *controlled) {
	t.Helper()
	panel := connectPanel(t, r.bridge)
	panel.say(map[string]any{"type": "open", "profile": profile, "address": address, "width": 800, "height": 600})
	c := shownBy(t, r.bridge, profile)
	for start := time.Now(); panel.count() == 0 || panel.shows().Address == "about:blank"; time.Sleep(10 * time.Millisecond) {
		if time.Since(start) > 10*time.Second {
			t.Fatalf("no page: %d pictures, %+v %+v", panel.count(), panel.now(), panel.news)
		}
	}
	return panel, c
}

func TestRealPanel(t *testing.T) {
	r := newPanelReal(t)
	site := panelSite(t)
	mine := create(t, r.p, "Mine", browser.Personal)
	panel, c := openPage(t, r, mine.ID, site+"/")
	panel.sized(800, 600)
	// A title with markup is only ever text.
	panel.titled("<b>bold</b> & title")

	// Clicks, keys, and text of the clipboard reach the page.
	panel.click(100, 25)
	for _, key := range []string{"h", "é"} {
		panel.press(key, "", 0, 0)
	}
	panel.titled("typed hé")
	panel.say(map[string]any{"type": "paste", "text": " and pasted"})
	panel.titled("typed hé and pasted")
	// The keys that paste do not: the page gets no clipboard of the browser.
	panel.press("a", "KeyA", 65, 2)
	panel.press("v", "KeyV", 86, 2)
	panel.say(map[string]any{"type": "copy"})
	eventually(t, "the selection", func() bool { return panel.heard("copied") == "hé and pasted" })
	panel.press("Backspace", "Backspace", 8, 0)
	panel.titled("typed")
	// Undo works as in a window.
	panel.press("z", "KeyZ", 90, 2)
	panel.titled("typed hé and pasted")

	panel.say(map[string]any{"type": "mouse", "event": "wheel", "x": 400, "y": 400, "dy": 200})
	panel.titled("scrolled true")
	panel.say(map[string]any{"type": "mouse", "event": "wheel", "x": 400, "y": 400, "dy": -200})
	panel.titled("scrolled false")

	// A dialog is told, as text, and can be closed.
	panel.click(60, 75)
	eventually(t, "the dialog", func() bool { d := panel.now().Dialog; return d != nil && d.Kind == "alert" && d.Message == "<i>hi</i>" })
	panel.say(map[string]any{"type": "dialog", "accept": true})
	panel.titled("answered")
	eventually(t, "the dialog is gone", func() bool { return panel.now().Dialog == nil })

	// A link that opens a tab is followed.
	first, old := panel.now().Tab, panel.picture()
	panel.click(100, 125)
	eventually(t, "the new tab", func() bool { return len(panel.now().Tabs) == 2 && panel.now().Tab != first })
	panel.titled("two")
	second := panel.now().Tab
	eventually(t, "pictures of the new tab", func() bool { return !bytes.Equal(panel.picture(), old) })
	panel.say(map[string]any{"type": "tab", "tab": first})
	panel.titled("answered")
	panel.say(map[string]any{"type": "closeTab", "tab": second})
	eventually(t, "one tab", func() bool { return len(panel.now().Tabs) == 1 })

	// History.
	panel.click(100, 225)
	panel.titled("two")
	eventually(t, "back", func() bool { return panel.now().CanBack && !panel.now().CanForward })
	panel.say(map[string]any{"type": "back"})
	eventually(t, "forward", func() bool { return panel.now().CanForward && panel.shows().Address == site+"/" })
	panel.say(map[string]any{"type": "forward"})
	panel.titled("two")
	panel.say(map[string]any{"type": "navigate", "address": site + "/"})
	panel.titled("<b>bold</b> & title")
	for _, address := range []string{"file:///etc/passwd", "javascript:alert(1)", "chrome://settings"} {
		panel.say(map[string]any{"type": "navigate", "address": address})
	}
	eventually(t, "the addresses are refused", func() bool { return strings.Contains(panel.heard("notice"), "http://") })
	time.Sleep(300 * time.Millisecond)
	if got := panel.shows().Address; got != site+"/" {
		t.Errorf("the tab went to %q", got)
	}

	// A download saves nothing.
	panel.click(100, 175)
	eventually(t, "the download is told", func() bool { return strings.Contains(panel.heard("notice"), "download") })
	time.Sleep(500 * time.Millisecond)
	_ = filepath.WalkDir(r.home, func(path string, _ fs.DirEntry, err error) error {
		if err == nil && strings.Contains(filepath.Base(path), "panel-download") {
			t.Errorf("the download was saved: %s", path)
		}
		return nil
	})

	// Opening the same profile again keeps the browser, and the page hears of it again.
	panel.mu.Lock()
	panel.state = panelState{}
	panel.mu.Unlock()
	panel.say(map[string]any{"type": "open", "profile": mine.ID, "width": 800, "height": 600})
	eventually(t, "the state again", func() bool { return panel.now().Profile == mine.ID })
	if running(r.bridge, mine.ID) != c || c.ending() {
		t.Error("the browser was started again")
	}

	panel.say(map[string]any{"type": "resize", "width": 500, "height": 400})
	panel.sized(500, 400)

	// No pictures while the panel or the window cannot be seen.
	for _, hide := range []func(bool){
		func(hidden bool) { panel.say(map[string]any{"type": "visible", "visible": !hidden}) },
		func(hidden bool) { r.bridge.ViewWindow(!hidden) },
	} {
		panel.say(map[string]any{"type": "navigate", "address": site + "/animate"})
		panel.titled("animate")
		hide(true)
		time.Sleep(500 * time.Millisecond)
		stopped := panel.count()
		time.Sleep(500 * time.Millisecond)
		if panel.count() != stopped {
			t.Errorf("%d pictures while hidden", panel.count()-stopped)
		}
		hide(false)
		eventually(t, "pictures again", func() bool { return panel.count() > stopped })
	}

	// Nothing listens, apart from the test server.
	panel.say(map[string]any{"type": "close"})
	ended(t, c)
}

// A profile for agents: the panel has the list of refused sites, and shows what an agent does.
func TestRealPanelWithAgent(t *testing.T) {
	r := newPanelReal(t)
	site := panelSite(t)
	port := site[strings.LastIndexByte(site, ':')+1:]
	r.sites = newBanList([]string{"banned.test"}, false, nil)
	panel, c := openPage(t, r, r.profile.ID, "http://allowed.test:"+port+"/")
	panel.titled("<b>bold</b> & title")
	panel.say(map[string]any{"type": "navigate", "address": "http://banned.test:" + port + "/two"})
	time.Sleep(time.Second)
	if got := panel.shows().Title; got == "two" {
		t.Error("a refused site was opened")
	}

	s := r.open("shop/api")
	agent := dial(t, s)
	if failed := failure(agent.call("Browser.getVersion", "", "")); failed != "" {
		t.Fatal(failed)
	}
	if running(r.bridge, r.profile.ID) != c {
		t.Fatal("the agent has a browser of its own")
	}
	eventually(t, "the panel knows of the agent", func() bool { return panel.now().Agent == "shop/api" })
	// A tab that the agent opens is followed, and what it does is seen.
	old := panel.picture()
	if failed := failure(agent.call("Target.createTarget", `{"url":"http://allowed.test:`+port+`/two"}`, "")); failed != "" {
		t.Fatal(failed)
	}
	panel.titled("two")
	eventually(t, "pictures of the tab of the agent", func() bool { return !bytes.Equal(panel.picture(), old) })
	s.Close()
	eventually(t, "the agent is gone", func() bool { return panel.now().Agent == "" && !panel.now().Shared })
	alive(t, c)
	panel.end()
	ended(t, c)
}

// cpuOf returns the processor time of a process and of everything below it.
func cpuOf(t *testing.T, root int) time.Duration {
	t.Helper()
	entries, err := os.ReadDir("/proc")
	if err != nil {
		t.Fatal(err)
	}
	parent, ticks := map[int]int{}, map[int]int{}
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		b, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue
		}
		f := strings.Fields(string(b[bytes.LastIndexByte(b, ')')+2:]))
		parent[pid], _ = strconv.Atoi(f[1])
		user, _ := strconv.Atoi(f[11])
		system, _ := strconv.Atoi(f[12])
		ticks[pid] = user + system
	}
	total := 0
	for pid := range ticks {
		for p := pid; p > 1; p = parent[p] {
			if p == root {
				total += ticks[pid]
				break
			}
		}
	}
	return time.Duration(total) * 10 * time.Millisecond
}

func TestRealPanelRate(t *testing.T) {
	if os.Getenv("FOXTERM_TEST_MEASURE") == "" {
		t.Skip("set FOXTERM_TEST_MEASURE to measure")
	}
	r := newPanelReal(t)
	site := panelSite(t)
	mine := create(t, r.p, "Mine", browser.Personal)
	panel, c := openPage(t, r, mine.ID, site+"/two")
	load, _ := os.ReadFile("/proc/loadavg")
	t.Logf("load %s", load)
	measure := func(what string, seconds int) {
		var use syscall.Rusage
		spent := func() time.Duration {
			_ = syscall.Getrusage(syscall.RUSAGE_SELF, &use)
			return time.Duration(use.Utime.Nano() + use.Stime.Nano())
		}
		pictures, mine, browser, at := panel.count(), spent(), cpuOf(t, c.cmd.Process.Pid), time.Now()
		time.Sleep(time.Duration(seconds) * time.Second)
		elapsed := time.Since(at)
		panel.mu.Lock()
		bytes := len(panel.last)
		panel.mu.Unlock()
		t.Logf("%s: %.1f pictures/s, last %d KB; CPU in percent of one core: this process %.0f, browser %.0f", what,
			float64(panel.count()-pictures)/elapsed.Seconds(), bytes/1024,
			100*(spent()-mine).Seconds()/elapsed.Seconds(), 100*(cpuOf(t, c.cmd.Process.Pid)-browser).Seconds()/elapsed.Seconds())
	}
	time.Sleep(2 * time.Second)
	measure("still page", 5)
	panel.say(map[string]any{"type": "navigate", "address": site + "/animate"})
	panel.titled("animate")
	time.Sleep(2 * time.Second)
	measure("animation", 10)
	panel.say(map[string]any{"type": "visible", "visible": false})
	time.Sleep(time.Second)
	measure("hidden", 5)
	panel.say(map[string]any{"type": "visible", "visible": true})

	// From a key to the picture that shows what it did.
	panel.say(map[string]any{"type": "navigate", "address": site + "/key"})
	panel.titled("key")
	time.Sleep(time.Second)
	changed := make(chan bool, 64)
	panel.mu.Lock()
	panel.onPicture = func(jpg []byte) {
		img, err := jpeg.Decode(bytes.NewReader(jpg))
		if err == nil {
			red, _, _, _ := img.At(400, 300).RGBA()
			select {
			case changed <- red > 0x8000:
			default:
			}
		}
	}
	panel.mu.Unlock()
	var waits []time.Duration
	for i := range 30 {
		for len(changed) > 0 {
			<-changed
		}
		start := time.Now()
		panel.press("a", "KeyA", 65, 0)
		for white := i%2 == 0; ; {
			select {
			case got := <-changed:
				if got != white {
					continue
				}
			case <-time.After(5 * time.Second):
				t.Fatal("no picture of the key")
			}
			break
		}
		waits = append(waits, time.Since(start))
		time.Sleep(150 * time.Millisecond)
	}
	slices.Sort(waits)
	t.Logf("key to picture (with decoding it here): median %v, p95 %v", waits[len(waits)/2], waits[len(waits)*95/100])
}
