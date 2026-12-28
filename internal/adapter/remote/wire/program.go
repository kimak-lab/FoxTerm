package wire

import (
	"encoding/binary"
	"errors"
	"io"
	"sync"
)

// A program that an editor runs on the host has one stream. In it, the input, the output, and the end of the program
// go in parts, each with its kind and length.

// PartKind says what a part has.
type PartKind byte

const (
	PartInput    PartKind = iota // to the program
	PartInputEnd                 // no more input
	PartSize                     // the new size of the terminal: columns and rows, 2 bytes each
	PartOutput
	PartError // what it writes to stderr
	PartExit  // the exit code in 1 byte, after which only output of programs in the background comes
)

const maxPart = 32 << 10

// Parts writes parts. It can be used by several goroutines.
type Parts struct {
	mu sync.Mutex
	w  io.Writer
}

func NewParts(w io.Writer) *Parts { return &Parts{w: w} }

// Write sends one part, with at most 32 KB.
func (p *Parts) Write(kind PartKind, data []byte) error {
	if len(data) > maxPart {
		return errors.New("a part is too large")
	}
	body := make([]byte, 5, 5+len(data))
	body[0] = byte(kind)
	binary.BigEndian.PutUint32(body[1:], uint32(len(data)))
	p.mu.Lock()
	defer p.mu.Unlock()
	_, err := p.w.Write(append(body, data...))
	return err
}

// Size sends the size of the terminal.
func (p *Parts) Size(cols, rows int) error {
	return p.Write(PartSize, binary.BigEndian.AppendUint16(binary.BigEndian.AppendUint16(nil, uint16(cols)), uint16(rows)))
}

// Copy sends all that r has as parts of a kind.
func (p *Parts) Copy(kind PartKind, r io.Reader) error {
	buf := make([]byte, maxPart)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			if err := p.Write(kind, buf[:n]); err != nil {
				return err
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return err
		}
	}
}

// ReadPart reads the next part. The error is io.EOF if there is none.
func ReadPart(r io.Reader) (PartKind, []byte, error) {
	var head [5]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return 0, nil, err
	}
	n := binary.BigEndian.Uint32(head[1:])
	if n > maxPart {
		return 0, nil, errors.New("a part is too large")
	}
	data := make([]byte, n)
	if _, err := io.ReadFull(r, data); err != nil {
		return 0, nil, io.ErrUnexpectedEOF
	}
	return PartKind(head[0]), data, nil
}

// ParseSize reads a PartSize.
func ParseSize(data []byte) (cols, rows int, ok bool) {
	if len(data) != 4 {
		return 0, 0, false
	}
	return int(binary.BigEndian.Uint16(data)), int(binary.BigEndian.Uint16(data[2:])), true
}
