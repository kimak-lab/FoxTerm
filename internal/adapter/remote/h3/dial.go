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
func Dial(ctx context.Context, to *net.UDPAddr) (net.Conn, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type result struct {
		conn net.Conn
		err  error
	}
	results := make(chan result, 2)
	try := func(dial func(context.Context, *net.UDPAddr) (net.Conn, error)) {
		c, err := dial(ctx, to)
		results <- result{c, err}
	}
	go try(dialH3)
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
				go try(dialHTTPS)
			}
		case r := <-results:
			waiting--
			var refused *Refused
			if r.err == nil || errors.As(r.err, &refused) {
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

func clientTLS() *tls.Config {
	// The TLS inside of the connection checks who the host is, see the comment of the package.
	return &tls.Config{MinVersion: tls.VersionTLS13, InsecureSkipVerify: true}
}

func dialH3(ctx context.Context, to *net.UDPAddr) (net.Conn, error) {
	udp, err := net.ListenUDP("udp", nil)
	if err != nil {
		return nil, err
	}
	t := &quic.Transport{Conn: udpConn{udp}, ConnectionIDLength: quicIDs}
	end := func() { _ = t.Close(); _ = udp.Close() }
	q, err := t.Dial(ctx, to, http3.ConfigureTLSConfig(clientTLS()), quicConfig())
	if err != nil {
		end()
		return nil, err
	}
	fail := func(err error) (net.Conn, error) {
		_ = q.CloseWithError(0x100, "")
		end()
		return nil, err
	}
	s, err := (&http3.Transport{}).NewClientConn(q).OpenRequestStream(ctx)
	if err != nil {
		return fail(err)
	}
	stop := context.AfterFunc(ctx, func() { _ = q.CloseWithError(0x100, "") })
	r, err := http.NewRequest(http.MethodPost, "https://foxterm"+path, nil)
	if err != nil {
		return fail(err)
	}
	if err := s.SendRequestHeader(r); err != nil {
		return fail(err)
	}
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
		end()
	}), nil
}

func check(r *http.Response, want int) error {
	switch why := r.Header.Get(reason); {
	case r.StatusCode == want:
		return nil
	case r.StatusCode == http.StatusForbidden && why != "":
		return &Refused{why}
	}
	return fmt.Errorf("unexpected answer: %s", r.Status)
}

func dialHTTPS(ctx context.Context, to *net.UDPAddr) (net.Conn, error) {
	d := tls.Dialer{Config: clientTLS()}
	c, err := d.DialContext(ctx, "tcp", to.String())
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { c.Close() })
	fail := func(err error) (net.Conn, error) { c.Close(); return nil, err }
	if _, err := fmt.Fprintf(c, "POST %s HTTP/1.1\r\nHost: foxterm\r\nConnection: Upgrade\r\nUpgrade: %s\r\nContent-Length: 0\r\n\r\n", path, upgrade); err != nil {
		return fail(err)
	}
	// The host says nothing before the client does, so nothing after the answer is lost here.
	r := bufio.NewReader(c)
	res, err := http.ReadResponse(r, &http.Request{Method: http.MethodPost})
	if err != nil {
		return fail(err)
	}
	if err := check(res, http.StatusSwitchingProtocols); err != nil {
		return fail(err)
	}
	if r.Buffered() > 0 {
		return fail(errors.New("the host said something too early"))
	}
	if !stop() {
		return fail(context.Cause(ctx))
	}
	return c, nil
}
