package h3

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quic-go/quic-go/http3"
)

func anyone(netip.Addr) bool            { return true }
func welcome(from, to netip.Addr) error { return nil }

func listen(t *testing.T, o Options) *Listener {
	t.Helper()
	if o.Address == "" {
		o.Address = "127.0.0.1:0"
	}
	if o.Knock == nil {
		o.Knock = anyone
	}
	if o.Admit == nil {
		o.Admit = welcome
	}
	l, err := Listen(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return l
}

// pair returns both ends of a connection.
func pair(t *testing.T, l *Listener, dial func(context.Context, *net.UDPAddr) (net.Conn, error)) (client, host net.Conn) {
	t.Helper()
	accepted := make(chan net.Conn, 1)
	go func() {
		c, _ := l.Accept()
		accepted <- c
	}()
	client, err := dial(t.Context(), l.Addr().(*net.UDPAddr))
	if err != nil {
		t.Fatal(err)
	}
	host = <-accepted
	t.Cleanup(func() { client.Close(); host.Close() })
	return client, host
}

type dialer = func(context.Context, *net.UDPAddr) (net.Conn, error)

func on(path string, dial func(target, context.Context) (net.Conn, error)) dialer {
	return func(ctx context.Context, to *net.UDPAddr) (net.Conn, error) {
		return dial(target{udp: func(context.Context) (*net.UDPAddr, error) { return to, nil }, tcp: to.String(), url: "https://foxterm" + path, tls: clientTLS(), upgrade: upgrade}, ctx)
	}
}

var ways = map[string]dialer{"http3": on(path, target.dialH3), "https": on(path, target.dialHTTPS)}

func TestConnection(t *testing.T) {
	for name, dial := range ways {
		t.Run(name, func(t *testing.T) {
			client, host := pair(t, listen(t, Options{}), dial)
			if from := addr(host.RemoteAddr()); from != netip.MustParseAddr("127.0.0.1") {
				t.Errorf("the client comes from %s", from)
			}
			sent := make([]byte, 3<<20)
			rand.Read(sent)
			for _, way := range [][2]net.Conn{{client, host}, {host, client}} {
				go way[0].Write(sent)
				got := make([]byte, len(sent))
				if _, err := io.ReadFull(way[1], got); err != nil || !bytes.Equal(got, sent) {
					t.Fatalf("other bytes, %v", err)
				}
			}
			// What was written last arrives before the end.
			go func() { host.Write([]byte("bye")); host.Close() }()
			if rest, _ := io.ReadAll(client); string(rest) != "bye" {
				t.Errorf("the end was %q", rest)
			}
		})
	}
}

func TestDeadlineAndClose(t *testing.T) {
	for name, dial := range ways {
		t.Run(name, func(t *testing.T) {
			client, _ := pair(t, listen(t, Options{}), dial)
			client.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
			var timeout net.Error
			if _, err := client.Read(make([]byte, 1)); !errors.As(err, &timeout) || !timeout.Timeout() {
				t.Fatalf("got %v", err)
			}
			client.SetReadDeadline(time.Time{})
			ended := make(chan error, 1)
			go func() { _, err := client.Read(make([]byte, 1)); ended <- err }()
			time.Sleep(20 * time.Millisecond)
			client.Close()
			select {
			case err := <-ended:
				if err == nil {
					t.Error("read something")
				}
			case <-time.After(5 * time.Second):
				t.Fatal("still reading")
			}
		})
	}
}

func TestPrefersHTTP3(t *testing.T) {
	client, _ := pair(t, listen(t, Options{}), Dial)
	if _, ok := client.(*conn); !ok {
		t.Fatalf("got %T", client)
	}
}

// Where a network lets no UDP through, nothing answers.
func TestWithoutUDP(t *testing.T) {
	l := listen(t, Options{})
	silent, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	tcp, err := net.Listen("tcp", silent.LocalAddr().String())
	if err != nil {
		t.Skip(err)
	}
	defer tcp.Close()
	go func() {
		for {
			c, err := tcp.Accept()
			if err != nil {
				return
			}
			go func() {
				to, err := net.Dial("tcp", l.tcp.Addr().String())
				if err != nil {
					return
				}
				go io.Copy(to, c)
				io.Copy(c, to)
			}()
		}
	}()
	go func() {
		c, err := l.Accept()
		if err == nil {
			io.Copy(c, c)
		}
	}()
	start := time.Now()
	c, err := Dial(t.Context(), silent.LocalAddr().(*net.UDPAddr))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("took %v", took)
	}
	c.Write([]byte("x"))
	if _, err := io.ReadFull(c, make([]byte, 1)); err != nil {
		t.Error(err)
	}
}

