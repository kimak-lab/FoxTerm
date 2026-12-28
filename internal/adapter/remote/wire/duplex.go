package wire

import (
	"io"
	"net"
	"time"
)

// Duplex returns the two ends of a connection inside of this program, whose directions can be ended one by one. A
// write waits until the other end has read it. If an end is closed before it has ended its direction, the other one
// reads an error, and not just the end.
func Duplex() (a, b HalfCloser) {
	ar, bw := io.Pipe()
	br, aw := io.Pipe()
	return &duplex{ar, aw}, &duplex{br, bw}
}

type duplex struct {
	r *io.PipeReader
	w *io.PipeWriter
}

func (d *duplex) Read(p []byte) (int, error)  { return d.r.Read(p) }
func (d *duplex) Write(p []byte) (int, error) { return d.w.Write(p) }
func (d *duplex) CloseWrite() error           { return d.w.Close() }

func (d *duplex) Close() error {
	_ = d.w.CloseWithError(io.ErrUnexpectedEOF) // this does nothing after CloseWrite
	return d.r.Close()
}

func (d *duplex) LocalAddr() net.Addr              { return duplexAddr{} }
func (d *duplex) RemoteAddr() net.Addr             { return duplexAddr{} }
func (d *duplex) SetDeadline(time.Time) error      { return nil }
func (d *duplex) SetReadDeadline(time.Time) error  { return nil }
func (d *duplex) SetWriteDeadline(time.Time) error { return nil }

type duplexAddr struct{}

func (duplexAddr) Network() string { return "duplex" }
func (duplexAddr) String() string  { return "duplex" }
