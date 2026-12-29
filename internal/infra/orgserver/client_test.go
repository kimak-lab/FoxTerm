package orgserver

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quic-go/quic-go/http3"

	"foxterm/internal/domain/org"
	"foxterm/protocol/api"
	"foxterm/protocol/proof"
)

// serve answers over HTTPS and, if fast, over HTTP/3 on the same port. stop ends HTTP/3.
func serve(t *testing.T, fast bool, h http.HandlerFunc) (address string, c *Client, stop func()) {
	t.Helper()
	ts := httptest.NewUnstartedServer(h)
	ts.EnableHTTP2 = true // like the real one
	ts.StartTLS()
	t.Cleanup(ts.Close)
	stop = func() {}
	if fast {
		udp, err := net.ListenPacket("udp", ts.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		s := &http3.Server{Handler: h, TLSConfig: http3.ConfigureTLSConfig(&tls.Config{Certificates: ts.TLS.Certificates})}
		go func() { _ = s.Serve(udp) }()
		stop = func() { s.Close(); udp.Close() }
		t.Cleanup(stop)
	}
	roots := x509.NewCertPool()
	roots.AddCert(ts.Certificate())
	return ts.URL, New(roots), stop
}

func about(w http.ResponseWriter) {
	_ = json.NewEncoder(w).Encode(api.Server{Versions: []int{1}, Release: "test"})
}

func credentials(t *testing.T) org.Credentials {
	_, k, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return org.Credentials{Key: k, Token: "TOKEN"}
}

func TestPrefersHTTP3(t *testing.T) {
	var major atomic.Int32
	address, c, stop := serve(t, true, func(w http.ResponseWriter, r *http.Request) {
		major.Store(int32(r.ProtoMajor))
		about(w)
	})
	if s, err := c.About(t.Context(), address); err != nil || s.Release != "test" || major.Load() != 3 {
		t.Fatal(s, err, major.Load())
	}
	// The network has changed, and UDP does not get through anymore.
	stop()
	if err := c.Call(t.Context(), address, credentials(t), "GET", api.PathMe, nil, nil); err != nil || major.Load() == 3 {
		t.Fatal(err, major.Load())
	}
}

func TestHTTPSWithoutUDP(t *testing.T) {
	address, c, _ := serve(t, false, func(w http.ResponseWriter, r *http.Request) { about(w) })
	// Something that takes the packets and says nothing, like a firewall.
	udp, err := net.ListenPacket("udp", strings.TrimPrefix(address, "https://"))
	if err != nil {
		t.Fatal(err)
	}
	defer udp.Close()
	start := time.Now()
	if _, err := c.About(t.Context(), address); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 3*time.Second {
		t.Error("it took", d)
	}
	start = time.Now()
	if _, err := c.About(t.Context(), address); err != nil || time.Since(start) > headStart {
		t.Error("the way was not remembered", err, time.Since(start))
	}
}

// What changes something is not sent twice.
func TestOnlyQuestionsAreRepeated(t *testing.T) {
	var posts atomic.Int32
	address, c, _ := serve(t, false, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			posts.Add(1)
			conn, _, _ := http.NewResponseController(w).Hijack()
			conn.Close()
			return
		}
		about(w)
	})
	c.fast = c.safe // one that is refused at once
	if err := c.Call(t.Context(), address, credentials(t), "POST", api.PathReviewed, struct{}{}, nil); err == nil || posts.Load() != 1 {
		t.Error(err, posts.Load())
	}
}

func TestProof(t *testing.T) {
	as := credentials(t)
	var address string
	address, c, _ := serve(t, true, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == api.PathServer {
			if r.Header.Get(proof.Header) != "" || r.Header.Get("Authorization") != "" {
				t.Error("the question about the server has a proof")
			}
			about(w)
			return
		}
		p, err := proof.Check(r.Header.Get(proof.Header), r.Method, address+r.URL.EscapedPath(), "TOKEN", time.Now())
		if err != nil || proof.Thumbprint(p.Key) != proof.Thumbprint(as.Key.Public().(ed25519.PublicKey)) || r.Header.Get("Authorization") != "DPoP TOKEN" {
			t.Error(err)
		}
		_, _ = w.Write([]byte("{}"))
	})
	if err := c.Call(t.Context(), address, as, "DELETE", org.Path(api.PathDevice, "a/b"), nil, nil); err != nil {
		t.Error(err)
	}
}

func TestAnswers(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("a redirect was followed") }))
	defer other.Close()
	address, c, _ := serve(t, true, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case api.PathServer:
			about(w)
		case "/refused":
			w.WriteHeader(403)
			_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeForbidden, Message: strings.Repeat("x", 9999)})
		case "/moved":
			http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
		case "/page":
			_, _ = w.Write([]byte("<html>"))
		}
	})
	as := credentials(t)
	var e *api.Error
	if err := c.Call(t.Context(), address, as, "GET", "/refused", nil, nil); !errors.As(err, &e) || e.Code != api.CodeForbidden || len([]rune(e.Message)) != 501 {
		t.Error(err)
	}
	for _, path := range []string{"/moved", "/page"} {
		if err := c.Call(t.Context(), address, as, "GET", path, nil, &struct{}{}); err == nil || !strings.Contains(err.Error(), "no FoxTerm Server") {
			t.Error(path, err)
		}
	}
	// Without the authority of the test, nobody can be sure who this is.
	if _, err := New(nil).About(t.Context(), address); err == nil || !strings.Contains(err.Error(), "not trusted") {
		t.Error(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := New(nil).About(ctx, address); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
}

// A connection can go silent without an end, such as when a laptop changes its network where UDP is blocked. All requests
// share one connection then, so the next one must get another.
func TestSilentConnection(t *testing.T) {
	t.Parallel()
	address, c, _ := serve(t, false, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == api.PathWatch {
			<-r.Context().Done()
			return
		}
		about(w)
	})
	to := strings.TrimPrefix(address, "https://")
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	var silent atomic.Bool
	go func() {
		for first := true; ; first = false {
			first := first
			a, err := l.Accept()
			if err != nil {
				return
			}
			b, err := net.Dial("tcp", to)
			if err != nil {
				return
			}
			t.Cleanup(func() { a.Close(); b.Close() })
			for _, way := range [][2]net.Conn{{a, b}, {b, a}} {
				go func() {
					p := make([]byte, 4096)
					for {
						n, err := way[0].Read(p)
						if err != nil {
							return
						}
						if !first || !silent.Load() {
							_, _ = way[1].Write(p[:n])
						}
					}
				}()
			}
		}
	}()
	address, k := "https://"+l.Addr().String(), credentials(t)
	if err := c.Call(t.Context(), address, k, "GET", api.PathMe, nil, nil); err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(100*time.Millisecond, func() { silent.Store(true) })
	start := time.Now()
	if err := c.Call(t.Context(), address, k, "POST", api.PathWatch, nil, nil); err == nil || time.Since(start) > 10*time.Second {
		t.Fatal("noticed after", time.Since(start), err)
	}
	if err := c.Call(t.Context(), address, k, "POST", api.PathMe, nil, nil); err != nil || time.Since(start) > 10*time.Second {
		t.Fatal("works again after", time.Since(start), err)
	}
}