func TestRefused(t *testing.T) {
	var asked atomic.Int32
	l := listen(t, Options{Admit: func(from, to netip.Addr) error {
		asked.Add(1)
		if from != to || !from.IsLoopback() {
			t.Errorf("from %s to %s", from, to)
		}
		return errors.New("no")
	}})
	for name, dial := range ways {
		var refused *Refused
		if _, err := dial(t.Context(), l.Addr().(*net.UDPAddr)); !errors.As(err, &refused) || refused.Reason != ReasonAddress {
			t.Errorf("%s: %v", name, err)
		}
	}
	if asked.Load() != 2 {
		t.Errorf("asked %d times", asked.Load())
	}
}

func TestKnock(t *testing.T) {
	l := listen(t, Options{Knock: func(netip.Addr) bool { return false }, Admit: func(netip.Addr, netip.Addr) error { t.Error("asked"); return nil }})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if _, err := Dial(ctx, l.Addr().(*net.UDPAddr)); err == nil {
		t.Fatal("connected")
	}
}

// On all addresses, the host still knows which one was used.
func TestAllAddresses(t *testing.T) {
	var got atomic.Value
	l := listen(t, Options{Address: ":0", Admit: func(from, to netip.Addr) error { got.Store(to); return nil }})
	at := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: l.Addr().(*net.UDPAddr).Port}
	for name, dial := range ways {
		pair(t, l, func(ctx context.Context, _ *net.UDPAddr) (net.Conn, error) { return dial(ctx, at) })
		if to := got.Load(); to != netip.MustParseAddr("127.0.0.1") {
			t.Errorf("%s: %v", name, to)
		}
	}
	if to := towards(at); to != netip.MustParseAddr("127.0.0.1") {
		t.Errorf("towards: %v", to)
	}
}

func TestCloseFreesThePort(t *testing.T) {
	l := listen(t, Options{})
	client, host := pair(t, l, ways["http3"])
	read := make(chan string, 1)
	go func() { rest, _ := io.ReadAll(client); read <- string(rest) }()
	host.Write([]byte("last"))
	host.Close()
	l.Close()
	if rest := <-read; rest != "last" {
		t.Errorf("the end was %q", rest)
	}
	if _, err := l.Accept(); !errors.Is(err, net.ErrClosed) {
		t.Errorf("got %v", err)
	}
	again, err := Listen(Options{Address: l.Addr().String(), Knock: anyone, Admit: welcome})
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if _, err := Listen(Options{Address: l.Addr().String(), Knock: anyone, Admit: welcome}); err == nil || !strings.Contains(err.Error(), "another port") {
		t.Errorf("got %v", err)
	}
}

// Nobody can keep a request open without being passed on, or ask for anything else.
func TestNotFoxTerm(t *testing.T) {
	l := listen(t, Options{})
	c, err := net.Dial("tcp", l.tcp.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(20 * time.Second))
	start := time.Now()
	if _, err := io.ReadAll(c); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > headerTimeout+3*time.Second {
		t.Errorf("a silent connection stayed for %v", took)
	}
}

