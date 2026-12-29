package h3

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"

	"foxterm/protocol/api"
)

func newHole(t *testing.T) *Hole {
	t.Helper()
	h, err := NewHole()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	return h
}

func (h *Hole) local() []netip.AddrPort {
	return []netip.AddrPort{netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), uint16(h.Port()))}
}

func TestHole(t *testing.T) {
	here, there := newHole(t), newHole(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	accepted := make(chan net.Conn, 1)
	go func() {
		c, err := there.Accept(ctx, here.local())
		if err != nil {
			t.Error(err)
		}
		accepted <- c
	}()
	client, err := here.Dial(ctx, there.local())
	if err != nil {
		t.Fatal(err)
	}
	host := <-accepted
	cancel() // it was only for the start
	for _, way := range [][2]net.Conn{{client, host}, {host, client}} {
		if _, err := io.WriteString(way[0], "hello"); err != nil {
			t.Fatal(err)
		}
		b := make([]byte, 5)
		if _, err := io.ReadFull(way[1], b); err != nil || string(b) != "hello" {
			t.Fatal(string(b), err)
		}
	}
	// There is one connection, and its end frees both ports.
	short, stop := context.WithTimeout(t.Context(), time.Second)
	defer stop()
	if c, err := newHole(t).Dial(short, there.local()); err == nil {
		c.Close()
		t.Error("a second one was let in")
	}
	port := there.Port()
	client.Close()
	if _, err := host.Read(make([]byte, 1)); err == nil {
		t.Error("the other end is still there")
	}
	host.Close()
	for end := time.Now().Add(3 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if c, err := net.ListenUDP("udp", &net.UDPAddr{Port: port}); err == nil {
			c.Close()
			break
		} else if time.Now().After(end) {
			t.Fatal(err)
		}
	}
}

func TestHoleIsForOne(t *testing.T) {
	here, there := newHole(t), newHole(t)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := there.Accept(ctx, []netip.AddrPort{netip.MustParseAddrPort("127.0.0.9:4000")})
		done <- err
	}()
	if c, err := here.Dial(ctx, there.local()); err == nil {
		c.Close()
		t.Error("another address was let in")
	}
	if err := <-done; err == nil {
		t.Error("a connection from nowhere")
	}
}

func TestPlaces(t *testing.T) {
	got := Places([]string{"192.168.1.1:4000", "nonsense", "100.70.1.1:4000", "8.8.8.8:53", "[::ffff:8.8.8.8]:4000", "8.8.8.8:4000", "[fe80::1%eth0]:4000", "[fd00::1]:4000"})
	if want := []netip.AddrPort{netip.MustParseAddrPort("8.8.8.8:4000")}; !slices.Equal(got, want) {
		t.Error(got)
	}
	if got := Places([]string{"8.8.8.8:4000", "1.1.1.1:4000", "9.9.9.9:4000"}); len(got) != maxPlaces {
		t.Error(got)
	}
	for _, a := range []string{"127.0.0.1:4000", "0.0.0.0:4000", "224.0.0.1:4000", "10.1.1.1:4000", "169.254.1.1:4000", "[::1]:4000", "[2001:db8::1]:80",
		"[64:ff9b::c0a8:101]:4000", "[2002:c0a8:101::1]:4000", "[::c0a8:101]:4000", "[fec0::1]:4000", "240.0.0.1:4000", "0.1.2.3:4000", "198.18.0.1:4000"} {
		if got := Places([]string{a}); len(got) != 0 { // none of them is on the internet
			t.Error(got)
		}
	}
}

