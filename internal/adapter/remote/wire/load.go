package wire

import (
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// A load is one thing that goes through a stream in one direction, such as what is in a clipboard. Its two
// ends are Give and Take. Whoever takes it knows whether it is whole.

var errOneWay = errors.New("This stream only goes the other way.")

// oneWay has what a HalfCloser needs besides reading and writing, and a load does not.
type oneWay struct{}

func (oneWay) CloseWrite() error                { return nil }
func (oneWay) LocalAddr() net.Addr              { return nil }
func (oneWay) RemoteAddr() net.Addr             { return nil }
func (oneWay) SetDeadline(time.Time) error      { return nil }
func (oneWay) SetReadDeadline(time.Time) error  { return nil }
func (oneWay) SetWriteDeadline(time.Time) error { return nil }

type giver struct {
	oneWay
	r io.Reader
}

// Give sends what r has, to its end. An error of r breaks the stream off. If r is an io.Closer, it is closed
// with the stream, which must also end a Read that waits.
func Give(r io.Reader) HalfCloser { return giver{r: r} }

func (g giver) Read(b []byte) (int, error) { return g.r.Read(b) }
func (giver) Write([]byte) (int, error)    { return 0, errOneWay }
func (g giver) Close() error {
	if c, ok := g.r.(io.Closer); ok {
		return c.Close()
	}
	return nil
}

type taker struct {
	oneWay
	w   io.Writer
	end func(whole bool)

	mu    sync.Mutex
	whole bool
}

// Take writes what arrives to w. An error of w breaks the stream off. end is called once, before the channel
// of Mux.Start is closed, and says whether everything has arrived. It must also end a Write that waits.
func Take(w io.Writer, end func(whole bool)) HalfCloser { return &taker{w: w, end: end} }

func (*taker) Read([]byte) (int, error)      { return 0, io.EOF }
func (t *taker) Write(b []byte) (int, error) { return t.w.Write(b) }
func (t *taker) CloseWrite() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.whole = true
	return nil
}

func (t *taker) Close() error {
	t.mu.Lock()
	whole := t.whole
	t.mu.Unlock()
	t.end(whole)
	return nil
}

// ErrBroken means that a load has not arrived whole.
var ErrBroken = errors.New("The connection was lost before everything had arrived.")

// ErrLoadTooLarge means that a load is larger than TakeAll was told to take.
var ErrLoadTooLarge = errors.New("This is too large.")

type limited struct {
	max int

	mu   sync.Mutex // a Write may still run when the stream has ended
	data []byte
	err  error
}

func (l *limited) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.data)+len(b) > l.max {
		l.err = ErrLoadTooLarge
		return 0, l.err
	}
	l.data = append(l.data, b...)
	return len(b), nil
}

// TakeAll waits for a load of at most max bytes.
func TakeAll(m *Mux, id uint32, max int) ([]byte, error) {
	l, all := &limited{max: max}, false
	<-m.Start(id, Take(l, func(whole bool) { all = whole }))
	l.mu.Lock()
	defer l.mu.Unlock()
	switch {
	case l.err != nil:
		return nil, l.err
	case !all:
		return nil, ErrBroken
	}
	return l.data, nil
}

// TakeStream hands a load to read while it arrives. read gets an error instead of the end if the load is
// broken off. What it returns counts only if the rest of the load arrives too.
func TakeStream[T any](m *Mux, id uint32, read func(io.Reader) (T, error)) (T, error) {
	r, w := io.Pipe()
	done := m.Start(id, Take(w, func(whole bool) {
		if whole {
			w.Close()
		} else {
			w.CloseWithError(ErrBroken)
		}
	}))
	out, err := read(r)
	if err != nil {
		r.CloseWithError(err) // which breaks the stream off
		m.Reset(id)           // also if nothing more arrives
	}
	<-done
	return out, err
}

// GiveAll sends a load, and reports whether all of it was taken.
func GiveAll(m *Mux, id uint32, r io.Reader) bool {
	g := &counted{Reader: r}
	<-m.Start(id, Give(g))
	return g.ended.Load()
}

// counted notes that the end was read. The Mux does that before it closes the stream.
type counted struct {
	io.Reader
	ended atomic.Bool
}

func (c *counted) Read(b []byte) (int, error) {
	n, err := c.Reader.Read(b)
	if errors.Is(err, io.EOF) {
		c.ended.Store(true)
	}
	return n, err
}

func (c *counted) Close() error {
	if r, ok := c.Reader.(io.Closer); ok {
		return r.Close()
	}
	return nil
}

// Written returns what write writes, for Give. write runs once something is read, and gets an error when the
// stream ends.
func Written(write func(io.Writer) error) io.ReadCloser {
	r, w := io.Pipe()
	return &written{PipeReader: r, start: sync.OnceFunc(func() { go func() { w.CloseWithError(write(w)) }() })}
}

type written struct {
	*io.PipeReader
	start func()
}

func (w *written) Read(b []byte) (int, error) {
	w.start()
	return w.PipeReader.Read(b)
}
