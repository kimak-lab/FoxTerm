package h3

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"
)

const (
	headerTimeout = 5 * time.Second
	maxHeader     = 4 << 10
	// calm is how many connections can start in a second before the host makes sure that addresses are real.
	calm = 20
	// farewell is how long Close waits for what the connections have written last.
	farewell = 300 * time.Millisecond
)

// Options say where to listen.
type Options struct {
	// Address is a host and a port, such as ":27443".
	Address string
	// Knock is asked first, before anything is answered. The address can be forged.
	Knock func(from netip.Addr) bool
	// Admit is asked before there is a connection, with both ends of it. The client learns that it was refused.
	Admit func(from, to netip.Addr) error
}

// Listener accepts connections over HTTP/3 and HTTPS.
type Listener struct {
	opts  Options
	udp   *net.UDPConn
	tcp   net.Listener
	quic  *quic.Transport
	h3    *http3.Server
	https *http.Server
	conns chan net.Conn
	once  sync.Once
	done  chan struct{}
	over  chan struct{} // closed when no connection is waited for any more

	mu     sync.Mutex
	second time.Time
	starts int
}

// Listen opens the port, for UDP and TCP.
func Listen(o Options) (*Listener, error) {
	cert, err := certificate()
	if err != nil {
		return nil, err
	}
	udp, tcp, err := bind(o.Address)
	if err != nil {
		return nil, err
	}
	l := &Listener{opts: o, udp: udp, tcp: tcp, conns: make(chan net.Conn), done: make(chan struct{}), over: make(chan struct{})}
	conf := &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}, SessionTicketsDisabled: true}
	qc := quicConfig()
	qc.GetConfigForClient = func(i *quic.ClientInfo) (*quic.Config, error) {
		if !o.Knock(addr(i.RemoteAddr)) {
			return nil, errors.New("not from here")
		}
		return qc, nil
	}
	l.quic = &quic.Transport{Conn: udpConn{udp}, ConnectionIDLength: quicIDs, VerifySourceAddress: func(net.Addr) bool { return l.busy() }}
	incoming, err := l.quic.ListenEarly(http3.ConfigureTLSConfig(conf), qc)
	if err != nil {
		tcp.Close()
		udp.Close()
		return nil, err
	}
	quiet := log.New(io.Discard, "", 0) // anyone in the network can cause errors
	l.h3 = &http3.Server{Handler: http.HandlerFunc(l.serveH3), MaxHeaderBytes: maxHeader, ReadHeaderTimeout: headerTimeout, IdleTimeout: headerTimeout,
		ConnContext: func(ctx context.Context, q *quic.Conn) context.Context { return context.WithValue(ctx, quicConn{}, q) }}
	l.https = &http.Server{Handler: http.HandlerFunc(l.serveHTTPS), MaxHeaderBytes: maxHeader, ReadHeaderTimeout: headerTimeout, IdleTimeout: headerTimeout,
		ErrorLog: quiet, TLSConfig: conf, TLSNextProto: map[string]func(*http.Server, *tls.Conn, http.Handler){}}
	go func() { _ = l.h3.ServeListener(incoming) }()
	go func() { _ = l.https.ServeTLS(knocking{tcp, o.Knock}, "", "") }()
	return l, nil
}

// bind opens the same port for both. If any port will do, the one for UDP can be taken for TCP.
func bind(address string) (*net.UDPConn, net.Listener, error) {
	at, err := net.ResolveUDPAddr("udp", address)
	if err != nil {
		return nil, nil, err
	}
	for try := 0; ; try++ {
		udp, err := net.ListenUDP("udp", at)
		if err != nil {
			return nil, nil, inUse(at.Port, err)
		}
		tcp, err := net.ListenTCP("tcp", &net.TCPAddr{IP: at.IP, Port: udp.LocalAddr().(*net.UDPAddr).Port, Zone: at.Zone})
		if err == nil {
			return udp, tcp, nil
		}
		udp.Close()
		if at.Port != 0 || try == 10 {
			return nil, nil, inUse(at.Port, err)
		}
	}
}

func inUse(port int, err error) error {
	return fmt.Errorf("Cannot listen on port %d. Another program may use it: choose another port. (%w)", port, err)
}

