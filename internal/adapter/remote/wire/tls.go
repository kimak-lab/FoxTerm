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
	"slices"
	"strings"
	"time"
)

// handshakeTimeout also limits how long someone in between can search for keys that lead to the same
// code on both screens.
const handshakeTimeout = 10 * time.Second

// ownCode is for the computers of one user, who starts each attempt: 40 bits are too many to search within the timeout.
// guestCode is for those of others, which connect again and again by themselves, through a relay that is always in between.
// So somebody could search as often as they like, and 80 bits are too many for that too.
const ownCode, guestCode = 5, 10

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
	return handshake(ctx, tls.Client(conn, c), ownCode)
}

// Server starts TLS on conn as the host.
func Server(ctx context.Context, conn net.Conn, key ed25519.PrivateKey, accept Accept) (*Conn, error) {
	c, err := config(key, accept)
	if err != nil {
		return nil, err
	}
	c.ClientAuth = tls.RequireAnyClientCert
	return handshake(ctx, tls.Server(conn, c), ownCode)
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
	return base(key, der, func(s tls.ConnectionState) error {
		peer, err := peerKey(s)
		if err != nil {
			return err
		}
		return accept(peer)
	}), nil
}

func base(key ed25519.PrivateKey, der []byte, verify func(tls.ConnectionState) error) *tls.Config {
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}},
		// A device that was removed must not come back with an earlier session.
		SessionTicketsDisabled: true,
		// This is also called for sessions that are resumed, unlike VerifyPeerCertificate.
		VerifyConnection: verify,
	}
}

func peerKey(s tls.ConnectionState) (ed25519.PublicKey, error) {
	if len(s.PeerCertificates) > 0 {
		if key, ok := s.PeerCertificates[0].PublicKey.(ed25519.PublicKey); ok {
			return key, nil
		}
	}
	return nil, errors.New("The other computer has no key of FoxTerm.")
}

// handshake makes a code of that many bytes, in groups of 4 characters.
func handshake(ctx context.Context, conn *tls.Conn, code int) (*Conn, error) {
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
	// have the same code.
	secret, err := state.ExportKeyingMaterial("EXPORTER-foxterm-matching-code", nil, code)
	if err != nil {
		return nil, err
	}
	var groups []string
	for g := range slices.Chunk([]byte(base32.StdEncoding.EncodeToString(secret)), 4) {
		groups = append(groups, string(g))
	}
	return &Conn{Conn: conn, Peer: peer, Code: strings.Join(groups, "-")}, nil
}
