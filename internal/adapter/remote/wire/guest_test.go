package wire

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"errors"
	"net"
	"testing"
	"time"

	"foxterm/protocol/cert"
)

type team struct {
	id   string
	key  ed25519.PrivateKey
	root *x509.Certificate
}

func newTeam(t *testing.T, id string) team {
	t.Helper()
	key := newKey(t)
	root, err := cert.NewRoot(id, key, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return team{id, key, root}
}

func (o team) issue(t *testing.T, device ed25519.PrivateKey, side cert.Side) []byte {
	t.Helper()
	x, err := cert.Issue(o.root, o.key, public(device), cert.Identity{Org: o.id, Member: "rani", Generation: 1}, side, time.Now().Add(-time.Minute), time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	return x.Raw
}

func (o team) check(side cert.Side, asked *bool) CheckCert {
	return func(shown []*x509.Certificate) error {
		if asked != nil {
			*asked = true
		}
		_, err := cert.Verify(shown, o.root, side, time.Now())
		return err
	}
}

func TestGuests(t *testing.T) {
	// IDs of organizations look like this. The name must arrive as it is.
	id := rand.Text()
	acme, evil := newTeam(t, id), newTeam(t, id)
	client, host := newKey(t), newKey(t)
	asClient, asHost := acme.issue(t, client, cert.Client), acme.issue(t, host, cert.Host)
	of := func(key ed25519.PrivateKey, der []byte, asked *bool) func(net.Conn) (*Conn, error) {
		return func(c net.Conn) (*Conn, error) {
			return GuestServer(t.Context(), c, func(org string) (ed25519.PrivateKey, []byte, CheckCert, error) {
				if org != acme.id {
					return nil, nil, nil, errors.New("unknown")
				}
				return key, der, acme.check(cert.Client, asked), nil
			})
		}
	}
	as := func(key ed25519.PrivateKey, org string, der []byte) func(net.Conn) (*Conn, error) {
		return func(c net.Conn) (*Conn, error) {
			return GuestClient(t.Context(), c, key, org, der, acme.check(cert.Host, nil))
		}
	}
	c, s := connect(t, as(client, acme.id, asClient), of(host, asHost, nil))
	if c.err != nil || s.err != nil {
		t.Fatal(c.err, s.err)
	}
	if !c.conn.Peer.Equal(public(host)) || !s.conn.Peer.Equal(public(client)) || len(c.conn.Code) != 19 || c.conn.Code != s.conn.Code {
		t.Error("wrong keys or codes")
	}

	for name, conn := range map[string]func(net.Conn) (*Conn, error){
		"certificate of a host":       as(client, acme.id, acme.issue(t, client, cert.Host)),
		"certificate of another key":  as(newKey(t), acme.id, asClient),
		"certificate of a forger":     as(client, acme.id, evil.issue(t, client, cert.Client)),
		"another organization":        as(client, "other", asClient),
		"a computer of the owner":     dial(t.Context(), client, anyKey),
		"an address instead of an ID": as(client, "127.0.0.1", asClient),
	} {
		if c, s := connect(t, conn, of(host, asHost, nil)); c.err == nil || s.err == nil {
			t.Errorf("%s: %v, %v", name, c.err, s.err)
		}
	}
	// A false host does not even learn who connects.
	for name, der := range map[string][]byte{"client as a host": acme.issue(t, host, cert.Client), "forger": evil.issue(t, host, cert.Host)} {
		asked := false
		if c, s := connect(t, as(client, acme.id, asClient), of(host, der, &asked)); c.err == nil || s.err == nil || asked {
			t.Errorf("%s: %v, %v, saw the certificate: %v", name, c.err, s.err, asked)
		}
	}
	// A guest is a stranger where the computers of the owner connect: only the key counts there.
	if _, s := connect(t, as(client, acme.id, asClient), serve(t.Context(), host, Pin(public(newKey(t))))); s.err == nil {
		t.Error("a guest was taken for a computer of the owner")
	}
}