// Turning remote access off must not wait for a connection that nobody closes.
func TestCloseDoesNotWait(t *testing.T) {
	l, err := Listen(Options{Address: "127.0.0.1:0", Knock: func(netip.Addr) bool { return true }, Admit: func(netip.Addr, netip.Addr) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 { // one is accepted, one is not
		c, err := Dial(t.Context(), l.Addr().(*net.UDPAddr))
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
	}
	if _, err := l.Accept(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { l.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("it waits")
	}
}

// A page in a browser gets nothing, also if the browser accepts the certificate.
func TestBrowsersAreRefused(t *testing.T) {
	l := listen(t, Options{Admit: func(netip.Addr, netip.Addr) error { t.Error("a page was admitted"); return nil }})
	at := l.Addr().String()
	conf := &tls.Config{InsecureSkipVerify: true}
	over3 := &http3.Transport{TLSClientConfig: conf}
	defer over3.Close()
	for name, client := range map[string]*http.Client{"http3": {Transport: over3}, "https": {Transport: &http.Transport{TLSClientConfig: conf}}} {
		for what, headers := range map[string][2]string{"fetch": {"Origin", "https://example.com"}, "no origin": {"Origin", "null"}, "metadata": {"Sec-Fetch-Mode", "no-cors"}} {
			r, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://"+at+path, nil)
			r.Header.Set(headers[0], headers[1])
			if name == "https" {
				r.Header.Set("Connection", "Upgrade")
				r.Header.Set("Upgrade", upgrade)
			}
			answer, err := client.Do(r)
			if err != nil {
				t.Fatal(name, what, err)
			}
			answer.Body.Close()
			if answer.StatusCode != http.StatusNotFound || len(answer.Header["Access-Control-Allow-Origin"]) > 0 {
				t.Errorf("%s, %s: %s %v", name, what, answer.Status, answer.Header)
			}
		}
		client.CloseIdleConnections()
	}
}

// Guests have an address of their own, and what arrives there never comes out with the computers of the owner.
func TestGuests(t *testing.T) {
	var open atomic.Bool
	l := listen(t, Options{Guests: open.Load})
	plain := listen(t, Options{})
	own, guests := make(chan net.Conn, 4), make(chan net.Conn, 4)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			own <- c
		}
	}()
	go func() {
		for {
			c, err := l.Guests().Accept()
			if err != nil {
				close(guests)
				return
			}
			guests <- c
		}
	}()
	for name, dial := range map[string]dialer{"http3": on(guestPath, target.dialH3), "https": on(guestPath, target.dialHTTPS), "both": DialGuest} {
		for _, to := range []*Listener{plain, l} {
			open.Store(false)
			if c, err := dial(t.Context(), to.Addr().(*net.UDPAddr)); err == nil {
				c.Close()
				t.Errorf("%s: connected while nothing is shared", name)
			}
		}
		open.Store(true)
		c, err := dial(t.Context(), l.Addr().(*net.UDPAddr))
		if err != nil {
			t.Fatal(name, err)
		}
		defer c.Close()
		select {
		case o := <-guests:
			defer o.Close()
		case <-own:
			t.Fatalf("%s: a guest came in as a computer of the owner", name)
		case <-time.After(5 * time.Second):
			t.Fatal(name, "did not arrive")
		}
	}
	c, err := Dial(t.Context(), l.Addr().(*net.UDPAddr))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	select {
	case o := <-own:
		defer o.Close()
	case <-guests:
		t.Fatal("a computer of the owner came in as a guest")
	case <-time.After(5 * time.Second):
		t.Fatal("did not arrive")
	}
	l.Close()
	select {
	case _, more := <-guests:
		if more {
			t.Error("somebody else came in")
		}
	case <-time.After(5 * time.Second):
		t.Error("still accepting guests")
	}
}

// The addresses are checked for guests too.
func TestGuestsFromElsewhere(t *testing.T) {
	l := listen(t, Options{Guests: func() bool { return true }, Admit: func(from, to netip.Addr) error { return errors.New("not from here") }})
	var refused *Refused
	if _, err := DialGuest(t.Context(), l.Addr().(*net.UDPAddr)); !errors.As(err, &refused) || refused.Reason != ReasonAddress {
		t.Error(err)
	}
}

// Anyone in the network can open connections that never ask for anything.
func TestCrowd(t *testing.T) {
	l := listen(t, Options{})
	at := net.JoinHostPort("127.0.0.1", strconv.Itoa(l.Addr().(*net.UDPAddr).Port))
	var idle []net.Conn
	ended := func(c net.Conn) bool {
		_ = c.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		_, err := c.Read(make([]byte, 1))
		return err != nil && !errors.Is(err, os.ErrDeadlineExceeded)
	}
	for range maxNewOf {
		c, err := net.Dial("tcp", at)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		idle = append(idle, c)
	}
	one, err := net.Dial("tcp", at)
	if err != nil {
		t.Fatal(err)
	}
	defer one.Close()
	if !ended(one) {
		t.Error("one more was let in")
	}
	if ended(idle[0]) {
		t.Error("the first one has ended")
	}
	for _, c := range idle {
		c.Close()
	}
	// There is room again, and those that were accepted do not count, whichever way they came.
	for i := range maxNewOf + 5 {
		way := "http3"
		if i%2 == 0 {
			way = "https"
		}
		pair(t, l, func(ctx context.Context, to *net.UDPAddr) (c net.Conn, err error) {
			for range 50 { // the host has to notice first that the others have ended
				if c, err = ways[way](ctx, to); err == nil {
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			return c, err
		})
	}
}
