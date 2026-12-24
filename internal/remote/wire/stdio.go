package wire

import (
	"io"
	"net"
	"sync"
	"time"
)

// closeTimeout is how long Close waits for the last data to be written.
const closeTimeout = time.Second

// stdio is one end of a net.Pipe, whose other end is copied from and to the streams. A read or write
// of a stream cannot always be interrupted, for example of a pipe on Windows. Here that is always
// possible, which TLS needs for its timeouts.
type stdio struct {
	net.Conn
	r       io.Closer
	w       io.Closer
	written chan struct{}
	once    sync.Once
}

// Stdio returns a connection over two streams, such as the output and input of ssh. Closing it
// closes both.
func Stdio(r io.ReadCloser, w io.WriteCloser) net.Conn {
	outer, inner := net.Pipe()
	s := &stdio{Conn: outer, r: r, w: w, written: make(chan struct{})}
	go func() {
		_, _ = io.Copy(inner, r)
		inner.Close()
	}()
	go func() {
		defer close(s.written)
		_, _ = io.Copy(w, inner)
		inner.Close()
	}()
	return s
}

func (s *stdio) Close() error {
	s.once.Do(func() {
		s.Conn.Close()
		select {
		case <-s.written:
		case <-time.After(closeTimeout):
		}
		// A stream can block here too while it is in use.
		go s.w.Close()
		go s.r.Close()
	})
	return nil
}
