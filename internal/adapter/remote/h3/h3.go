// Package h3 carries the connections between computers over HTTP/3, and over HTTPS where a network lets no UDP
// through. Both use the same port number.
//
// It decides nothing about who may connect, except for the address. Its own certificates prove nothing: each
// connection starts TLS again inside, where both computers prove their keys, see package wire.
package h3

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"math/big"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/quic-go/quic-go"
)

const (
	path = "/v1/connect"
	// guestPath is the same for members of organizations.
	guestPath = "/v1/guest"
	// upgrade is the protocol that HTTP/1.1 changes to.
	upgrade = "foxterm"
	// reason is the header that says why a connection was refused.
	reason = "Foxterm-Refused"
	// ReasonAddress means that the host does not take connections from the address.
	ReasonAddress = "address"

	// quicIDs is the length of the IDs of a connection. Without one, a client could not move to another network.
	quicIDs = 8
	// linger is how long the end of a connection waits for what was written to arrive.
	linger = time.Second
)

func quicConfig() *quic.Config {
	return &quic.Config{
		HandshakeIdleTimeout: 5 * time.Second,
		MaxIdleTimeout:       30 * time.Second,
		KeepAlivePeriod:      10 * time.Second,
		// One connection has one request at a time, and HTTP/3 uses three streams of its own.
		MaxIncomingStreams:    4,
		MaxIncomingUniStreams: 8,
	}
}

// certificate is a new one each time. Nobody checks it.
func certificate() (tls.Certificate, error) {
	public, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotAfter: time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC)}
	der, err := x509.CreateCertificate(rand.Reader, template, template, public, key)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, err
}

// stream is what the two ends of a request in HTTP/3 have in common.
type stream interface {
	Read([]byte) (int, error)
	Write([]byte) (int, error)
	Close() error
	CancelRead(quic.StreamErrorCode)
	SetDeadline(time.Time) error
	SetReadDeadline(time.Time) error
	SetWriteDeadline(time.Time) error
}

// conn makes a net.Conn of a stream.
type conn struct {
	stream
	local, remote net.Addr
	// The streams of http3 cannot be read twice at once, unlike a net.Conn.
	reading sync.Mutex
	writing sync.Mutex
	once    sync.Once
	closed  chan struct{}
	timing  sync.Mutex // for the deadline of writes, which stays once it is closed
	after   func()     // runs once it is closed, or nil
}

func newConn(s stream, local, remote net.Addr, after func()) *conn {
	return &conn{stream: s, local: local, remote: remote, closed: make(chan struct{}), after: after}
}

func (c *conn) LocalAddr() net.Addr  { return c.local }
func (c *conn) RemoteAddr() net.Addr { return c.remote }

func (c *conn) Read(b []byte) (int, error) {
	c.reading.Lock()
	defer c.reading.Unlock()
	return c.stream.Read(b)
}

func (c *conn) Write(b []byte) (int, error) {
	c.writing.Lock()
	defer c.writing.Unlock()
	return c.stream.Write(b)
}

func (c *conn) SetWriteDeadline(t time.Time) error {
	c.timing.Lock()
	defer c.timing.Unlock()
	select {
	case <-c.closed:
		return net.ErrClosed
	default:
		return c.stream.SetWriteDeadline(t)
	}
}

func (c *conn) SetDeadline(t time.Time) error {
	return errors.Join(c.SetReadDeadline(t), c.SetWriteDeadline(t))
}

// Close ends both directions. What was written before still arrives.
func (c *conn) Close() error {
	c.once.Do(func() {
		c.timing.Lock()
		close(c.closed)
		_ = c.stream.SetWriteDeadline(time.Now()) // a blocked write returns, as with a socket
		c.timing.Unlock()
		c.stream.CancelRead(quic.StreamErrorCode(0x100))
		c.writing.Lock()
		_ = c.stream.Close()
		c.writing.Unlock()
		if c.after != nil {
			go c.after()
		}
	})
	return nil
}

// udpConn takes an error that passes for a lost packet. quic-go would end the connection because of one, such as
// while Wi-Fi is off for a moment, and the other computer would only notice after its idle timeout.
type udpConn struct{ *net.UDPConn }

func (c udpConn) WriteMsgUDP(b, oob []byte, to *net.UDPAddr) (int, int, error) {
	n, m, err := c.UDPConn.WriteMsgUDP(b, oob, to)
	if err != nil && passes(err) {
		return len(b), len(oob), nil
	}
	return n, m, err
}

func (c udpConn) WriteTo(b []byte, to net.Addr) (int, error) {
	n, err := c.UDPConn.WriteTo(b, to)
	if err != nil && passes(err) {
		return len(b), nil
	}
	return n, err
}

func refuse(w http.ResponseWriter, why string) {
	w.Header().Set(reason, why)
	w.WriteHeader(http.StatusForbidden)
}
