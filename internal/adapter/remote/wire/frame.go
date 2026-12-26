// Package wire is how two computers with FoxTerm talk to each other: TLS between the two apps, and
// in it frames with JSON, terminal output, or the bytes of streams. It knows nothing about what the
// messages mean.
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
	// Stream has bytes of one of the TCP connections that a connection carries, see Mux. Only a
	// connection for streams has these frames, because earlier versions refuse them.
	Stream Kind = 2
	// Screen has a part of a picture of the screen of the host, see ScreenPart. Only a connection for the
	// screen has these frames, and only the host sends them.
	Screen Kind = 3
)

// MaxStreamData is how many bytes of a stream one frame has at most.
const MaxStreamData = 32 << 10

// A picture of a screen is sent in parts of at most MaxScreenData bytes, so that other messages can go in
// between, and has at most MaxPicture bytes. A complete picture of a large screen has much less.
const (
	MaxScreenData = 32 << 10
	MaxPicture    = 8 << 20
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
	r       io.Reader
	max     int
	streams bool
	screens bool
}

// NewReader returns a reader that refuses frames with a body of more than max bytes.
func NewReader(r io.Reader, max int) *Reader { return &Reader{r: r, max: max} }

// AllowStreams makes the reader accept Stream frames from now on. Without it, they are refused like
// other kinds that it does not know. It is called by the goroutine that reads.
func (r *Reader) AllowStreams() { r.streams = true }

// AllowScreens is like AllowStreams, for Screen frames.
func (r *Reader) AllowScreens() { r.screens = true }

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
	if kind != JSON && kind != Output && (kind != Stream || !r.streams) && (kind != Screen || !r.screens) {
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

// Stream writes bytes of a stream. No bytes means that there will be no more of them. The writer does
// not keep data.
func (w *Writer) Stream(id uint32, data []byte) error {
	if len(data) > MaxStreamData {
		return fmt.Errorf("a frame of a stream would have %d bytes, more than the limit of %d", len(data), MaxStreamData)
	}
	return w.write(Stream, binary.BigEndian.AppendUint32(nil, id), data)
}

// ParseStream splits the body of a stream frame.
func ParseStream(body []byte) (id uint32, data []byte, err error) {
	if len(body) < 4 || len(body) > 4+MaxStreamData {
		return 0, nil, fmt.Errorf("a frame of a stream has %d bytes", len(body))
	}
	return binary.BigEndian.Uint32(body), body[4:], nil
}

// ScreenPart is a part of a picture.
type ScreenPart struct {
	// First and Last are set for the first and the last part of a picture. Key means that the picture can
	// be shown without the ones before it.
	First, Last, Key bool
	// Width and Height are how much of the picture shows something, from its upper left corner.
	Width, Height uint16
	Data          []byte
}

// screenHeader is the flags as one byte, the width, and the height.
const screenHeader = 5

// Screen writes a part of a picture. The writer does not keep the data.
func (w *Writer) Screen(p ScreenPart) error {
	if len(p.Data) > MaxScreenData {
		return fmt.Errorf("a part of a picture would have %d bytes, more than the limit of %d", len(p.Data), MaxScreenData)
	}
	head := make([]byte, 1, screenHeader)
	for i, set := range []bool{p.First, p.Last, p.Key} {
		if set {
			head[0] |= 1 << i
		}
	}
	head = binary.BigEndian.AppendUint16(head, p.Width)
	head = binary.BigEndian.AppendUint16(head, p.Height)
	return w.write(Screen, head, p.Data)
}

// ParseScreen splits the body of a screen frame.
func ParseScreen(body []byte) (p ScreenPart, err error) {
	if len(body) < screenHeader || len(body) > screenHeader+MaxScreenData || body[0]>>3 != 0 {
		return p, fmt.Errorf("a frame of a screen is not valid, with %d bytes", len(body))
	}
	return ScreenPart{First: body[0]&1 != 0, Last: body[0]&2 != 0, Key: body[0]&4 != 0,
		Width: binary.BigEndian.Uint16(body[1:]), Height: binary.BigEndian.Uint16(body[3:]), Data: body[screenHeader:]}, nil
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
