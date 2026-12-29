package relay_test

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"

	"foxterm/protocol/api"
	"foxterm/protocol/proof"
	"foxterm/server/internal/relay"
	"foxterm/server/internal/testdb"
	"foxterm/server/internal/testkit"
	"foxterm/server/internal/web"
)

func TestMain(m *testing.M) { testdb.Main(m) }

// way opens a connection to a path of the relay, or returns the status that it got instead.
type way func(t *testing.T, r *http.Request) (io.ReadWriteCloser, int)

type both struct {
	io.Reader
	net.Conn
}

func (b both) Read(p []byte) (int, error) { return b.Reader.Read(p) }

func overHTTPS(roots *x509.CertPool) way {
	return func(t *testing.T, r *http.Request) (io.ReadWriteCloser, int) {
		t.Helper()
		var c net.Conn
		var err error
		if r.URL.Scheme == "https" {
			c, err = tls.Dial("tcp", r.URL.Host, &tls.Config{RootCAs: roots, NextProtos: []string{"http/1.1"}})
		} else {
			c, err = net.Dial("tcp", r.URL.Host)
		}
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		r.Header.Set("Connection", "Upgrade")
		r.Header.Set("Upgrade", api.RelayProtocol)
		if err := r.Write(c); err != nil {
			t.Fatal(err)
		}
		from := bufio.NewReader(c)
		res, err := http.ReadResponse(from, r)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != http.StatusSwitchingProtocols {
			return nil, res.StatusCode
		}
		return both{from, c}, http.StatusOK
	}
}

func overHTTP3(roots *x509.CertPool) way {
	return func(t *testing.T, r *http.Request) (io.ReadWriteCloser, int) {
		t.Helper()
		q, err := quic.DialAddr(t.Context(), r.URL.Host, http3.ConfigureTLSConfig(&tls.Config{RootCAs: roots, ServerName: r.URL.Hostname()}), nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = q.CloseWithError(0, "") })
		s, err := (&http3.Transport{}).NewClientConn(q).OpenRequestStream(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if err := s.SendRequestHeader(r); err != nil {
			t.Fatal(err)
		}
		res, err := s.ReadResponse()
		if err != nil {
			t.Fatal(err)
		}
		return s, res.StatusCode
	}
}

func request(a *testkit.App, at, path, ticket string) *http.Request {
	r, _ := http.NewRequest("POST", at+path, nil)
	r.Header.Set("Authorization", proof.Scheme+" "+ticket)
	r.Header.Set(proof.Header, proof.New(a.Key, "POST", at+path, ticket, time.Now()))
	return r
}

// lab is rani, who shares a project with budi, and sari, who is in the organization too.
type lab struct {
	*testkit.Server
	org              string
	rani, budi, sari *testkit.App
	budiID           string
}

func newLab(t *testing.T) *lab {
	l := &lab{Server: testkit.NewServer(t)}
	op := l.Operator(t)
	l.org, l.rani = l.Org(t, op, "A", "rani")
	l.budiID, l.budi = l.Join(t, l.rani, l.org, "budi", api.Member)
	_, l.sari = l.Join(t, l.rani, l.org, "sari", api.Member)
	l.report(t, true)
	return l
}

func (l *lab) report(t *testing.T, relay bool) {
	t.Helper()
	if err := l.rani.Do(t.Context(), "PUT", testkit.Path(api.PathHost, l.org), api.HostReport{Addresses: []string{"10.0.0.1"}, Port: 1, Relay: relay,
		Shares: []api.Share{{Member: l.budiID, Project: "p"}}}, nil); err != nil {
		t.Fatal(err)
	}
}

func (l *lab) ticket(t *testing.T, a *testkit.App, host string) (string, error) {
	t.Helper()
	var out api.Ticket
	err := a.Do(t.Context(), "POST", testkit.Path(api.PathTicket, l.org), api.TicketRequest{Host: host}, &out)
	return out.Ticket, err
}

func (l *lab) must(t *testing.T, a *testkit.App, host string) string {
	t.Helper()
	text, err := l.ticket(t, a, host)
	if err != nil {
		t.Fatal(err)
	}
	return text
}

