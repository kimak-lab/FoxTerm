package browser

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"foxterm/internal/infra/storage"
)

// pipedGuard is RunProxy with fakeServer behind it, which a test talks to line by line.
type pipedGuard struct {
	t       *testing.T
	send    *io.PipeWriter
	answers chan string
	done    chan error
}

func startGuard(t *testing.T, temp string) *pipedGuard {
	t.Helper()
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(fakeServerEnv, "1")
	in, send := io.Pipe()
	receive, out := io.Pipe()
	p := &pipedGuard{t: t, send: send, answers: make(chan string, 100), done: make(chan error, 1)}
	go func() {
		p.done <- RunProxy([]string{temp, program}, in, out, os.Stderr)
		_ = out.Close()
	}()
	go func() {
		defer close(p.answers)
		r := bufio.NewReader(receive)
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			p.answers <- line
		}
	}()
	t.Cleanup(func() {
		_ = send.Close()
		go func() {
			for range p.answers {
			}
		}()
		select {
		case err := <-p.done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(20 * time.Second):
			t.Error("the guard did not end")
		}
	})
	return p
}

func (p *pipedGuard) write(line string) {
	p.t.Helper()
	if _, err := io.WriteString(p.send, line+"\n"); err != nil {
		p.t.Fatal(err)
	}
}

func (p *pipedGuard) line(within time.Duration) string {
	p.t.Helper()
	select {
	case line, ok := <-p.answers:
		if !ok {
			p.t.Fatal("the guard has ended")
		}
		return line
	case <-time.After(within):
		p.t.Fatalf("no answer within %v", within)
		return ""
	}
}

func (p *pipedGuard) read(within time.Duration) map[string]any {
	p.t.Helper()
	line := p.line(within)
	var answer map[string]any
	if err := json.Unmarshal([]byte(line), &answer); err != nil {
		p.t.Fatalf("%.200s: %v", line, err)
	}
	return answer
}

// errorOfTool returns the text of a result that is an error, "" for anything else.
func errorOfTool(answer map[string]any) string {
	result, _ := answer["result"].(map[string]any)
	if result == nil || result["isError"] != true {
		return ""
	}
	content, _ := result["content"].([]any)
	if len(content) == 0 {
		return ""
	}
	first, _ := content[0].(map[string]any)
	text, _ := first["text"].(string)
	return text
}

func sessionTemp(t *testing.T) (temp, marker string) {
	t.Helper()
	dir := t.TempDir()
	temp = filepath.Join(dir, "tmp")
	if err := os.Mkdir(temp, 0o700); err != nil {
		t.Fatal(err)
	}
	return temp, filepath.Join(dir, stoppedFile)
}

// mark writes the marker as the bridge does: whole at once.
func mark(t *testing.T, marker, why string) {
	t.Helper()
	if err := storage.WriteFile(marker, []byte(why)); err != nil {
		t.Fatal(err)
	}
}

func tool(id, uid string) string {
	return `{"jsonrpc":"2.0","id":` + id + `,"method":"tools/call","params":{"name":"click","arguments":{"uid":"` + uid + `"}}}`
}

