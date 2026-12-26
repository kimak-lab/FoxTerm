package screen

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"net"
	"os"
	"slices"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// ei sends mouse and keyboard input to the desktop, with the protocol of libei.
//
// The portal also has methods for each kind of input. They do not do: with a scale of 200%, GNOME takes
// a place in pixels of the picture, but the portal refuses the ones outside of the smaller logical size,
// so only a quarter of the screen can be reached.
//
// Protocol: https://libinput.pages.freedesktop.org/libei/. A message is the ID of an object (8 bytes),
// the length of the message (4), the number of the request or event (4), and the arguments, each in
// steps of 4 bytes and in the byte order of this computer.
type ei struct {
	conn *net.UnixConn
	// done is closed when the connection has ended.
	done chan struct{}

	mu      sync.Mutex
	objects map[uint64]string // the interface of each object
	devices []*eiDevice
	serial  uint32
	wanted  uint64 // the capabilities of the seat that are needed
	mapping string
	x, y    int32
	pressed []press    // what is down, the oldest first
	rest    [2]float64 // of the wheel, less than a step
}

// eiDevice is a virtual device. GNOME has one for the keyboard and one for the mouse.
type eiDevice struct {
	id        uint64
	version   uint32
	parts     map[string]uint64 // the objects of the device, by interface
	regions   []region
	mapping   string // for the next region
	resumed   bool
	emulating uint32 // how often
}

// region is a part of the desktop where the mouse can go, in logical pixels.
type region struct {
	mapping    string // the same as the one of the stream that shows it
	x, y, w, h uint32
}

type press struct {
	part string
	code uint32
}

const (
	eiConnection = "ei_connection"
	eiPingpong   = "ei_pingpong"
	eiSeat       = "ei_seat"
	eiDeviceName = "ei_device"
	eiPointer    = "ei_pointer_absolute"
	eiScroll     = "ei_scroll"
	eiButton     = "ei_button"
	eiKeyboard   = "ei_keyboard"

	eiHeader     = 16
	maxEiMessage = 64 << 10
	// eiWriteTimeout ends the connection if the desktop does not read what is sent.
	eiWriteTimeout = time.Second
	wheelStep      = 120
)

// eiVersions has what this app understands. Version 2 of a device tells the mapping of regions.
var eiVersions = []struct {
	name    string
	version uint32
}{
	{eiConnection, 1}, {"ei_callback", 1}, {eiPingpong, 1}, {eiSeat, 1}, {eiDeviceName, 2},
	{eiPointer, 1}, {eiScroll, 1}, {eiButton, 1}, {eiKeyboard, 1},
}

// newEI takes over the file. mapping, x, and y tell which region the picture shows.
func newEI(f *os.File, mapping string, x, y int32) (*ei, error) {
	c, err := net.FileConn(f)
	f.Close()
	if err != nil {
		return nil, err
	}
	conn, ok := c.(*net.UnixConn)
	if !ok {
		c.Close()
		return nil, errors.New("the input of the desktop is not a socket")
	}
	e := &ei{conn: conn, done: make(chan struct{}), objects: map[uint64]string{0: "ei_handshake"}, mapping: mapping, x: x, y: y}
	go func() {
		defer close(e.done)
		defer conn.Close()
		_ = e.read()
	}()
	return e, nil
}

func (e *ei) close() {
	e.release()
	e.conn.Close()
	<-e.done
}

// works reports whether the desktop still takes input.
func (e *ei) works() bool {
	select {
	case <-e.done:
		return false
	default:
		return true
	}
}

func (e *ei) read() error {
	var got []byte
	part, control := make([]byte, 16<<10), make([]byte, 256)
	for {
		n, extra, _, _, err := e.conn.ReadMsgUnix(part, control)
		closeFiles(control[:extra])
		if err != nil {
			return err
		}
		if n == 0 {
			return errors.New("the desktop has closed the connection")
		}
		got = append(got, part[:n]...)
		for len(got) >= eiHeader {
			size := binary.NativeEndian.Uint32(got[8:])
			if size < eiHeader || size > maxEiMessage {
				return fmt.Errorf("a message has %d bytes", size)
			}
			if len(got) < int(size) {
				break
			}
			a := eiArgs{data: got[eiHeader:size]}
			if err := e.event(binary.NativeEndian.Uint64(got), binary.NativeEndian.Uint32(got[12:]), &a); err != nil {
				return err
			}
			got = got[size:]
		}
	}
}

