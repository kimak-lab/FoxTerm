package h3

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"
)

// headStart is how long HTTP/3 has before HTTPS is tried too.
const headStart = 500 * time.Millisecond

// Refused is the answer of a host that does not take the connection.
type Refused struct{ Reason string }

func (e *Refused) Error() string { return "the host refused the connection: " + e.Reason }

// Dial connects to a host at one address. It prefers HTTP/3.
func Dial(ctx context.Context, to *net.UDPAddr) (net.Conn, error) { return dial(ctx, to, path) }

// DialGuest is Dial for a computer that somebody else shares projects of.
func DialGuest(ctx context.Context, to *net.UDPAddr) (net.Conn, error) {
	return dial(ctx, to, guestPath)
}

func dial(ctx context.Context, to *net.UDPAddr, path string) (net.Conn, error) {
	return target{udp: func(context.Context) (*net.UDPAddr, error) { return to, nil }, tcp: to.String(), url: "https://foxterm" + path, tls: clientTLS(), upgrade: upgrade}.dial(ctx)
}

// target is something that answers a request with a connection, over HTTP/3 and HTTPS.
type target struct {
	udp func(context.Context) (*net.UDPAddr, error)
	// lookup returns one address of IPv4 and one of IPv6, as far as there are. It is only set for a relay.
	lookup  func(context.Context) ([]*net.UDPAddr, error)
	tcp     string
	url     string
	tls     *tls.Config // nil for HTTP without TLS, which has no HTTP/3 either
	upgrade string
	// header is called for each request, or nil.
	header func(*http.Request)
}

func (t target) request() (*http.Request, error) {
	r, err := http.NewRequest(http.MethodPost, t.url, nil)
	if err == nil && t.header != nil {
		t.header(r)
	}
	return r, err
}

func (t target) dial(ctx context.Context) (net.Conn, error) {
	if t.tls == nil {
		return t.dialHTTPS(ctx)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type result struct {
		conn net.Conn
		err  error
	}
	results := make(chan result, 2)
	try := func(dial func(context.Context) (net.Conn, error)) {
		c, err := dial(ctx)
		results <- result{c, err}
	}
	go try(t.dialH3)
	start := time.NewTimer(headStart)
	defer start.Stop()
	waiting, second := 1, false
	var errs []error
	for {
		if !second && len(errs) > 0 {
			start.Reset(0)
		}
		select {
		case <-start.C:
			if !second {
				second, waiting = true, waiting+1
				go try(t.dialHTTPS)
			}
		case r := <-results:
			waiting--
			if r.err == nil || final(r.err) {
				go func() { // the other one is not needed
					for range waiting {
						if o := <-results; o.conn != nil {
							o.conn.Close()
						}
					}
				}()
				return r.conn, r.err
			}
			if errs = append(errs, r.err); second && waiting == 0 {
				return nil, errors.Join(errs...)
			}
		}
	}
}

// final reports whether the other end has decided, so that another way to it makes no difference.
func final(err error) bool {
	_, refused := errors.AsType[*Refused](err)
	_, answered := errors.AsType[*Status](err)
	return refused || answered
}

func clientTLS() *tls.Config {
	// The TLS inside of the connection checks who the host is, see the comment of the package.
	return &tls.Config{MinVersion: tls.VersionTLS13, InsecureSkipVerify: true}
}

func (to target) dialH3(ctx context.Context) (net.Conn, error) {
	addr, err := to.udp(ctx)
	if err != nil {
		return nil, err
	}
	udp, err := net.ListenUDP("udp", nil)
	if err != nil {
		return nil, err
	}
	t := &quic.Transport{Conn: udpConn{udp}, ConnectionIDLength: quicIDs}
	end := func() { _ = t.Close(); _ = udp.Close() }
	c, err := to.dialOn(ctx, t, addr, end)
	if err != nil {
		end()
	}
	return c, err
}

// ask connects over HTTP/3 and sends the request.
func (to target) ask(ctx context.Context, t *quic.Transport, addr *net.UDPAddr) (*quic.Conn, *http3.RequestStream, error) {
	q, err := t.Dial(ctx, addr, http3.ConfigureTLSConfig(to.tls), quicConfig())
	if err != nil {
		return nil, nil, err
	}
	s, err := (&http3.Transport{}).NewClientConn(q).OpenRequestStream(ctx)
	if err == nil {
		var r *http.Request
		if r, err = to.request(); err == nil {
			err = s.SendRequestHeader(r)
		}
	}
	if err != nil {
		_ = q.CloseWithError(0x100, "")
		return nil, nil, err
	}
	return q, s, nil
}

// dialOn uses a port that is there already. after runs once the connection has ended.
func (to target) dialOn(ctx context.Context, t *quic.Transport, addr *net.UDPAddr, after func()) (net.Conn, error) {
	q, s, err := to.ask(ctx, t, addr)
	if err != nil {
		return nil, err
	}
	fail := func(err error) (net.Conn, error) { _ = q.CloseWithError(0x100, ""); return nil, err }
	stop := context.AfterFunc(ctx, func() { _ = q.CloseWithError(0x100, "") })
	res, err := s.ReadResponse()
	if err != nil {
		return fail(err)
	}
	if err := check(res, http.StatusOK); err != nil {
		return fail(err)
	}
	if !stop() {
		return fail(context.Cause(ctx))
	}
	return newConn(s, q.LocalAddr(), q.RemoteAddr(), func() {
		select {
		case <-q.Context().Done():
		case <-time.After(linger):
		}
		_ = q.CloseWithError(0x100, "")
		after()
	}), nil
}

func check(r *http.Response, want int) error {
	switch why := r.Header.Get(reason); {
	case r.StatusCode == want:
		return nil
	case r.StatusCode == http.StatusForbidden && why != "":
		return &Refused{why}
	}
	return &Status{r.StatusCode}
}

// Status is another answer than a connection.
type Status struct{ Code int }

func (e *Status) Error() string {
	return fmt.Sprintf("unexpected answer: %d %s", e.Code, http.StatusText(e.Code))
}

func (to target) dialHTTPS(ctx context.Context) (net.Conn, error) {
	var c net.Conn
	var err error
	if to.tls == nil {
		c, err = (&net.Dialer{}).DialContext(ctx, "tcp", to.tcp)
	} else {
		c, err = (&tls.Dialer{Config: to.tls}).DialContext(ctx, "tcp", to.tcp)
	}
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { c.Close() })
	fail := func(err error) (net.Conn, error) { c.Close(); return nil, err }
	r, err := to.request()
	if err != nil {
		return fail(err)
	}
	r.Header.Set("Connection", "Upgrade")
	r.Header.Set("Upgrade", to.upgrade)
	if err := r.Write(c); err != nil {
		return fail(err)
	}
	from := bufio.NewReader(c)
	res, err := http.ReadResponse(from, r)
	if err != nil {
		return fail(err)
	}
	if err := check(res, http.StatusSwitchingProtocols); err != nil {
		return fail(err)
	}
	if !stop() {
		return fail(context.Cause(ctx))
	}
	return &buffered{c, from}, nil
}

// buffered has read more than the answer, if the other end has said something right after it.
type buffered struct {
	net.Conn
	first *bufio.Reader // only read by the goroutine that reads
}

func (c *buffered) Read(b []byte) (int, error) {
	if c.first.Buffered() > 0 {
		return c.first.Read(b)
	}
	return c.Conn.Read(b)
}