// A call that only waits is answered when the user stops the browser, and so is everything after it.
func TestProxyAnswersWhenStopped(t *testing.T) {
	temp, marker := sessionTemp(t)
	p := startGuard(t, temp)
	p.write(tool("1", "x"))
	if got := p.read(10 * time.Second); got["id"] != 1.0 || errorOfTool(got) != "" {
		t.Fatal(got)
	}
	p.write(tool("2", "hang"))
	p.write(tool(`"three"`, "hang"))
	p.write(tool("4", "hang"))
	p.write(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":4}}`)
	p.write(tool("7", "ask"))
	if got := p.read(10 * time.Second); got["method"] != "roots/list" {
		t.Fatal(got)
	}

	start := time.Now()
	mark(t, marker, whyStopped)
	// Those with an answer, and those that are cancelled, get none again.
	var ids []any
	for range 3 {
		got := p.read(time.Second)
		if errorOfTool(got) != whyStopped {
			t.Error(got)
		}
		ids = append(ids, got["id"])
	}
	if !slices.Equal(ids, []any{"three", 2.0, 7.0}) {
		t.Error(ids)
	}
	t.Logf("answered after %v", time.Since(start))

	p.write(tool("8", "x"))
	if got := p.read(time.Second); got["id"] != 8.0 || errorOfTool(got) != whyStopped {
		t.Error(got)
	}
	p.write(`{"jsonrpc":"2.0","id":9,"method":"ping"}`)
	if got := p.read(time.Second); got["id"] != 9.0 || got["error"] != nil || got["result"] == nil {
		t.Error(got)
	}
	p.write(`{"jsonrpc":"2.0","id":10,"method":"tools/list"}`)
	got := p.read(time.Second)
	if failed, _ := got["error"].(map[string]any); got["id"] != 10.0 || failed["message"] != whyStopped {
		t.Error(got)
	}
	// Answers and notes of the AI CLI go nowhere.
	p.write(`{"jsonrpc":"2.0","id":7,"result":{"roots":[]}}`)
	p.write(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	p.write(`{"jsonrpc":"2.0","id":11,"method":"ping"}`)
	if got := p.read(time.Second); got["id"] != 11.0 {
		t.Error(got)
	}
}

// A message of the server that never ends does not keep the answers back.
func TestProxyStopsInTheMiddleOfAnAnswer(t *testing.T) {
	temp, marker := sessionTemp(t)
	p := startGuard(t, temp)
	p.write(tool("1", "half"))
	time.Sleep(time.Second)
	mark(t, marker, "why")
	if cut := p.line(2 * time.Second); json.Valid([]byte(cut)) {
		t.Errorf("%q", cut)
	}
	if got := p.read(time.Second); got["id"] != 1.0 || errorOfTool(got) != "why" {
		t.Error(got)
	}
}

// Started again after the stop, the tools do nothing but give the reason.
func TestProxyStartsStopped(t *testing.T) {
	temp, marker := sessionTemp(t)
	mark(t, marker, whyStopped)
	p := startGuard(t, temp)
	p.write(tool("1", "x"))
	if got := p.read(time.Second); errorOfTool(got) != whyStopped {
		t.Error(got)
	}
}

func TestMessageScan(t *testing.T) {
	long := strings.Repeat(`x\\\"}{,:`, 1000)
	for _, c := range []struct {
		message, id string
		method      bool
	}{
		{`{"jsonrpc":"2.0","id":3,"result":{}}`, "3", false},
		{`{"result":{"id":5,"method":"m","content":[{"text":"` + long + `"}]},"jsonrpc":"2.0","id":12}`, "12", false},
		{`{ "id" : "a\",}" , "result" : { } }`, `"a\",}"`, false},
		{`{"jsonrpc":"2.0","id":1,"method":"roots/list"}`, "1", true},
		{`{"method":"notifications/message","params":{"id":2}}`, "", true},
		{`{"result":{"a\\":"\\","id":9}}`, "", false},
	} {
		if !json.Valid([]byte(c.message)) {
			t.Fatal(c.message)
		}
		// In pieces of every size, as they come from the server.
		for size := 1; size <= 40; size++ {
			var scan messageScan
			for rest := []byte(c.message + "\n"); len(rest) > 0; {
				n := min(size, len(rest))
				scan.write(rest[:n])
				rest = rest[n:]
			}
			if string(scan.id) != c.id || scan.hasMethod != c.method {
				t.Fatalf("%.100s in pieces of %d: %q %v", c.message, size, scan.id, scan.hasMethod)
			}
		}
	}
}

// The bridge says why the agent is cut off where the guard of the tools looks for it, and tells when an
// agent starts and stops using a profile.
func TestStopReachesTheTools(t *testing.T) {
	f := newFake(t)
	changes := make(chan struct{}, 100)
	f.bridge.config.OnChange = func() { changes <- struct{}{} }
	changed := func() {
		t.Helper()
		select {
		case <-changes:
		case <-time.After(time.Second):
			t.Fatal("no change within a second")
		}
	}
	s := f.open("shop/api")
	guard := startGuard(t, s.Temp())
	guard.write(tool("1", "hang"))

	a := dial(t, s)
	a.attach()
	changed()
	if uses := f.bridge.Uses(); len(uses) != 1 || uses[0].Session != s {
		t.Fatal(uses)
	}

	start := time.Now()
	f.bridge.Stop(f.profile.ID)
	changed()
	if len(f.bridge.Uses()) != 0 {
		t.Error("still in use")
	}
	if got := guard.read(time.Second); errorOfTool(got) != whyStopped {
		t.Error(got)
	}
	t.Logf("the waiting call was answered after %v", time.Since(start))
	wantGone(t, s.Config())
}

// Taking the grant back gives its own reason.
func TestRevokeReachesTheTools(t *testing.T) {
	f := newFake(t)
	s := f.open("shop/api")
	f.bridge.Revoke(f.profile.ID)
	if why, err := os.ReadFile(filepath.Join(s.Dir(), stoppedFile)); err != nil || string(why) != whyRevoked {
		t.Errorf("%q %v", why, err)
	}
}

// An agent that disconnects on its own, or whose browser ends, is no longer shown.
func TestUseEndsAreTold(t *testing.T) {
	f := newFake(t)
	changes := make(chan struct{}, 100)
	f.bridge.config.OnChange = func() { changes <- struct{}{} }
	s := f.open("shop/api")
	for _, end := range []func(a *agent){
		func(a *agent) { a.conn.CloseNow() },
		func(a *agent) { s.Close() },
	} {
		a := dial(t, s)
		a.call("Browser.getVersion", "", "")
		<-changes
		if len(f.bridge.Uses()) != 1 {
			t.Fatal("not in use")
		}
		end(a)
		eventually(t, "told", func() bool { return len(changes) > 0 })
		eventually(t, "not in use", func() bool { return len(f.bridge.Uses()) == 0 })
		for len(changes) > 0 {
			<-changes
		}
	}
}

// chrome-devtools-mcp fetches source maps itself, where the browser cannot refuse a site, so it gets
// none while there is a list, also when the list comes while it is running.
func TestSourceMapsAreOffWithAList(t *testing.T) {
	f := newFake(t)
	sourceMaps := func(s *Session) any {
		t.Helper()
		body, err := os.ReadFile(s.Config())
		if err != nil {
			t.Fatal(err)
		}
		var config map[string]any
		if err := json.Unmarshal(body, &config); err != nil {
			t.Fatal(err)
		}
		if config["watchConfig"] != true || config["wsEndpoint"] == nil || config["wsHeaders"] == nil {
			t.Errorf("%v", config)
		}
		return config["sourceMaps"]
	}
	before := f.open("shop/api")
	if got := sourceMaps(before); got != nil {
		t.Error("off without a list", got)
	}
	f.sites = newBanList([]string{"example.com"}, false, thisComputer)
	f.bridge.CloseBrowsers()
	after := f.open("shop/web")
	for _, s := range []*Session{before, after} {
		if got := sourceMaps(s); got != false {
			t.Error("on with a list", got)
		}
	}
	// A stopped session gets no configuration back.
	before.Stop()
	f.sites = nil
	f.bridge.CloseBrowsers()
	wantGone(t, before.Config())
	if got := sourceMaps(after); got != nil {
		t.Error("still off", got)
	}
}
