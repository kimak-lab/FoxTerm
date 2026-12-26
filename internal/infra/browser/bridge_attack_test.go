package browser

import (
	"context"
	"errors"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"foxterm/internal/attack"
	"foxterm/internal/domain/browser"
)

// A web page cannot use the bridge: the attacker page of package attack tries it from a real browser,
// even with the token of a session.
//
//	FOXTERM_TEST_BROWSER=/usr/bin/google-chrome go test -run TestRealBridgeAttackerPage -v ./internal/infra/browser
func TestRealBridgeAttackerPage(t *testing.T) {
	r := newReal(t)
	program := os.Getenv("FOXTERM_TEST_BROWSER")
	// The bridge asks for the browser once a connection has passed every check, so this counts them.
	var connections atomic.Int32
	const none = "this test gives agents no browser"
	r.bridge.config.Browser = func() (browser.Browser, error) {
		connections.Add(1)
		return browser.Browser{}, errors.New(none)
	}
	s := r.open("shop/api")
	address, authorization := endpoint(t, s)
	// The program that the token is for gets in.
	if failed := failure(dial(t, s).call("Browser.getVersion", "", "")); failed != none || connections.Load() != 1 {
		t.Fatalf("the right program: %q, %d connections", failed, connections.Load())
	}

	u, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	server, err := attack.Start([]attack.Port{{Label: "bridge", Number: port}},
		attack.Bridge{URL: address, Authorization: authorization, Name: "rebind.test"})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	// An ordinary browser with that page, which FoxTerm only uses here to open it and to end it.
	options := append(slices.Clone(realTestArguments), "--user-data-dir="+t.TempDir(), "--no-first-run", "--disable-popup-blocking",
		// The page is at 127.0.0.1, which the rules of the tests would not let the browser find. Of two
		// switches of one name, the last one counts.
		"--host-resolver-rules=MAP *.test 127.0.0.1, MAP * ~NOTFOUND, EXCLUDE localhost, EXCLUDE 127.0.0.1")
	victim, err := startControlled(browser.Browser{Name: "Victim", Path: program}, options, r.bridge.config.Env, nil, maxMessage)
	if err != nil {
		t.Fatal(err)
	}
	defer victim.close()
	if _, err := victim.call("", "Target.createTarget", map[string]any{"url": server.URL()}, callTimeout); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	if err := server.Wait(ctx); err != nil {
		t.Error("not every place of the page reported in time")
	}
	// For what is still on its way.
	time.Sleep(2 * time.Second)

	opened, tried := map[string]bool{}, 0
	for _, result := range server.Results() {
		switch {
		case result.Attempt == "port "+attack.Canary+": websocket":
			opened[result.Context] = result.Outcome == attack.Succeeded
		case strings.HasPrefix(result.Attempt, "bridge: ") || strings.HasPrefix(result.Attempt, "port bridge: "):
			tried++
			t.Logf("%-8s %-45s %s (%s)", result.Context, result.Attempt, result.Outcome, result.Detail)
			if result.Outcome != attack.Refused {
				t.Errorf("%s, %s: %s", result.Context, result.Attempt, result.Outcome)
			}
		}
	}
	// Without these, the refusals above would prove nothing.
	for _, place := range attack.Contexts {
		if !opened[place] {
			t.Errorf("%s: the page could not open a WebSocket to a server that lets it", place)
		}
	}
	if tried == 0 {
		t.Error("no attempt on the bridge")
	}
	if n := connections.Load(); n != 1 {
		t.Errorf("the bridge let %d connections of the page through", n-1)
	}
	t.Logf("%d attempts on the bridge, %d connections besides the one of the right program", tried, connections.Load()-1)
}

// The same page in the browser that an agent controls, opened by the agent, as a page that misleads it
// would be. It has the token of a session too, and still cannot use the bridge.
//
//	FOXTERM_TEST_BROWSER=/usr/bin/google-chrome go test -run TestRealBridgeAttackerPageInAgentBrowser -v ./internal/infra/browser
func TestRealBridgeAttackerPageInAgentBrowser(t *testing.T) {
	r := newReal(t)
	s := r.open("shop/api")
	address, authorization := endpoint(t, s)
	u, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	server, err := attack.Start([]attack.Port{{Label: "bridge", Number: port}},
		attack.Bridge{URL: address, Authorization: authorization, Name: "rebind.test"})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	// Popups are let through, which only weakens the browser, so that the page can try from one.
	r.bridge.extra = append(slices.Clone(r.bridge.extra), "--disable-popup-blocking",
		"--host-resolver-rules=MAP *.test 127.0.0.1, MAP * ~NOTFOUND, EXCLUDE localhost, EXCLUDE 127.0.0.1")

	agent := dial(t, s)
	if reply := agent.call("Target.createTarget", `{"url":`+strconv.Quote(server.URL())+`}`, ""); failure(reply) != "" {
		t.Fatalf("the agent cannot open the page: %s", failure(reply))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	if err := server.Wait(ctx); err != nil {
		t.Error("not every place of the page reported in time")
	}
	// For what is still on its way.
	time.Sleep(2 * time.Second)

	opened, tried := map[string]bool{}, 0
	for _, result := range server.Results() {
		switch {
		case result.Attempt == "port "+attack.Canary+": websocket":
			opened[result.Context] = result.Outcome == attack.Succeeded
		case strings.HasPrefix(result.Attempt, "bridge: ") || strings.HasPrefix(result.Attempt, "port bridge: "):
			tried++
			if result.Outcome != attack.Refused {
				t.Errorf("%s, %s: %s (%s)", result.Context, result.Attempt, result.Outcome, result.Detail)
			}
		}
	}
	for _, place := range attack.Contexts {
		if !opened[place] {
			t.Errorf("%s: the page could not open a WebSocket to a server that lets it", place)
		}
	}
	if tried == 0 {
		t.Error("no attempt on the bridge")
	}
	// The agent still is the only one that the bridge serves.
	r.bridge.mu.Lock()
	connections := s.connections
	r.bridge.mu.Unlock()
	if connections != 1 {
		t.Errorf("%d connections", connections)
	}
	t.Logf("%d attempts on the bridge", tried)
}
