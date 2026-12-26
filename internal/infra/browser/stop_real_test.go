package browser

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A tool that only waits would go on for as long as it was told to. It needs a browser and
// chrome-devtools-mcp, as bridge_real_test.go says.
func TestRealStopAnswersAWaitingTool(t *testing.T) {
	r := newReal(t)
	web := serve(t)
	s := r.open("shop/api")
	d := startDevtools(t, r, s)
	d.call("list_pages", nil)
	d.call("navigate_page", map[string]any{"pageId": 1, "type": "url", "url": strings.Replace(web.URL, "127.0.0.1", "localhost", 1)})

	type result struct {
		text string
		ok   bool
	}
	waited := make(chan result, 1)
	go func() {
		text, ok := d.try("wait_for", map[string]any{"pageId": 1, "text": []any{"never there"}, "timeout": 90000})
		waited <- result{text, ok}
	}()
	time.Sleep(2 * time.Second)
	start := time.Now()
	r.bridge.Stop(r.profile.ID)
	select {
	case got := <-waited:
		if got.ok || got.text == "" || !strings.Contains(got.text, whyStopped) {
			t.Errorf("%v %q", got.ok, got.text)
		}
		t.Logf("the waiting tool was answered %v after Stop", time.Since(start))
	case <-time.After(time.Second):
		t.Fatal("the tool is still waiting a second after Stop")
	}
	for _, name := range []string{"list_pages", "take_snapshot"} {
		if text, ok := d.try(name, map[string]any{}); ok || !strings.Contains(text, whyStopped) {
			t.Errorf("%s: %v %q", name, ok, text)
		}
	}
}

// chrome-devtools-mcp can fetch a source map itself, in Node.js, past the browser that refuses the sites
// of the list. So it fetches none while there is a list, also when the list comes while it is running.
func TestRealSourceMaps(t *testing.T) {
	var maps atomic.Int32
	mapped := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Log("source map asked by", r.UserAgent())
		maps.Add(1)
		fmt.Fprint(w, `{"version":3,"sources":["a.ts"],"names":[],"mappings":"AAAA"}`)
	}))
	t.Cleanup(mapped.Close)
	var scripts atomic.Int32
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".js") {
			w.Header().Set("Content-Type", "text/javascript")
			// Another script each time, so that no earlier map of it is at hand.
			fmt.Fprintf(w, "console.error(new Error('mapped %d'))\n//# sourceMappingURL=%s/%[1]d.map\n", scripts.Add(1), strings.Replace(mapped.URL, "127.0.0.1", "localhost", 1))
			return
		}
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprintf(w, `<!doctype html><title>maps</title><script src="/%s.js"></script>`, r.URL.Query().Get("n"))
	}))
	t.Cleanup(web.Close)

	r := newReal(t)
	r.withList(t, nil)
	s := r.open("shop/api")
	d := startDevtools(t, r, s)
	look := func(n string) {
		// The number of the page changes when the browser is started again.
		m := regexp.MustCompile(`(?m)^(\d+): `).FindStringSubmatch(d.call("list_pages", nil))
		if m == nil {
			t.Fatal("no page")
		}
		page, _ := strconv.Atoi(m[1])
		d.call("navigate_page", map[string]any{"pageId": page, "type": "url", "url": strings.Replace(web.URL, "127.0.0.1", "localhost", 1) + "/?n=" + n})
		list := d.call("list_console_messages", map[string]any{"pageId": page, "includeStackTraces": true})
		m = regexp.MustCompile(`msgid=(\d+) \[error\]`).FindStringSubmatch(list)
		if m == nil {
			t.Fatal("no message of the page", list)
		}
		id, _ := strconv.Atoi(m[1])
		t.Log(d.call("get_console_message", map[string]any{"pageId": page, "msgid": id}))
		time.Sleep(time.Second)
	}
	look("a")
	// The control: without this, the rest would prove nothing.
	if maps.Load() == 0 {
		t.Fatal("no source map was fetched without a list")
	}

	// Another site than that of the source maps, so that nothing but the setting keeps them away.
	r.withList(t, []string{"example.com"})
	r.bridge.CloseBrowsers()
	before := maps.Load()
	look("b")
	if got := maps.Load() - before; got != 0 {
		t.Errorf("%d source maps were fetched with a list", got)
	}
}
