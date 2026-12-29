package wire

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
)

// Between members of an organization, the certificates say who somebody is, unlike those of Client and Server. The client
// names the organization first, because a computer can belong to several. That name is not secret.

// CheckCert decides on the certificates that the other computer has shown. TLS makes sure that it has the key of the first.
type CheckCert func(shown []*x509.Certificate) error

// GuestClient starts TLS as a computer that connects to one of another member. der is the certificate of key as a client. The
// host sees it only after check has accepted the one of the host.
func GuestClient(ctx context.Context, conn net.Conn, key ed25519.PrivateKey, org string, der []byte, check CheckCert) (*Conn, error) {
	if org == "" || check == nil {
		return nil, errors.New("nothing decides on the certificate of the other computer")
	}
	c := base(key, der, verify(check))
	c.ServerName = org
	c.InsecureSkipVerify = true // check does it: names mean nothing here
	return handshake(ctx, tls.Client(conn, c), guestCode)
}

// HostCert returns the key and the certificate of this computer as a host in an organization, and what decides on the
// certificates of its guests.
type HostCert func(org string) (key ed25519.PrivateKey, der []byte, check CheckCert, err error)

// GuestServer starts TLS as the host.
func GuestServer(ctx context.Context, conn net.Conn, of HostCert) (*Conn, error) {
	return handshake(ctx, tls.Server(conn, guestConfig(of)), guestCode)
}

// RelayServer is GuestServer for what comes through a relay, which can also be another computer of the owner. That one starts
// like Client, and names no organization. own decides on its key, or is nil if none may come this way.
func RelayServer(ctx context.Context, conn net.Conn, key ed25519.PrivateKey, own Accept, of HostCert) (c *Conn, isOwn bool, err error) {
	guests := guestConfig(of)
	c, err = handshake(ctx, tls.Server(conn, &tls.Config{
		MinVersion: tls.VersionTLS13,
		GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
			if hello.ServerName != "" || own == nil {
				return guests.GetConfigForClient(hello)
			}
			c, err := config(key, own)
			if err != nil {
				return nil, err
			}
			c.ClientAuth = tls.RequireAnyClientCert
			isOwn = true
			return c, nil
		},
	}), guestCode)
	return c, isOwn, err
}

func guestConfig(of HostCert) *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS13,
		GetConfigForClient: func(hello *tls.ClientHelloInfo) (*tls.Config, error) {
			if hello.ServerName == "" {
				return nil, errors.New("the client names no organization")
			}
			key, der, check, err := of(hello.ServerName)
			if err != nil {
				return nil, err
			}
			if check == nil {
				return nil, errors.New("nothing decides on the certificate of the guest")
			}
			c := base(key, der, verify(check))
			c.ClientAuth = tls.RequireAnyClientCert
			return c, nil
		},
	}
}

func verify(check CheckCert) func(tls.ConnectionState) error {
	return func(s tls.ConnectionState) error {
		if _, err := peerKey(s); err != nil {
			return err
		}
		return check(s.PeerCertificates)
	}
}