// closeFiles closes the files that come with a message, such as the keymap. FoxTerm needs none.
func closeFiles(control []byte) {
	messages, _ := syscall.ParseSocketControlMessage(control)
	for _, m := range messages {
		files, _ := syscall.ParseUnixRights(&m)
		for _, fd := range files {
			syscall.Close(fd)
		}
	}
}

// eiArgs reads arguments. After one that is not there, bad is set and the others are empty.
type eiArgs struct {
	data []byte
	bad  bool
}

func (a *eiArgs) take(n int) []byte {
	if a.bad || n > len(a.data) {
		a.bad = true
		return make([]byte, 8)
	}
	out := a.data[:n]
	a.data = a.data[n:]
	return out
}

func (a *eiArgs) uint32() uint32 { return binary.NativeEndian.Uint32(a.take(4)) }
func (a *eiArgs) uint64() uint64 { return binary.NativeEndian.Uint64(a.take(8)) }

// string has its length with a zero at the end. The length is 0 for none.
func (a *eiArgs) string() string {
	n := a.uint32()
	if n == 0 || n > maxEiMessage {
		a.bad = a.bad || n != 0
		return ""
	}
	body := a.take(int(n+3) &^ 3)
	if a.bad {
		return ""
	}
	return string(body[:n-1])
}

func eiString(s string) []byte {
	b := binary.NativeEndian.AppendUint32(nil, uint32(len(s)+1))
	b = append(b, s...)
	return append(b, make([]byte, 4-len(s)%4)...)
}

func eiNumbers(numbers ...uint32) []byte {
	var b []byte
	for _, n := range numbers {
		b = binary.NativeEndian.AppendUint32(b, n)
	}
	return b
}

func eiMessage(id uint64, request uint32, args ...[]byte) []byte {
	size := eiHeader
	for _, a := range args {
		size += len(a)
	}
	b := binary.NativeEndian.AppendUint64(make([]byte, 0, size), id)
	b = append(b, eiNumbers(uint32(size), request)...)
	for _, a := range args {
		b = append(b, a...)
	}
	return b
}

func (e *ei) sendLocked(messages ...[]byte) {
	_ = e.conn.SetWriteDeadline(time.Now().Add(eiWriteTimeout))
	if _, err := e.conn.Write(slices.Concat(messages...)); err != nil {
		e.conn.Close() // half a message may have been sent
	}
}

// event handles a message of the desktop. The numbers are the places of the events in the protocol.
func (e *ei) event(id uint64, number uint32, a *eiArgs) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	kind := e.objects[id]
	switch kind {
	case "ei_handshake":
		e.handshakeLocked(number, a)
	case eiConnection:
		switch number {
		case 0: // disconnected
			a.uint32()
			return fmt.Errorf("the desktop has ended the connection, reason %d: %s", a.uint32(), a.string())
		case 1: // seat
			e.objects[a.uint64()] = eiSeat
		case 3: // ping
			e.sendLocked(eiMessage(a.uint64(), 0, make([]byte, 8)))
		}
	case eiSeat:
		switch number {
		case 2: // capability
			mask := a.uint64()
			if slices.Contains([]string{eiPointer, eiScroll, eiButton, eiKeyboard}, a.string()) {
				e.wanted |= mask
			}
		case 3: // done
			e.sendLocked(eiMessage(id, 1, binary.NativeEndian.AppendUint64(nil, e.wanted)))
		case 4: // device
			d := &eiDevice{id: a.uint64(), version: a.uint32(), parts: map[string]uint64{}}
			e.objects[d.id] = eiDeviceName
			e.devices = append(e.devices, d)
		}
	case eiDeviceName:
		if i := slices.IndexFunc(e.devices, func(d *eiDevice) bool { return d.id == id }); i >= 0 {
			e.deviceLocked(i, number, a)
		}
	}
	if a.bad {
		return fmt.Errorf("event %d of %q is too short", number, kind)
	}
	return nil
}

func (e *ei) handshakeLocked(number uint32, a *eiArgs) {
	switch number {
	case 0: // handshake_version
		const sender = 2
		out := [][]byte{
			eiMessage(0, 0, eiNumbers(1)),
			eiMessage(0, 2, eiNumbers(sender)),
			eiMessage(0, 3, eiString("FoxTerm")),
		}
		for _, v := range eiVersions {
			out = append(out, eiMessage(0, 4, eiString(v.name), eiNumbers(v.version)))
		}
		e.sendLocked(append(out, eiMessage(0, 1))...)
	case 2: // connection
		e.serial = a.uint32()
		delete(e.objects, 0)
		e.objects[a.uint64()] = eiConnection
	}
}

