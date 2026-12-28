package wire

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"regexp"
	"testing"
)

func newKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func public(key ed25519.PrivateKey) ed25519.PublicKey { return key.Public().(ed25519.PublicKey) }

func anyKey(ed25519.PublicKey) error { return nil }

type side struct {
	conn *Conn
	err  error
}

// connect runs both handshakes over a pipe, and then has the client read what the host writes, since
// that is when the client learns whether it was accepted.
func connect(t *testing.T, client, server func(net.Conn) (*Conn, error)) (c, s side) {
	t.Helper()
	a, b := net.Pipe()
	t.Cleanup(func() { a.Close(); b.Close() })
	done := make(chan side, 1)
	go func() {
		conn, err := server(b)
		if err == nil {
			_, err = conn.Write([]byte("x"))
		}
		if err != nil {
			b.Close()
		}
		done <- side{conn, err}
	}()
	c.conn, c.err = client(a)
	if c.err == nil {
		_, c.err = io.ReadFull(c.conn, make([]byte, 1))
	}
	if c.err != nil {
		a.Close()
	}
	return c, <-done
}

func dial(ctx context.Context, key ed25519.PrivateKey, accept Accept) func(net.Conn) (*Conn, error) {
	return func(c net.Conn) (*Conn, error) { return Client(ctx, c, key, accept) }
}

func serve(ctx context.Context, key ed25519.PrivateKey, accept Accept) func(net.Conn) (*Conn, error) {
	return func(c net.Conn) (*Conn, error) { return Server(ctx, c, key, accept) }
}

func TestPinnedKeys(t *testing.T) {
	client, host, other := newKey(t), newKey(t), newKey(t)
	c, s := connect(t, dial(t.Context(), client, Pin(public(host))), serve(t.Context(), host, Pin(public(client))))
	if c.err != nil || s.err != nil {
		t.Fatal(c.err, s.err)
	}
	if !c.conn.Peer.Equal(public(host)) || !s.conn.Peer.Equal(public(client)) {
		t.Error("wrong keys")
	}
	if c.conn.Code != s.conn.Code || !regexp.MustCompile(`^[A-Z2-7]{4}-[A-Z2-7]{4}$`).MatchString(c.conn.Code) {
		t.Errorf("codes %q and %q", c.conn.Code, s.conn.Code)
	}
	if v := c.conn.ConnectionState().Version; v != tls.VersionTLS13 {
		t.Errorf("version %x", v)
	}

	if c, s := connect(t, dial(t.Context(), client, Pin(public(other))), serve(t.Context(), host, anyKey)); c.err == nil || s.err == nil {
		t.Error("a host with another key was accepted", c.err, s.err)
	}
	if c, s := connect(t, dial(t.Context(), other, anyKey), serve(t.Context(), host, Pin(public(client)))); c.err == nil || s.err == nil {
		t.Error("a client with another key was accepted", c.err, s.err)
	}
	if _, err := Client(t.Context(), nil, client, nil); err == nil {
		t.Error("nothing would check the key of the host")
	}
}

// Someone in between who may use any key is not noticed by the keys when the computers meet for the
// first time, but by the codes.
func TestSomeoneInBetween(t *testing.T) {
	client, host, between := newKey(t), newKey(t), newKey(t)
	c, toClient := connect(t, dial(t.Context(), client, anyKey), serve(t.Context(), between, anyKey))
	toHost, s := connect(t, dial(t.Context(), between, anyKey), serve(t.Context(), host, anyKey))
	for _, err := range []error{c.err, toClient.err, toHost.err, s.err} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if c.conn.Code == s.conn.Code {
		t.Errorf("both computers show %s", c.conn.Code)
	}
}

// raw returns a side that uses crypto/tls without the rules of this package.
func raw(client bool, key ed25519.PrivateKey, change func(*tls.Config)) func(net.Conn) (*Conn, error) {
	return func(c net.Conn) (*Conn, error) {
		config, err := config(key, anyKey)
		if err != nil {
			return nil, err
		}
		config.InsecureSkipVerify = true
		change(config)
		conn := tls.Server(c, config)
		if client {
			conn = tls.Client(c, config)
		}
		return &Conn{Conn: conn}, conn.Handshake()
	}
}

func TestOtherTLSIsRefused(t *testing.T) {
	client, host := newKey(t), newKey(t)
	old := func(c *tls.Config) { c.MinVersion, c.MaxVersion = tls.VersionTLS12, tls.VersionTLS12 }
	if c, s := connect(t, raw(true, client, old), serve(t.Context(), host, anyKey)); c.err == nil || s.err == nil {
		t.Error("the host accepted TLS 1.2", c.err, s.err)
	}
	if c, s := connect(t, dial(t.Context(), client, anyKey), raw(false, host, old)); c.err == nil || s.err == nil {
		t.Error("the client accepted TLS 1.2", c.err, s.err)
	}
	noKey := func(c *tls.Config) { c.Certificates = nil }
	if c, s := connect(t, raw(true, client, noKey), serve(t.Context(), host, anyKey)); c.err == nil || s.err == nil {
		t.Error("the host accepted a client without a key", c.err, s.err)
	}
}

// A device that was removed must not get in with the session of an earlier connection.
func TestSessionsAreNotResumed(t *testing.T) {
	client, host := newKey(t), newKey(t)
	cache := func(c *tls.Config) {
		c.ServerName = "host"
		c.SessionTicketsDisabled, c.ClientSessionCache = false, tls.NewLRUClientSessionCache(8)
	}
	var shared *tls.Config
	keep := func(c *tls.Config) {
		if shared == nil {
			cache(c)
			shared = c
		}
		*c = *shared.Clone()
	}
	calls := 0
	once := func(ed25519.PublicKey) error {
		if calls++; calls > 1 {
			return errors.New("removed")
		}
		return nil
	}
	c, s := connect(t, raw(true, client, keep), serve(t.Context(), host, once))
	if c.err != nil || s.err != nil {
		t.Fatal(c.err, s.err)
	}
	c, s = connect(t, raw(true, client, keep), serve(t.Context(), host, once))
	if c.err == nil || s.err == nil || calls != 2 {
		t.Error("the removed device got in", c.err, s.err, calls)
	}
	if c.conn != nil && c.conn.ConnectionState().DidResume {
		t.Error("the session was resumed")
	}
}
