package host

import (
	"context"
	"net"
	"net/netip"
	"os"
	"strings"

	"foxterm/internal/adapter/remote/h3"
)

// farAddress is where the connections of the tests come from.
const farAddress = "100.64.77.2"

// listenAt listens for the devices of a test on a socket, which is faster than the real listener and works
// everywhere. With TEST_H3=1 it is the real one, on the loopback, and the file at path has its address.
func listenAt(path string) (net.Listener, error) {
	if os.Getenv("TEST_H3") == "" {
		l, err := net.Listen("unix", path)
		return farListener{l}, err
	}
	l, err := h3.Listen(h3.Options{Address: "127.0.0.1:0", Knock: func(netip.Addr) bool { return true }, Admit: func(netip.Addr, netip.Addr) error { return nil }})
	if err != nil {
		return nil, err
	}
	return farListener{&fileListener{l, path}}, os.WriteFile(path, []byte(l.Addr().String()), 0o600)
}

func dialAt(path string) (net.Conn, error) {
	if os.Getenv("TEST_H3") == "" {
		return net.Dial("unix", path)
	}
	address, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	to, err := net.ResolveUDPAddr("udp", strings.TrimSpace(string(address)))
	if err != nil {
		return nil, err
	}
	return h3.Dial(context.Background(), to)
}

type fileListener struct {
	net.Listener
	path string
}

func (l *fileListener) Close() error {
	os.Remove(l.path)
	return l.Listener.Close()
}

// farListener makes its connections come from farAddress.
type farListener struct{ net.Listener }

func (l farListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return farConn{c}, nil
}

type farConn struct{ net.Conn }

func (farConn) RemoteAddr() net.Addr { return &net.TCPAddr{IP: net.ParseIP(farAddress), Port: 5000} }

// listenFor is listenAt for a Switch.
func listenFor(path string) func(int, func(from, to netip.Addr) error) (net.Listener, error) {
	return func(int, func(from, to netip.Addr) error) (net.Listener, error) { return listenAt(path) }
}
