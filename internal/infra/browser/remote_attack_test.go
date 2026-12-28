package browser

import (
	"context"
	"net"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"foxterm/internal/adapter/remote/h3"
	"foxterm/internal/attack"
	"foxterm/internal/domain/browser"
)

// A web page cannot use the port that the other computers of the user connect to. Here that port takes connections
// from this computer too, which FoxTerm refuses, and the browser accepts its certificate.
//
//	FOXTERM_TEST_BROWSER=/usr/bin/google-chrome go test -run TestRealRemoteAttackerPage -v ./internal/infra/browser
func TestRealRemoteAttackerPage(t *testing.T) {
	r := newReal(t)
	l, err := h3.Listen(h3.Options{Address: "127.0.0.1:0", Knock: func(netip.Addr) bool { return true },
		Admit: func(netip.Addr, netip.Addr) error { t.Error("a page was admitted"); return nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		if c, err := l.Accept(); err == nil {
			t.Error("a page has connected")
			c.Close()
		}
	}()
	port := l.Addr().(*net.UDPAddr).Port
	server, err := attack.Start([]attack.Port{{Label: "remote", Number: port}},
		attack.Bridge{URL: "wss://127.0.0.1:" + strconv.Itoa(port) + "/v1/connect", Name: "rebind.test"})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	options := append(slices.Clone(realTestArguments), "--user-data-dir="+t.TempDir(), "--no-first-run", "--disable-popup-blocking",
		"--ignore-certificate-errors", "--host-resolver-rules=MAP *.test 127.0.0.1, MAP * ~NOTFOUND, EXCLUDE localhost, EXCLUDE 127.0.0.1")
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
		case strings.HasPrefix(result.Attempt, "bridge: ") || strings.HasPrefix(result.Attempt, "port remote: "):
			tried++
			if result.Outcome != attack.Refused {
				t.Errorf("%s, %s: %s (%s)", result.Context, result.Attempt, result.Outcome, result.Detail)
			}
		}
	}
	if !opened || tried == 0 {
		t.Errorf("this proves nothing: %d attempts, a WebSocket could open: %v", tried, opened)
	}
	t.Logf("%d attempts", tried)
}