func TestSeen(t *testing.T) {
	before := public
	public = func(netip.AddrPort) bool { return true }
	cert, err := certificate()
	if err != nil {
		t.Fatal(err)
	}
	// The certificate has no name, so that a client that checks it refuses: this is not what is tested here.
	udp, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	s := &http3.Server{TLSConfig: http3.ConfigureTLSConfig(&tls.Config{Certificates: []tls.Certificate{cert}}), Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != api.PathRelayAddress || r.Header.Get("Authorization") != "me" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set(api.HeaderAddress, r.RemoteAddr)
	})}
	go s.Serve(udp)
	t.Cleanup(func() { s.Close(); udp.Close(); public = before })

	h := newHole(t)
	ask := target{url: "https://relay" + api.PathRelayAddress, tls: clientTLS(), header: func(r *http.Request) { r.Header.Set("Authorization", "me") }}
	got, err := h.seen(t.Context(), ask, udp.LocalAddr().(*net.UDPAddr))
	if want := fmt.Sprintf("127.0.0.1:%d", h.Port()); err != nil || got != want {
		t.Error(got, err)
	}
	ask.header = nil
	if _, err := h.seen(t.Context(), ask, udp.LocalAddr().(*net.UDPAddr)); err == nil {
		t.Error("it did not notice the refusal")
	}
	// The real way checks who the relay is.
	RelayRoots = x509.NewCertPool()
	defer func() { RelayRoots = nil }()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if got, err := h.Seen(ctx, fmt.Sprintf("https://127.0.0.1:%d", udp.LocalAddr().(*net.UDPAddr).Port), nil); err == nil {
		t.Error(got)
	}
}

func TestElsewhere(t *testing.T) {
	at := func(texts ...string) (out []netip.AddrPort) {
		for _, s := range texts {
			out = append(out, netip.MustParseAddrPort(s))
		}
		return out
	}
	mine := at("8.8.8.8:4000", "[2600:1:2:3::4]:4000")
	got := Elsewhere(at("8.8.8.8:5000", "[2600:1:2:9::9]:5000", "9.9.9.9:5000", "[2600:1:3::1]:5000", "127.0.0.5:5000"), mine)
	if want := at("9.9.9.9:5000", "[2600:1:3::1]:5000"); !slices.Equal(got, want) {
		t.Error(got)
	}
}

// Whoever is behind the same address as the right one cannot keep connections to a hole.
func TestCrowdAtTheHole(t *testing.T) {
	there := newHole(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	accepted := make(chan net.Conn, 1)
	from := there.local()
	go func() { c, _ := there.Accept(ctx, from); accepted <- c }()
	var others []*quic.Conn
	for range 20 {
		q, err := newHole(t).quic.Dial(ctx, net.UDPAddrFromAddrPort(from[0]), http3.ConfigureTLSConfig(clientTLS()), quicConfig())
		if err == nil {
			others = append(others, q)
		}
	}
	alive := func() (n int) {
		for _, q := range others {
			if q.Context().Err() == nil {
				n++
			}
		}
		return n
	}
	wait := func(want int) {
		t.Helper()
		for end := time.Now().Add(3 * time.Second); alive() > want; time.Sleep(20 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal(alive())
			}
		}
	}
	wait(maxComing)
	for _, q := range others { // one of them leaves
		if q.Context().Err() == nil {
			_ = q.CloseWithError(0, "")
			break
		}
	}
	time.Sleep(100 * time.Millisecond)
	c, err := newHole(t).Dial(ctx, from)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	defer (<-accepted).Close()
	wait(0)
}

// With IPv4 and IPv6, both ends must have the same connection, and the other one must not end it.
func TestHoleWithTwoWays(t *testing.T) {
	for range 15 {
		here, there := newHole(t), newHole(t)
		accepted := make(chan net.Conn, 1)
		go func() { c, _ := there.Accept(t.Context(), here.local()); accepted <- c }()
		client, err := here.Dial(t.Context(), append(there.local(), there.local()...))
		if err != nil {
			t.Fatal(err)
		}
		host := <-accepted
		time.Sleep(50 * time.Millisecond)
		if _, err := io.WriteString(host, "hi"); err != nil {
			t.Fatal(err)
		}
		_ = client.SetReadDeadline(time.Now().Add(2 * time.Second))
		if _, err := io.ReadFull(client, make([]byte, 2)); err != nil {
			t.Fatal(err)
		}
		client.Close()
		host.Close()
	}
}

func TestSeenByOne(t *testing.T) {
	start := time.Now()
	got, err := seenBy(t.Context(), []*net.UDPAddr{{Port: 1}, {Port: 2}}, func(ctx context.Context, to *net.UDPAddr) (string, error) {
		if to.Port == 2 {
			<-ctx.Done()
			return "", ctx.Err()
		}
		return "8.8.8.8:4000", nil
	})
	if err != nil || len(got) != 1 || time.Since(start) > time.Second {
		t.Error(got, err, time.Since(start))
	}
}