// connect brings rani and budi together, and returns both ends and the connection of the host.
func (l *lab) connect(t *testing.T, at string, host, client way) (lines *bufio.Reader, control, there, here io.ReadWriteCloser) {
	t.Helper()
	control, code := host(t, request(l.rani, at, api.PathRelayHost, l.must(t, l.rani, "")))
	if code != http.StatusOK {
		t.Fatal(code)
	}
	lines = bufio.NewReader(control)
	if line, err := lines.ReadString('\n'); err != nil || line != "\n" {
		t.Fatalf("%q %v", line, err)
	}
	came := make(chan io.ReadWriteCloser, 1)
	go func() {
		c, _ := client(t, request(l.budi, at, api.PathRelayClient, l.must(t, l.budi, l.rani.Device())))
		came <- c
	}()
	r := request(l.rani, at, api.PathRelayJoin, l.must(t, l.rani, ""))
	r.Header.Set(api.HeaderJoin, next(t, lines))
	if there, code = host(t, r); code != http.StatusOK {
		t.Fatal(code)
	}
	if here = <-came; here == nil {
		t.Fatal("the client was refused")
	}
	return lines, control, there, here
}

// next is the code for a client that waits.
func next(t *testing.T, lines *bufio.Reader) string {
	t.Helper()
	for {
		line, err := lines.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
}

func says(t *testing.T, from, to io.ReadWriter, text string) {
	t.Helper()
	if _, err := io.WriteString(from, text); err != nil {
		t.Fatal(err)
	}
	b := make([]byte, len(text))
	if _, err := io.ReadFull(to, b); err != nil || string(b) != text {
		t.Fatalf("%q %v", b, err)
	}
}

func ends(t *testing.T, what string, c io.Reader, limit time.Duration) {
	t.Helper()
	over := make(chan struct{})
	go func() { _, _ = io.Copy(io.Discard, c); close(over) }()
	select {
	case <-over:
	case <-time.After(limit):
		t.Errorf("%s: still there after %v", what, limit)
	}
}

// freePort returns an address that nobody uses, for UDP or for TCP.
func freePort(t *testing.T) string {
	t.Helper()
	for range 20 {
		udp, err := net.ListenPacket("udp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		at := udp.LocalAddr().String()
		tcp, err := net.Listen("tcp", at)
		udp.Close()
		if err == nil {
			tcp.Close()
			return at
		}
	}
	t.Fatal("no free port")
	return ""
}

func TestBothWays(t *testing.T) {
	l := newLab(t)
	files, roots := certificate(t)
	listen := freePort(t)
	var relayed *relay.Relay
	at := "https://" + listen
	relayed = relay.New(relay.Options{URL: at, Secret: l.RelaySecret, Ask: relay.Asker(l.URL, l.RelaySecret), Log: slog.New(slog.DiscardHandler)})
	s, err := web.Listen(web.Options{URL: at, Listen: listen, CertFile: files + "/cert", KeyFile: files + "/key", Handler: relayed})
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	served := make(chan struct{})
	go func() { defer close(served); _ = s.Serve(ctx) }()
	go relayed.Run(ctx)
	ways := map[string]way{"http3": overHTTP3(roots), "https": overHTTPS(roots)}
	for host := range ways {
		for client := range ways {
			t.Run(host+" "+client, func(t *testing.T) {
				_, control, there, here := l.connect(t, at, ways[host], ways[client])
				says(t, here, there, "hello")
				says(t, there, here, strings.Repeat("a long answer ", 50_000))
				here.Close()
				ends(t, "the other end", there, 5*time.Second)
				control.Close()
			})
		}
	}
	db, err := pgx.Connect(t.Context(), l.Owner)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(context.Background())
	var bytes int64
	for range 50 {
		if err := db.QueryRow(t.Context(), "SELECT coalesce(sum(bytes), 0) FROM relay_usage WHERE org = $1", l.org).Scan(&bytes); err != nil {
			t.Fatal(err)
		}
		if bytes >= 4*(14*50_000+5) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if bytes != 4*(14*50_000+5) {
		t.Error("counted", bytes)
	}
	start := time.Now()
	stop()
	<-served
	if time.Since(start) > 5*time.Second {
		t.Error("stops only after", time.Since(start))
	}
}

func TestAddress(t *testing.T) {
	l := newLab(t)
	files, roots := certificate(t)
	listen := freePort(t)
	at := "https://" + listen
	relayed := relay.New(relay.Options{URL: at, Secret: l.RelaySecret, Ask: relay.Asker(l.URL, l.RelaySecret), Log: slog.New(slog.DiscardHandler)})
	s, err := web.Listen(web.Options{URL: at, Listen: listen, CertFile: files + "/cert", KeyFile: files + "/key", Handler: relayed})
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	go func() { _ = s.Serve(ctx) }()
	host := l.must(t, l.rani, "")
	for name, r := range map[string]*http.Request{
		"host":   request(l.rani, at, api.PathRelayAddress, host),
		"client": request(l.budi, at, api.PathRelayAddress, l.must(t, l.budi, l.rani.Device())),
		"":       request(l.budi, at, api.PathRelayAddress, host), // the ticket of somebody else
	} {
		q, err := quic.DialAddr(t.Context(), listen, http3.ConfigureTLSConfig(&tls.Config{RootCAs: roots, ServerName: "127.0.0.1"}), nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := (&http3.Transport{}).NewClientConn(q).RoundTrip(r)
		if err != nil {
			t.Fatal(err)
		}
		_, port, _ := net.SplitHostPort(q.LocalAddr().String())
		if got := res.Header.Get(api.HeaderAddress); name == "" && (res.StatusCode != http.StatusUnauthorized || got != "") || name != "" && got != "127.0.0.1:"+port {
			t.Errorf("%q: %d %q", name, res.StatusCode, got)
		}
		_ = q.CloseWithError(0, "")
	}
	if _, code := overHTTPS(roots)(t, request(l.rani, at, api.PathRelayAddress, host)); code != http.StatusUpgradeRequired {
		t.Error("over HTTPS:", code)
	}
}

func TestWhoMayUseIt(t *testing.T) {
	l := newLab(t)
	at, open := l.Relay.URL, overHTTPS(nil)
	host := l.rani.Device()
	if _, err := l.ticket(t, l.sari, host); testkit.Code(err) != api.CodeNotFound {
		t.Error("somebody without a share:", err)
	}
	if _, err := l.ticket(t, l.budi, ""); testkit.Code(err) != api.CodeNotFound {
		t.Error("a host that shares nothing:", err)
	}
	mine, theirs := l.must(t, l.rani, ""), l.must(t, l.budi, host)
	again := request(l.rani, at, api.PathRelayHost, mine)
	for name, c := range map[string]struct {
		r    *http.Request
		code int
	}{
		"no ticket":                   {request(l.budi, at, api.PathRelayClient, ""), 401},
		"a changed ticket":            {request(l.budi, at, api.PathRelayClient, "x"+theirs), 401},
		"the ticket of somebody else": {request(l.sari, at, api.PathRelayClient, theirs), 401},
		"a client as a host":          {request(l.budi, at, api.PathRelayHost, theirs), 401},
		"a host as a client":          {request(l.rani, at, api.PathRelayClient, mine), 401},
		"a proof for another path": {func() *http.Request {
			r := request(l.budi, at, api.PathRelayJoin, theirs)
			r.URL.Path = api.PathRelayClient
			return r
		}(), 401},
		"another address":       {request(l.budi, at, "/v1/other", theirs), 404},
		"nobody waits":          {request(l.rani, at, api.PathRelayJoin, mine), 404},
		"the host is not there": {request(l.budi, at, api.PathRelayClient, theirs), 503},
	} {
		if _, code := open(t, c.r); code != c.code {
			t.Errorf("%s: %d", name, code)
		}
	}
	c, code := open(t, again.Clone(t.Context()))
	if code != http.StatusOK {
		t.Fatal(code)
	}
	if _, code := open(t, again.Clone(t.Context())); code != 401 {
		t.Error("the same proof twice:", code)
	}
	c.Close()
	if res, err := http.Post(l.URL+relay.PathCheck, "application/json", strings.NewReader(`{}`)); err != nil || res.StatusCode != 404 {
		t.Error("anybody can ask the API:", res.StatusCode, err)
	}
	s := relay.Secret("0123456789abcdef0123456789abcdef")
	text := s.Ticket(relay.Pair{Org: "o", Host: "h"}, time.Now())
	if _, err := s.Open(text, time.Now()); err != nil {
		t.Error(err)
	}
	if _, err := s.Open(text, time.Now().Add(2*time.Minute)); err == nil {
		t.Error("an old ticket")
	}
	if _, err := relay.Secret("another").Open(text, time.Now()); err == nil {
		t.Error("another secret")
	}
}

// Whoever may not be connected anymore is cut off by the relay, whatever the computers do.
func TestEnds(t *testing.T) {
	const soon = 2 * time.Second
	open := overHTTPS(nil)
	t.Run("the owner turns it off", func(t *testing.T) {
		l := newLab(t)
		_, control, there, here := l.connect(t, l.Relay.URL, open, open)
		l.report(t, false)
		ends(t, "host", there, soon)
		ends(t, "client", here, soon)
		ends(t, "control", control, soon)
		if _, err := l.ticket(t, l.budi, l.rani.Device()); testkit.Code(err) != api.CodeNotFound {
			t.Error(err)
		}
	})
	t.Run("a member is removed", func(t *testing.T) {
		l := newLab(t)
		lines, _, there, here := l.connect(t, l.Relay.URL, open, open)
		old := l.must(t, l.budi, l.rani.Device())
		if err := l.rani.Do(t.Context(), "DELETE", testkit.Path(api.PathMember, l.org, l.budiID), nil, nil); err != nil {
			t.Fatal(err)
		}
		if _, code := open(t, request(l.budi, l.Relay.URL, api.PathRelayClient, old)); code != http.StatusUnauthorized {
			t.Error("an old ticket still works:", code)
		}
		ends(t, "client", here, soon)
		ends(t, "host", there, soon)
		if line, err := lines.ReadString('\n'); err != nil || line != "\n" { // a beat
			t.Errorf("the host itself was cut off: %q %v", line, err)
		}
	})
	t.Run("too much was copied", func(t *testing.T) {
		l := newLab(t)
		_, _, _, here := l.connect(t, l.Relay.URL, open, open)
		db, err := pgx.Connect(t.Context(), l.Owner)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close(context.Background())
		if _, err := db.Exec(t.Context(), "INSERT INTO relay_usage VALUES ($1, (now() AT TIME ZONE 'UTC')::date, 1000000000)", l.org); err != nil {
			t.Fatal(err)
		}
		ends(t, "client", here, soon)
	})
	t.Run("the API is gone", func(t *testing.T) {
		l := newLab(t)
		down := make(chan struct{})
		r := relay.New(relay.Options{Secret: l.RelaySecret, Log: slog.New(slog.DiscardHandler), Ask: func(ctx context.Context, c relay.Check) (relay.Checked, error) {
			select {
			case <-down:
				return relay.Checked{}, errors.New("down")
			default:
				return relay.Checked{}, nil
			}
		}})
		var at string
		ts := httptest.NewUnstartedServer(r)
		at = "http://" + ts.Listener.Addr().String()
		*r = *relay.New(relay.Options{URL: at, Secret: l.RelaySecret, Log: slog.New(slog.DiscardHandler), Ask: func(ctx context.Context, c relay.Check) (relay.Checked, error) {
			select {
			case <-down:
				return relay.Checked{}, errors.New("down")
			default:
				return relay.Checked{}, nil
			}
		}})
		ts.Start()
		defer ts.Close()
		go r.Run(t.Context())
		_, _, there, here := l.connect(t, at, open, open)
		time.Sleep(1500 * time.Millisecond)
		says(t, here, there, "still here")
		close(down)
		ends(t, "client", here, 3*time.Second)
	})
}

func TestLimits(t *testing.T) {
	l := newLab(t)
	at, open := l.Relay.URL, overHTTPS(nil)
	for i := range 3 {
		c, code := open(t, request(l.rani, at, api.PathRelayHost, l.must(t, l.rani, "")))
		if code != http.StatusOK {
			t.Fatal(code)
		}
		b := make([]byte, 1)
		if _, err := c.Read(b); (err == nil) != (i < 2) {
			t.Errorf("connection %d of a host: %v", i, err)
		}
	}
	// The host does not answer, and only so many may wait.
	codes := make(chan int, 10)
	ask := func(a *testkit.App) {
		r := request(a, at, api.PathRelayClient, l.must(t, a, l.rani.Device()))
		go func() { _, code := open(t, r); codes <- code }()
	}
	for range 5 { // one computer cannot take all places
		ask(l.budi)
	}
	if code := <-codes; code != http.StatusTooManyRequests {
		t.Error("the fifth of one computer:", code)
	}
	second, third := l.SignIn(t, "budi"), l.SignIn(t, "budi")
	for range 4 {
		ask(second)
	}
	time.Sleep(500 * time.Millisecond)
	ask(third)
	got := map[int]int{}
	for range 9 {
		got[<-codes]++
	}
	if got[http.StatusServiceUnavailable] != 1 || got[http.StatusGatewayTimeout] != 8 {
		t.Error(got)
	}
}

func certificate(t *testing.T) (dir string, roots *x509.CertPool) {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	x := &x509.Certificate{SerialNumber: big.NewInt(1), NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, IsCA: true, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, x, x, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	key, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	dir = t.TempDir()
	for name, b := range map[string]*pem.Block{"cert": {Type: "CERTIFICATE", Bytes: der}, "key": {Type: "PRIVATE KEY", Bytes: key}} {
		if err := os.WriteFile(filepath.Join(dir, name), pem.EncodeToMemory(b), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	roots = x509.NewCertPool()
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(fmt.Errorf("the certificate: %w", err))
	}
	roots.AddCert(parsed)
	return dir, roots
}
