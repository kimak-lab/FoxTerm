// Package wire is how two computers with FoxTerm talk to each other: TLS between the two apps, and
// in it frames with JSON or terminal output. It knows nothing about what the messages mean.
//
// The connection can be anything that carries bytes, such as the input and output of ssh.
package wire

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
)

// Kind tells what a frame has.
type Kind byte

const (
	JSON   Kind = 0
	Output Kind = 1
)

// The host accepts less than it sends, because screens are larger than anything it is asked.
const (
	MaxToHost   = 1 << 20
	MaxToClient = 8 << 20
)

// header is the length of the body as 4 bytes, the highest first, and the kind.
const header = 5

// Reader reads frames. It must not be used by several goroutines at once.
type Reader struct {
	r   io.Reader
	max int
}

// NewReader returns a reader that refuses frames with a body of more than max bytes.
func NewReader(r io.Reader, max int) *Reader { return &Reader{r, max} }

// Next returns the next frame. The error is io.EOF only if the connection ended between two frames.
func (r *Reader) Next() (Kind, []byte, error) {
	var h [header]byte
	if _, err := io.ReadFull(r.r, h[:]); err != nil {
		return 0, nil, err
	}
	size, kind := binary.BigEndian.Uint32(h[:]), Kind(h[4])
	if uint64(size) > uint64(r.max) {
		return 0, nil, fmt.Errorf("a frame has %d bytes, more than the limit of %d", size, r.max)
	}
	if kind != JSON && kind != Output {
		return 0, nil, fmt.Errorf("unknown kind of frame: %d", kind)
	}
	// Memory is only used for what really arrives, not for what the header promises.
	var body bytes.Buffer
	if _, err := io.CopyN(&body, r.r, int64(size)); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return 0, nil, err
	}
	return kind, body.Bytes(), nil
}

// Writer writes frames. It can be used by several goroutines at once.
type Writer struct {
	mu  sync.Mutex
	w   io.Writer
	max int
}

// NewWriter returns a writer that refuses frames that the other side would refuse.
func NewWriter(w io.Writer, max int) *Writer { return &Writer{w: w, max: max} }

func (w *Writer) write(kind Kind, parts ...[]byte) error {
	size := 0
	for _, p := range parts {
		size += len(p)
	}
	if size > w.max {
		return fmt.Errorf("a frame would have %d bytes, more than the limit of %d", size, w.max)
	}
	frame := make([]byte, header, header+size)
	binary.BigEndian.PutUint32(frame, uint32(size))
	frame[4] = byte(kind)
	for _, p := range parts {
		frame = append(frame, p...)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	_, err := w.w.Write(frame)
	return err
}

func (w *Writer) JSON(v any) error {
	body, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return w.write(JSON, body)
}

// Output writes output of a terminal. watch says which of the terminals that the client watches.
func (w *Writer) Output(watch uint32, data []byte) error {
	return w.write(Output, binary.BigEndian.AppendUint32(nil, watch), data)
}

// ParseOutput splits the body of an output frame.
func ParseOutput(body []byte) (watch uint32, data []byte, err error) {
	if len(body) < 4 {
		return 0, nil, errors.New("an output frame is too short")
	}
	return binary.BigEndian.Uint32(body), body[4:], nil
}

// Decode reads the JSON of a message into v. A field that this version does not know is an error,
// because ignoring it could do something else than the other side asked for.
func Decode(body []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(body))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if _, err := d.Token(); err != io.EOF {
		return errors.New("there is something after the message")
	}
	return nil
}
