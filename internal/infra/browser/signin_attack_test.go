package browser

import (
	"context"
	"net"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"foxterm/internal/attack"
	"foxterm/internal/domain/browser"
	"foxterm/internal/infra/orgserver"
	"foxterm/protocol/api"
)

// While the user signs in to a server, a port waits for the browser. Another page in it can reach the port, but cannot
// finish the sign-in, or read anything there.
//
//	FOXTERM_TEST_BROWSER=/usr/bin/google-chrome go test -run TestRealSignInAttackerPage -v ./internal/infra/browser
func TestRealSignInAttackerPage(t *testing.T) {
	r := newReal(t)
	back, err := orgserver.Receive(func(net.Conn) bool { return false })
	if err != nil {
		t.Fatal(err)
	}
	defer back.Close()
	waiting, stop := context.WithCancel(t.Context())
	defer stop()
	got := make(chan string, 1)
	go func() {
		code, err := back.Wait(waiting, "STATE")
		if err == nil {
			got <- code
		}
	}()
	address, err := url.Parse(back.Redirect())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(address.Port())
	if err != nil {
		t.Fatal(err)
	}
	guess := "?" + url.Values{api.ParamCode: {"EVIL"}, api.ParamState: {"guess"}}.Encode()
	server, err := attack.Start([]attack.Port{{Label: "sign-in", Number: port}},
		attack.Bridge{URL: "ws://" + address.Host + address.Path + guess, Name: "rebind.test"})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	options := append(slices.Clone(realTestArguments), "--user-data-dir="+t.TempDir(), "--no-first-run", "--disable-popup-blocking",
		"--host-resolver-rules=MAP *.test 127.0.0.1, MAP * ~NOTFOUND, EXCLUDE localhost, EXCLUDE 127.0.0.1")
	victim, err := startControlled(browser.Browser{Name: "Victim", Path: os.Getenv("FOXTERM_TEST_BROWSER")}, options, r.bridge.config.Env, nil, maxMessage)
	if err != nil {
		t.Fatal(err)
	}
	defer victim.close()
	if _, err := victim.call("", "Target.createTarget", map[string]any{"url": server.URL()}, callTimeout); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	if err := server.Wait(ctx); err != nil {
		t.Error("not every place of the page reported in time")
	}
	time.Sleep(time.Second) // for what is still on its way

	opened, tried := false, 0
	for _, result := range server.Results() {
		switch {
		case result.Attempt == "port "+attack.Canary+": websocket":
			opened = opened || result.Outcome == attack.Succeeded
		case strings.HasPrefix(result.Attempt, "bridge: ") || strings.HasPrefix(result.Attempt, "port sign-in: "):
			tried++
			if result.Outcome == attack.Succeeded || result.Outcome == attack.NotRun {
				t.Errorf("%s, %s: %s (%s)", result.Context, result.Attempt, result.Outcome, result.Detail)
			}
		}
	}
	if !opened || tried == 0 {
		t.Errorf("this proves nothing: %d attempts, a WebSocket could open: %v", tried, opened)
	}
	select {
	case code := <-got:
		t.Errorf("a page has finished the sign-in with %q", code)
	default:
	}
	// The one that knows the state still can.
	if _, err := victim.call("", "Target.createTarget", map[string]any{"url": back.Redirect() + "?" + url.Values{api.ParamCode: {"CODE"}, api.ParamState: {"STATE"}}.Encode()}, callTimeout); err != nil {
		t.Fatal(err)
	}
	select {
	case code := <-got:
		if code != "CODE" {
			t.Error(code)
		}
	case <-time.After(10 * time.Second):
		t.Error("the sign-in did not finish")
	}
	t.Logf("%d attempts", tried)
}
