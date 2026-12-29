package relay

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/quic-go/quic-go/http3"

	"foxterm/protocol/api"
)

// stream is one end of what the relay copies.
type stream interface {
	io.ReadWriter
	SetReadDeadline(time.Time) error
	SetWriteDeadline(time.Time) error
	// end ends both directions, and can be called more than once.
	end()
}

// accept turns a request into a stream. The handler must not return before it has ended.
func accept(w http.ResponseWriter, r *http.Request) (stream, error) {
	c := http.NewResponseController(w)
	if h, ok := w.(http3.HTTPStreamer); ok {
		w.WriteHeader(http.StatusOK)
		if err := c.Flush(); err != nil {
			return nil, err
		}
		return &fast{Stream: h.HTTPStream()}, nil
	}
	raw, rw, err := c.Hijack()
	if err != nil {
		return nil, err
	}
	_ = raw.SetDeadline(time.Now().Add(writeTime))
	if _, err := fmt.Fprintf(raw, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: %s\r\n\r\n", api.RelayProtocol); err != nil {
		raw.Close()
		return nil, err
	}
	_ = raw.SetDeadline(time.Time{})
	return &plain{Conn: raw, first: rw.Reader}, nil
}

// possible says whether accept can work, before anybody waits for it.
func possible(w http.ResponseWriter, r *http.Request) error {
	if _, ok := w.(http3.HTTPStreamer); ok || r.ProtoMajor == 1 && r.Header.Get("Upgrade") == api.RelayProtocol {
		return nil
	}
	return errors.New("this needs HTTP/3, or an upgrade over HTTP/1.1")
}

// plain can have read more than the request already.
type plain struct {
	net.Conn
	first *bufio.Reader
}

func (c *plain) Read(b []byte) (int, error) {
	if c.first.Buffered() > 0 {
		return c.first.Read(b)
	}
	return c.Conn.Read(b)
}

func (c *plain) end() { c.Close() }

// fast is a stream of HTTP/3. Closing one must not happen while it is written to.
type fast struct {
	*http3.Stream
	writing sync.Mutex
	once    sync.Once
	timing  sync.Mutex // for the deadline of writes, which stays once it has ended
	ended   bool
}

func (c *fast) SetWriteDeadline(t time.Time) error {
	c.timing.Lock()
	defer c.timing.Unlock()
	if c.ended {
		return net.ErrClosed
	}
	return c.Stream.SetWriteDeadline(t)
}

func (c *fast) Write(b []byte) (int, error) {
	c.writing.Lock()
	defer c.writing.Unlock()
	return c.Stream.Write(b)
}

func (c *fast) end() {
	c.once.Do(func() {
		c.timing.Lock()
		c.ended = true
		_ = c.Stream.SetWriteDeadline(time.Now()) // a write that waits returns
		c.timing.Unlock()
		c.Stream.CancelRead(0x100)
		c.writing.Lock()
		defer c.writing.Unlock()
		_ = c.Stream.Close()
	})
}