func (e *ei) deviceLocked(i int, number uint32, a *eiArgs) {
	d := e.devices[i]
	switch number {
	case 0: // destroyed
		e.serial = a.uint32()
		e.forgetLocked(d)
		delete(e.objects, d.id)
		for _, part := range d.parts {
			delete(e.objects, part)
		}
		e.devices = slices.Delete(e.devices, i, i+1)
	case 4: // region
		d.regions = append(d.regions, region{d.mapping, a.uint32(), a.uint32(), a.uint32(), a.uint32()})
		d.mapping = ""
	case 5: // interface
		part := a.uint64()
		name := a.string()
		e.objects[part], d.parts[name] = name, part
	case 7: // resumed
		e.serial = a.uint32()
		d.resumed = true
		d.emulating++
		e.sendLocked(eiMessage(d.id, 1, eiNumbers(e.serial, d.emulating)))
	case 8: // paused, which releases everything
		e.serial = a.uint32()
		d.resumed = false
		e.forgetLocked(d)
	case 12: // region_mapping_id
		d.mapping = a.string()
	}
}

// forgetLocked drops what is pressed on a device that has let go of it by itself.
func (e *ei) forgetLocked(d *eiDevice) {
	e.pressed = slices.DeleteFunc(e.pressed, func(p press) bool { return e.withLocked(p.part) == nil || d.parts[p.part] != 0 })
}

// withLocked returns a device that can be used and has a part, or nil.
func (e *ei) withLocked(part string) *eiDevice {
	for _, d := range e.devices {
		if d.resumed && d.parts[part] != 0 {
			return d
		}
	}
	return nil
}

func (e *ei) doLocked(part string, request uint32, args ...uint32) bool {
	d := e.withLocked(part)
	if d == nil {
		return false
	}
	var now unix.Timespec
	_ = unix.ClockGettime(unix.CLOCK_MONOTONIC, &now)
	e.sendLocked(eiMessage(d.parts[part], request, eiNumbers(args...)),
		eiMessage(d.id, 3, eiNumbers(e.serial), binary.NativeEndian.AppendUint64(nil, uint64(now.Nano())/1000)))
	return true
}

// ready reports whether the mouse and the keyboard can be used.
func (e *ei) ready() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.withLocked(eiPointer) != nil && e.withLocked(eiKeyboard) != nil
}

// regionLocked returns the region that the picture shows.
func (e *ei) regionLocked() (region, bool) {
	for _, d := range e.devices {
		if !d.resumed || d.parts[eiPointer] == 0 {
			continue
		}
		for _, match := range []func(region) bool{
			func(r region) bool { return r.mapping != "" && r.mapping == e.mapping },
			func(r region) bool { return r.mapping == "" && int64(r.x) == int64(e.x) && int64(r.y) == int64(e.y) },
			func(region) bool { return len(d.regions) == 1 },
		} {
			if i := slices.IndexFunc(d.regions, match); i >= 0 {
				return d.regions[i], true
			}
		}
	}
	return region{}, false
}

// move takes a place as parts of the whole picture.
func (e *ei) move(x, y float64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	r, ok := e.regionLocked()
	if !ok {
		return
	}
	// The far edges belong to the next region.
	at := func(start, size uint32, part float64) uint32 {
		return math.Float32bits(float32(float64(start) + min(max(part, 0)*float64(size), float64(size)-0.5)))
	}
	e.doLocked(eiPointer, 1, at(r.x, r.w, x), at(r.y, r.h, y))
}

func (e *ei) wheel(x, y float64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	var steps [2]int32
	for i, v := range []float64{x, y} {
		const most = 100 // notches, so that the number always fits
		v = min(max(v, -most), most)*wheelStep + e.rest[i]
		steps[i] = int32(v)
		e.rest[i] = v - float64(steps[i])
	}
	if steps != [2]int32{} {
		e.doLocked(eiScroll, 2, uint32(steps[0]), uint32(steps[1]))
	}
}

// press presses or lets go of a key or button. What is down already is not pressed again: the desktop
// repeats keys by itself.
func (e *ei) press(part string, code uint32, down bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	p := press{part, code}
	i := slices.Index(e.pressed, p)
	if down == (i >= 0) {
		return
	}
	state := uint32(0)
	if down {
		state = 1
	}
	if !e.doLocked(part, 1, code, state) {
		return
	}
	if down {
		e.pressed = append(e.pressed, p)
	} else {
		e.pressed = slices.Delete(e.pressed, i, i+1)
	}
}

func (e *ei) release() {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, p := range slices.Backward(e.pressed) {
		e.doLocked(p.part, 1, p.code, 0)
	}
	e.pressed, e.rest = nil, [2]float64{}
}
