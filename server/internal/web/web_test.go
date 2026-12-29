package web

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/quic-go/quic-go/http3"
)

func files(t *testing.T, dir string, serial int64) (cert, key string) {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	x := &x509.Certificate{SerialNumber: big.NewInt(serial), NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}}
	der, err := x509.CreateCertificate(rand.Reader, x, x, k.Public(), k)
	if err != nil {
		t.Fatal(err)
	}
	pkcs, _ := x509.MarshalPKCS8PrivateKey(k)
	cert, key = filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	for name, b := range map[string]*pem.Block{cert: {Type: "CERTIFICATE", Bytes: der}, key: {Type: "PRIVATE KEY", Bytes: pkcs}} {
		if err := os.WriteFile(name, pem.EncodeToMemory(b), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return cert, key
}

func TestBothWays(t *testing.T) {
	cert, key := files(t, t.TempDir(), 1)
	busy, finish := make(chan struct{}), make(chan struct{})
	s, err := Listen(Options{URL: "https://foxterm.example.com:8443", Listen: "127.0.0.1:0", CertFile: cert, KeyFile: key, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			close(busy)
			<-finish
		}
		_, _ = io.WriteString(w, r.Proto)
	})})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx) }()
	conf := &tls.Config{InsecureSkipVerify: true}
	h3 := &http3.Transport{TLSClientConfig: conf.Clone()}
	defer h3.Close()
	https := &http.Transport{TLSClientConfig: conf.Clone(), ForceAttemptHTTP2: true}
	defer https.CloseIdleConnections()
	get := func(way http.RoundTripper, path string) (string, string) {
		r, _ := http.NewRequest("GET", "https://"+s.Addr().String()+path, nil)
		res, err := way.RoundTrip(r)
		if err != nil {
			t.Error(err)
			return "", ""
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		return string(b), res.Header.Get("Alt-Svc")
	}
	if proto, _ := get(h3, "/"); proto != "HTTP/3.0" {
		t.Error(proto)
	}
	if proto, hint := get(https, "/"); proto != "HTTP/2.0" || hint != `h3=":8443"; ma=86400` {
		t.Error(proto, hint)
	}
	// A request that is under way finishes when the server stops.
	answer := make(chan string)
	go func() { a, _ := get(https, "/slow"); answer <- a }()
	<-busy
	cancel()
	time.Sleep(50 * time.Millisecond)
	close(finish)
	if a := <-answer; a != "HTTP/2.0" {
		t.Error("the request was cut off:", a)
	}
	if err := <-done; err != nil {
		t.Error(err)
	}
	if c, err := net.Dial("tcp", s.Addr().String()); err == nil {
		c.Close()
		t.Error("still listens")
	}
}

func TestBehindProxy(t *testing.T) {
	s, err := Listen(Options{Listen: "127.0.0.1:0", Handler: http.NotFoundHandler()})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx) }()
	if r, err := http.Get("http://" + s.Addr().String()); err != nil || r.StatusCode != 404 {
		t.Error(r, err)
	}
	cancel()
	if err := <-done; err != nil {
		t.Error(err)
	}
}

func TestRenewedCertificate(t *testing.T) {
	dir := t.TempDir()
	cert, key := files(t, dir, 1)
	c := &certificate{cert: cert, key: key}
	serial := func() int64 {
		t.Helper()
		x, err := c.get(nil)
		if err != nil {
			t.Fatal(err)
		}
		return x.Leaf.SerialNumber.Int64()
	}
	if serial() != 1 {
		t.Error("not the first")
	}
	files(t, dir, 2)
	later := time.Now().Add(time.Second)
	_ = os.Chtimes(cert, later, later)
	if serial() != 1 {
		t.Error("looked too soon")
	}
	c.looked = time.Time{}
	if serial() != 2 {
		t.Error("still the old one")
	}
	_ = os.WriteFile(cert, []byte("half"), 0o600)
	c.looked = time.Time{}
	if serial() != 2 {
		t.Error("a broken file replaced a good certificate")
	}
	if _, err := Listen(Options{Listen: "127.0.0.1:0", CertFile: cert, KeyFile: key}); err == nil {
		t.Error("started with a broken certificate")
	}
}
