package wire

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"crypto/x509"
	"encoding/base32"
	"errors"
	"math/big"
	"net"
	"time"
)

// handshakeTimeout also limits how long someone in between can search for keys that lead to the same
// code on both screens.
const handshakeTimeout = 10 * time.Second

// Conn is a connection to a computer that has proven to have the private key for Peer.
type Conn struct {
	*tls.Conn
	Peer ed25519.PublicKey
	// Code is the same on both computers, unless someone is in between.
	Code string
}

// Accept decides on the key of the other computer. An error ends the connection.
type Accept func(peer ed25519.PublicKey) error

// Pin accepts only one key.
func Pin(key ed25519.PublicKey) Accept {
	return func(peer ed25519.PublicKey) error {
		if !key.Equal(peer) {
			return errors.New("The other computer has a different key than before.")
		}
		return nil
	}
}

// Client starts TLS on conn as the computer that connects. The host decides on the key of the client
// last, so the client only learns with the first read that it was refused.
func Client(ctx context.Context, conn net.Conn, key ed25519.PrivateKey, accept Accept) (*Conn, error) {
	c, err := config(key, accept)
	if err != nil {
		return nil, err
	}
	// Certificates only carry keys here. There is no authority that signs them, and VerifyConnection
	// checks the key instead of the name.
	c.InsecureSkipVerify = true
	return handshake(ctx, tls.Client(conn, c))
}

// Server starts TLS on conn as the host.
func Server(ctx context.Context, conn net.Conn, key ed25519.PrivateKey, accept Accept) (*Conn, error) {
	c, err := config(key, accept)
	if err != nil {
		return nil, err
	}
	c.ClientAuth = tls.RequireAnyClientCert
	return handshake(ctx, tls.Server(conn, c))
}

func config(key ed25519.PrivateKey, accept Accept) (*tls.Config, error) {
	if accept == nil {
		return nil, errors.New("nothing decides on the key of the other computer")
	}
	// Only the key matters, so the certificate is made again every time and never expires.
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotAfter: time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC)}
	der, err := x509.CreateCertificate(nil, template, template, key.Public(), key)
	if err != nil {
		return nil, err
	}
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}},
		// A device that was removed must not come back with an earlier session.
		SessionTicketsDisabled: true,
		// This is also called for sessions that are resumed, unlike VerifyPeerCertificate.
		VerifyConnection: func(s tls.ConnectionState) error {
			peer, err := peerKey(s)
			if err != nil {
				return err
			}
			return accept(peer)
		},
	}, nil
}

func peerKey(s tls.ConnectionState) (ed25519.PublicKey, error) {
	if len(s.PeerCertificates) > 0 {
		if key, ok := s.PeerCertificates[0].PublicKey.(ed25519.PublicKey); ok {
			return key, nil
		}
	}
	return nil, errors.New("The other computer has no key of FoxTerm.")
}

func handshake(ctx context.Context, conn *tls.Conn) (*Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, handshakeTimeout)
	defer cancel()
	if err := conn.HandshakeContext(ctx); err != nil {
		return nil, err
	}
	state := conn.ConnectionState()
	peer, err := peerKey(state)
	if err != nil {
		return nil, err
	}
	// Someone in between has a different connection with each computer, and could try keys until both
	// have the same code. 40 bits are too many for that within the timeout.
	code, err := state.ExportKeyingMaterial("EXPORTER-foxterm-matching-code", nil, 5)
	if err != nil {
		return nil, err
	}
	text := base32.StdEncoding.EncodeToString(code)
	return &Conn{Conn: conn, Peer: peer, Code: text[:4] + "-" + text[4:]}, nil
}