// knocking closes connections from other addresses before TLS starts.
type knocking struct {
	net.Listener
	knock func(netip.Addr) bool
}

func (k knocking) Accept() (net.Conn, error) {
	for {
		c, err := k.Listener.Accept()
		if err != nil || k.knock(addr(c.RemoteAddr())) {
			return c, err
		}
		c.Close()
	}
}

// busy reports whether many connections start now.
func (l *Listener) busy() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if now := time.Now(); now.Sub(l.second) > time.Second {
		l.second, l.starts = now, 0
	}
	l.starts++
	return l.starts > calm
}

func addr(a net.Addr) netip.Addr {
	switch a := a.(type) {
	case *net.UDPAddr:
		return a.AddrPort().Addr().Unmap()
	case *net.TCPAddr:
		return a.AddrPort().Addr().Unmap()
	}
	return netip.Addr{}
}

// towards returns the address of this computer that packets to another one come from. Not every system says where a
// packet has arrived.
func towards(to net.Addr) netip.Addr {
	u, ok := to.(*net.UDPAddr)
	if !ok {
		return netip.Addr{}
	}
	c, err := net.DialUDP("udp", nil, u) // this sends nothing
	if err != nil {
		return netip.Addr{}
	}
	defer c.Close()
	return addr(c.LocalAddr())
}

func (l *Listener) admit(w http.ResponseWriter, r *http.Request, local, remote net.Addr) bool {
	// Browsers say which page a request comes from. No page has anything to do here, not even with the certificate
	// accepted.
	if r.Method != http.MethodPost || r.URL.Path != path || r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Mode") != "" {
		w.WriteHeader(http.StatusNotFound)
		return false
	}
	to := addr(local)
	if !to.IsValid() || to.IsUnspecified() {
		to = towards(remote)
	}
	if err := l.opts.Admit(addr(remote), to); err != nil {
		refuse(w, ReasonAddress)
		return false
	}
	return true
}

// quicConn is the key of the connection in the context of a request.
type quicConn struct{}

func (l *Listener) serveH3(w http.ResponseWriter, r *http.Request) {
	q := r.Context().Value(quicConn{}).(*quic.Conn)
	if !l.admit(w, r, q.LocalAddr(), q.RemoteAddr()) {
		return
	}
	w.WriteHeader(http.StatusOK)
	if err := http.NewResponseController(w).Flush(); err != nil {
		return
	}
	c := newConn(w.(http3.HTTPStreamer).HTTPStream(), q.LocalAddr(), q.RemoteAddr(), nil)
	if !l.pass(c) {
		return
	}
	select {
	case <-c.closed:
	case <-q.Context().Done():
	case <-l.over: // the server waits for this function, also if nobody closes c
	}
}

func (l *Listener) serveHTTPS(w http.ResponseWriter, r *http.Request) {
	local, _ := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	remote, err := net.ResolveTCPAddr("tcp", r.RemoteAddr)
	if err != nil || r.Header.Get("Upgrade") != upgrade {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if !l.admit(w, r, local, remote) {
		return
	}
	c, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	_ = c.SetDeadline(time.Now().Add(headerTimeout))
	// Nothing was sent after the request, because the client waits for the answer.
	if _, err := fmt.Fprintf(c, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: %s\r\n\r\n", upgrade); err != nil || rw.Reader.Buffered() > 0 {
		c.Close()
		return
	}
	_ = c.SetDeadline(time.Time{})
	l.pass(c)
}

// pass gives a connection to Accept.
func (l *Listener) pass(c net.Conn) bool {
	select {
	case l.conns <- c:
		return true
	case <-l.done:
		c.Close()
		return false
	}
}

func (l *Listener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

// Addr is where it listens for UDP.
func (l *Listener) Addr() net.Addr { return l.udp.LocalAddr() }

// Close frees the port. It also ends the connections over HTTP/3, because they use that port, so they are closed
// first if what they have written last matters.
func (l *Listener) Close() error {
	l.once.Do(func() {
		close(l.done)
		ctx, cancel := context.WithTimeout(context.Background(), farewell)
		defer cancel()
		context.AfterFunc(ctx, func() { close(l.over) })
		_ = l.https.Close()
		_ = l.h3.Shutdown(ctx)
		_ = l.quic.Close()
		_ = l.udp.Close()
	})
	return nil
}
