// Package web answers over HTTP/3 and HTTPS, on the same port and with the same handler.
package web

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"sync"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"
	"golang.org/x/crypto/acme"
	"golang.org/x/crypto/acme/autocert"
)

const (
	headerTimeout = 5 * time.Second
	idleTimeout   = 2 * time.Minute
	maxHeader     = 16 << 10
	// maxStreams is how many requests one connection may have at once.
	maxStreams = 32
	// calm is how many connections start in a second before the server makes sure that addresses are real.
	calm = 50
	// farewell is how long requests may go on when the server stops.
	farewell = 10 * time.Second
)

// Options say where to answer. Without a certificate, it is plain HTTP for a proxy.
type Options struct {
	URL, Listen, CertFile, KeyFile string
	// ACMEDirectory is asked for a certificate if there are no files for one, and TLSDir keeps it.
	ACMEDirectory, TLSDir string
	Handler               http.Handler
}

// Server is one that listens.
type Server struct {
	o     Options
	tcp   net.Listener
	udp   *net.UDPConn
	quic  *quic.Transport
	http  *http.Server
	h3    *http3.Server
	early *quic.EarlyListener
}

func Listen(o Options) (*Server, error) {
	tcp, err := net.Listen("tcp", o.Listen)
	if err != nil {
		return nil, fmt.Errorf("cannot listen on %s: %w", o.Listen, err)
	}
	s := &Server{o: o, tcp: tcp}
	quiet := log.New(io.Discard, "", 0) // anyone on the internet can cause errors
	s.http = &http.Server{Handler: o.Handler, MaxHeaderBytes: maxHeader, ReadHeaderTimeout: headerTimeout, IdleTimeout: idleTimeout, ErrorLog: quiet}
	conf := &tls.Config{MinVersion: tls.VersionTLS13}
	switch {
	case o.CertFile != "":
		files := &certificate{cert: o.CertFile, key: o.KeyFile}
		if _, err := files.get(nil); err != nil {
			tcp.Close()
			return nil, fmt.Errorf("cannot use the certificate: %w", err)
		}
		conf.GetCertificate = files.get
	case o.ACMEDirectory != "":
		u, err := url.Parse(o.URL)
		if err != nil {
			tcp.Close()
			return nil, err
		}
		m := &autocert.Manager{Prompt: autocert.AcceptTOS, Cache: autocert.DirCache(o.TLSDir), HostPolicy: autocert.HostWhitelist(u.Hostname()), Client: &acme.Client{DirectoryURL: o.ACMEDirectory}}
		conf.GetCertificate = m.GetCertificate
	default:
		return s, nil
	}
	s.udp, err = net.ListenUDP("udp", net.UDPAddrFromAddrPort(tcp.Addr().(*net.TCPAddr).AddrPort()))
	if err != nil {
		tcp.Close()
		return nil, fmt.Errorf("cannot listen on %s for UDP: %w", tcp.Addr(), err)
	}
	busy := &counter{}
	s.quic = &quic.Transport{Conn: s.udp, VerifySourceAddress: func(net.Addr) bool { return busy.more() > calm }}
	s.early, err = s.quic.ListenEarly(http3.ConfigureTLSConfig(conf.Clone()), &quic.Config{MaxIdleTimeout: idleTimeout, HandshakeIdleTimeout: headerTimeout, MaxIncomingStreams: maxStreams, MaxIncomingUniStreams: 8,
		// This is what each computer can make the server keep in memory.
		MaxStreamReceiveWindow: 1 << 20, MaxConnectionReceiveWindow: 2 << 20})
	if err != nil {
		tcp.Close()
		s.udp.Close()
		return nil, err
	}
	s.h3 = &http3.Server{Handler: o.Handler, MaxHeaderBytes: maxHeader, ReadHeaderTimeout: headerTimeout, IdleTimeout: idleTimeout}
	// Browsers and the app learn about HTTP/3 from the answers over HTTPS. The port is the one that they see, which can be
	// another than the one in a container.
	hint := altSvc(o.URL)
	s.http.TLSConfig = conf
	if o.CertFile == "" {
		conf.NextProtos = []string{"h2", "http/1.1", acme.ALPNProto} // this is how the address is checked
	}
	s.http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Alt-Svc", hint)
		o.Handler.ServeHTTP(w, r)
	})
	return s, nil
}

func altSvc(address string) string {
	port := "443"
	if u, err := url.Parse(address); err == nil && u.Port() != "" {
		port = u.Port()
	}
	return fmt.Sprintf(`h3=":%s"; ma=86400`, port)
}

func (s *Server) Addr() net.Addr { return s.tcp.Addr() }

// Serve answers until ctx ends, and then lets the requests finish that there are.
func (s *Server) Serve(ctx context.Context) error {
	errs := make(chan error, 2)
	n := 1
	if s.h3 != nil {
		n++
		go func() { errs <- s.h3.ServeListener(s.early) }()
		go func() { errs <- s.http.ServeTLS(s.tcp, "", "") }()
	} else {
		go func() { errs <- s.http.Serve(s.tcp) }()
	}
	var first error
	select {
	case <-ctx.Done():
	case first = <-errs:
		n--
	}
	stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), farewell)
	defer cancel()
	var both sync.WaitGroup
	both.Go(func() {
		if s.http.Shutdown(stop) != nil {
			_ = s.http.Close()
		}
	})
	if s.h3 != nil {
		both.Go(func() { _ = s.h3.Shutdown(stop) })
	}
	both.Wait()
	if s.h3 != nil {
		_ = s.quic.Close()
		_ = s.udp.Close()
	}
	for range n {
		if err := <-errs; first == nil {
			first = err
		}
	}
	if ctx.Err() != nil || errors.Is(first, http.ErrServerClosed) {
		return nil
	}
	return first
}

// counter counts what happens in the current second.
type counter struct {
	mu     sync.Mutex
	second time.Time
	n      int
}

func (c *counter) more() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	if now := time.Now(); now.Sub(c.second) > time.Second {
		c.second, c.n = now, 0
	}
	c.n++
	return c.n
}

// certificate reads the files again when they change, because certificates are renewed while the server runs.
type certificate struct {
	cert, key string

	mu     sync.Mutex
	loaded *tls.Certificate
	from   time.Time // of the file
	looked time.Time
}

const lookEvery = time.Minute

func (c *certificate) get(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.loaded != nil && time.Since(c.looked) < lookEvery {
		return c.loaded, nil
	}
	c.looked = time.Now()
	info, err := os.Stat(c.cert)
	if err == nil && c.loaded != nil && info.ModTime().Equal(c.from) {
		return c.loaded, nil
	}
	var next tls.Certificate
	if err == nil {
		next, err = tls.LoadX509KeyPair(c.cert, c.key)
	}
	if err != nil {
		if c.loaded != nil { // it is being replaced right now, or whoever did it made a mistake
			log.Printf("Cannot read the new certificate, so the old one stays: %v", err)
			return c.loaded, nil
		}
		return nil, err
	}
	c.loaded, c.from = &next, info.ModTime()
	return c.loaded, nil
}
