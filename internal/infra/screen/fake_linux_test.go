package screen

import (
	"bufio"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"
)

// The test program is also GStreamer, under its name.
func TestMain(m *testing.M) {
	if filepath.Base(os.Args[0]) == "gst-launch-1.0" {
		fakeGStreamer()
		return
	}
	os.Exit(m.Run())
}

// packet makes an RTP packet with a part of a picture.
func packet(data []byte, last bool) []byte {
	b := make([]byte, rtpHeader, rtpHeader+1+len(data))
	b[0], b[1] = 0x80, 96
	if last {
		b[1] |= 0x80
	}
	b = append(append(b, 0x10), data...)
	return append(binary.BigEndian.AppendUint16(nil, uint16(len(b))), b...)
}

func keyPicture(width, height, size int) []byte {
	b := []byte{0x10, 0, 0, 0x9d, 0x01, 0x2a, byte(width), byte(width >> 8), byte(height), byte(height >> 8)}
	return append(b, make([]byte, size)...)
}

func fakeGStreamer() {
	line := strings.Join(os.Args, " ")
	if _, err := os.NewFile(videoFile, "pipewire").Stat(); err != nil {
		fmt.Fprintln(os.Stderr, "no connection to PipeWire")
		os.Exit(1)
	}
	if strings.Contains(line, fmt.Sprintf("fd=%d sync", shapeFile)) {
		pixels := make([]byte, shapeSize*shapeSize*4)
		for y := range shapeSize / 2 {
			for x := range shapeSize / 4 {
				pixels[(y*shapeSize+x)*4+3] = 255
			}
		}
		go func() {
			time.Sleep(20 * time.Millisecond) // the video can be faster
			if _, err := os.NewFile(shapeFile, "shape").Write(pixels); err != nil {
				os.Exit(1)
			}
		}()
	}
	var asked atomic.Bool
	asked.Store(true) // the first one is complete too
	go func() {
		m := make([]byte, 100)
		for {
			n, err := os.NewFile(askFile, "asked").Read(m)
			if err != nil {
				return
			}
			if string(m[:n]) != "\x81\xce\x00\x02\x00\x00\x00\x02\x00\x00\x00\x01" {
				fmt.Fprintf(os.Stderr, "asked %x", m[:n])
				os.Exit(1)
			}
			asked.Store(true)
		}
	}()
	for i := 0; ; i++ {
		p := []byte{1, byte(i), byte(i >> 8)}
		if asked.Swap(false) {
			p = keyPicture(1920, 1080, 5)
		}
		if _, err := os.Stdout.Write(packet(p, true)); err != nil {
			os.Exit(1)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// fakeDesktop is a desktop on a bus of its own: the portal, the screen saver, and the shell.
type fakeDesktop struct {
	t    *testing.T
	conn *dbus.Conn
	bus  string

	mu        sync.Mutex
	streams   bool
	granted   uint32
	refuse    uint32 // the code of the answer to Start
	silent    bool   // Start waits for a user who does not answer
	tokens    []string
	next      string
	chosen    func() // is called once the desktop has a token
	calls     []string
	locked    bool
	extension map[string]dbus.Variant
	session   dbus.ObjectPath
	input     *fakeInput

	clipboard bool // the user allows it
	asked     bool // RequestClipboard was called for the session
	offered   []string
	copied    map[string][]byte // by another program
	serial    uint32
	pasted    map[uint32]chan []byte // what a program gets, after SelectionWriteDone. nil if that failed.
	written   map[uint32]chan []byte // what was written, before SelectionWriteDone
}

// copy puts something into the clipboard, as another program does.
func (d *fakeDesktop) copy(contents map[string][]byte) {
	types := []string{}
	for t := range contents {
		types = append(types, t)
	}
	d.set(func() { d.copied, d.offered = contents, nil })
	d.owner(types, false)
}

func (d *fakeDesktop) owner(types []string, mine bool) {
	d.mu.Lock()
	session := d.session
	d.mu.Unlock()
	_ = d.conn.Emit(portalPath, clipboardInterface+".SelectionOwnerChanged", session, options{"mime_types": dbus.MakeVariant(types), "session_is_owner": dbus.MakeVariant(mine)})
}

// emptied says that nobody has the clipboard anymore, such as after a program has ended. GNOME leaves out the types then.
func (d *fakeDesktop) emptied() {
	d.mu.Lock()
	session := d.session
	d.mu.Unlock()
	_ = d.conn.Emit(portalPath, clipboardInterface+".SelectionOwnerChanged", session, options{"session_is_owner": dbus.MakeVariant(false)})
}

// paste asks for the clipboard, as another program does.
func (d *fakeDesktop) paste(mime string) <-chan []byte {
	d.mu.Lock()
	d.serial++
	serial, session, got := d.serial, d.session, make(chan []byte, 1)
	d.pasted[serial] = got
	d.mu.Unlock()
	_ = d.conn.Emit(portalPath, clipboardInterface+".SelectionTransfer", session, mime, serial)
	return got
}

// pipe returns the number of the end for the other side too, which gets a copy of it.
func (d *fakeDesktop) pipe(reads bool) (r, w *os.File, theirs dbus.UnixFD, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if r, w, err = os.Pipe(); err != nil {
		return nil, nil, 0, err
	}
	end := w
	if reads {
		end = r
	}
	theirs = dbus.UnixFD(end.Fd())
	closeEnd := func() { d.mu.Lock(); end.Close(); d.mu.Unlock() }
	time.AfterFunc(200*time.Millisecond, closeEnd) // they have theirs by then
	return r, w, theirs, nil
}

func (d *fakeDesktop) clipboardMethods() map[string]any {
	return map[string]any{
		"RequestClipboard": func(dbus.ObjectPath, options) *dbus.Error {
			d.called("clipboard")
			d.set(func() { d.asked = true })
			return nil
		},
		"SetSelection": func(_ dbus.ObjectPath, o options) *dbus.Error {
			types := mimeTypes(o["mime_types"])
			d.set(func() { d.offered, d.copied = types, nil })
			d.owner(types, len(types) > 0)
			return nil
		},
		"SelectionRead": func(_ dbus.ObjectPath, mime string) (dbus.UnixFD, *dbus.Error) {
			d.mu.Lock()
			data, ok := d.copied[mime]
			d.mu.Unlock()
			if !ok {
				return 0, dbus.MakeFailedError(fmt.Errorf("no %s", mime))
			}
			_, w, theirs, err := d.pipe(true)
			if err != nil {
				return 0, dbus.MakeFailedError(err)
			}
			go func() { _, _ = w.Write(data); w.Close() }()
			return theirs, nil
		},
		"SelectionWrite": func(_ dbus.ObjectPath, serial uint32) (dbus.UnixFD, *dbus.Error) {
			r, _, theirs, err := d.pipe(false)
			if err != nil {
				return 0, dbus.MakeFailedError(err)
			}
			all := make(chan []byte, 1)
			go func() {
				data, _ := io.ReadAll(r)
				r.Close()
				all <- data
			}()
			d.set(func() { d.written[serial] = all })
			d.called("write")
			return theirs, nil
		},
		"SelectionWriteDone": func(_ dbus.ObjectPath, serial uint32, ok bool) *dbus.Error {
			d.mu.Lock()
			defer d.mu.Unlock()
			all, got := d.written[serial], d.pasted[serial]
			go func() {
				data := <-all
				if !ok {
					data = nil
				}
				got <- data
			}()
			return nil
		},
	}
}

func newDesktop(t *testing.T) *fakeDesktop {
	t.Helper()
	if _, err := exec.LookPath("dbus-daemon"); err != nil {
		t.Skip("no dbus-daemon")
	}
	// Without folders of services, so that nothing of the real desktop is started.
	config := filepath.Join(t.TempDir(), "bus.conf")
	if err := os.WriteFile(config, []byte(`<busconfig><type>session</type><listen>unix:tmpdir=/tmp</listen><policy context="default">`+
		`<allow send_destination="*" eavesdrop="true"/><allow eavesdrop="true"/><allow own="*"/></policy></busconfig>`), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("dbus-daemon", "--config-file="+config, "--nofork", "--print-address")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	address, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	d := &fakeDesktop{t: t, bus: strings.TrimSpace(address), streams: true, granted: devices, next: "token-1", extension: map[string]dbus.Variant{},
		clipboard: true, pasted: map[uint32]chan []byte{}, written: map[uint32]chan []byte{}}
	if d.conn, err = dbus.Connect(d.bus); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.conn.Close() })
	export := func(name string, path dbus.ObjectPath, iface string, methods map[string]any) {
		t.Helper()
		if err := d.conn.ExportMethodTable(methods, path, iface); err != nil {
			t.Fatal(err)
		}
		if _, err := d.conn.RequestName(name, dbus.NameFlagDoNotQueue); err != nil {
			t.Fatal(err)
		}
	}
	export(portalName, portalPath, remoteDesktop, map[string]any{
		"CreateSession": func(o options, from dbus.Sender) (dbus.ObjectPath, *dbus.Error) {
			token, _ := o["session_handle_token"].Value().(string)
			d.mu.Lock()
			d.asked = false
			d.session = dbus.ObjectPath("/org/freedesktop/portal/desktop/session/x/" + token)
			_ = d.conn.ExportMethodTable(map[string]any{"Close": func() *dbus.Error { d.called("session close"); return nil }}, d.session, sessionInterface)
			session := string(d.session)
			d.mu.Unlock()
			return d.answer(from, o, 0, options{"session_handle": dbus.MakeVariant(session)}), nil
		},
		"SelectDevices": func(_ dbus.ObjectPath, o options, from dbus.Sender) (dbus.ObjectPath, *dbus.Error) {
			token, _ := o["restore_token"].Value().(string)
			d.mu.Lock()
			d.tokens = append(d.tokens, token)
			chosen := d.chosen
			d.mu.Unlock()
			if chosen != nil {
				chosen()
			}
			return d.answer(from, o, 0, options{}), nil
		},
		"Start": func(_ dbus.ObjectPath, _ string, o options, from dbus.Sender) (dbus.ObjectPath, *dbus.Error) {
			d.mu.Lock()
			defer d.mu.Unlock()
			if d.silent {
				return d.request(from, o), nil
			}
			r := options{"devices": dbus.MakeVariant(d.granted)}
			if d.asked {
				r["clipboard_enabled"] = dbus.MakeVariant(d.clipboard)
			}
			if d.next != "" {
				r["restore_token"] = dbus.MakeVariant(d.next)
			}
			if d.streams {
				type stream struct {
					Node  uint32
					Props options
				}
				r["streams"] = dbus.MakeVariant([]stream{{42, options{"mapping_id": dbus.MakeVariant("right")}}})
			}
			return d.answer(from, o, d.refuse, r), nil
		},
		"ConnectToEIS": func(dbus.ObjectPath, options) (dbus.UnixFD, *dbus.Error) {
			d.called("eis")
			input, fd := startInput(t)
			d.mu.Lock()
			d.input = input
			d.mu.Unlock()
			return dbus.UnixFD(fd), nil
		},
	})
	export(portalName, portalPath, clipboardInterface, d.clipboardMethods())
	export(portalName, portalPath, screenCast, map[string]any{
		"SelectSources": func(_ dbus.ObjectPath, o options, from dbus.Sender) (dbus.ObjectPath, *dbus.Error) {
			d.called(fmt.Sprintf("sources %v", o["types"].Value()))
			return d.answer(from, o, 0, options{}), nil
		},
		"OpenPipeWireRemote": func(dbus.ObjectPath, options) (dbus.UnixFD, *dbus.Error) {
			fd, err := unix.Open(os.DevNull, unix.O_RDONLY|unix.O_CLOEXEC, 0)
			if err != nil {
				return 0, dbus.MakeFailedError(err)
			}
			t.Cleanup(func() { unix.Close(fd) })
			return dbus.UnixFD(fd), nil
		},
	})
	export(portalName, portalPath, "org.freedesktop.DBus.Properties", map[string]any{
		"Get": func(iface, name string) (dbus.Variant, *dbus.Error) {
			return dbus.MakeVariant(map[string]uint32{"version": 2, "AvailableDeviceTypes": 7, "AvailableSourceTypes": 7}[name]), nil
		},
	})
	for _, v := range screenSavers {
		export(v.name, v.path, v.name, map[string]any{
			"GetActive": func() (bool, *dbus.Error) { d.mu.Lock(); defer d.mu.Unlock(); return d.locked, nil },
			"Lock":      func() *dbus.Error { d.called("lock " + v.name); d.lock(true); return nil },
			"Inhibit":   func(app, reason string) (uint32, *dbus.Error) { d.called("inhibit"); return 7, nil },
			"UnInhibit": func(cookie uint32) *dbus.Error { d.called(fmt.Sprintf("uninhibit %d", cookie)); return nil },
		})
	}
	export("org.gnome.Shell", "/org/gnome/Shell", "org.gnome.Shell.Extensions", map[string]any{
		"GetExtensionInfo": func(id string) (map[string]dbus.Variant, *dbus.Error) {
			d.mu.Lock()
			defer d.mu.Unlock()
			if id != extensionID {
				return nil, dbus.MakeFailedError(fmt.Errorf("asked for %s", id))
			}
			return d.extension, nil
		},
	})
	return d
}

func (d *fakeDesktop) called(what string) {
	d.mu.Lock()
	d.calls = append(d.calls, what)
	d.mu.Unlock()
}

func (d *fakeDesktop) did(what string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, c := range d.calls {
		if c == what {
			return true
		}
	}
	return false
}

func (d *fakeDesktop) set(change func()) { d.mu.Lock(); change(); d.mu.Unlock() }

// lock tells it with both signals, as GNOME does.
func (d *fakeDesktop) lock(on bool) {
	d.set(func() { d.locked = on })
	for _, v := range screenSavers {
		_ = d.conn.Emit(v.path, v.name+".ActiveChanged", on)
	}
}

func (d *fakeDesktop) request(from dbus.Sender, o options) dbus.ObjectPath {
	token, _ := o["handle_token"].Value().(string)
	path := dbus.ObjectPath("/org/freedesktop/portal/desktop/request/" + strings.ReplaceAll(strings.TrimPrefix(string(from), ":"), ".", "_") + "/" + token)
	_ = d.conn.ExportMethodTable(map[string]any{"Close": func() *dbus.Error { d.called("request close"); return nil }}, path, requestInterface)
	return path
}

func (d *fakeDesktop) answer(from dbus.Sender, o options, code uint32, r options) dbus.ObjectPath {
	path := d.request(from, o)
	_ = d.conn.Emit(path, requestInterface+".Response", code, r)
	return path
}

// system returns the one under test, on this desktop.
func (d *fakeDesktop) system() *system {
	d.t.Helper()
	s := New(filepath.Join(d.t.TempDir(), "screen")).(*system)
	s.connect = func() (*dbus.Conn, error) { return dbus.Connect(d.bus) }
	s.look = func(string) (string, error) { return "", nil }
	s.inspect = func(ctx context.Context, element string) error { return nil }
	bin := d.t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		d.t.Fatal(err)
	}
	if err := os.Symlink(exe, filepath.Join(bin, "gst-launch-1.0")); err != nil {
		d.t.Fatal(err)
	}
	d.t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return s
}

// fakeInput is the desktop end of the ei protocol. It writes down what it is asked.
type fakeInput struct {
	conn net.Conn

	mu       sync.Mutex
	kinds    map[uint64]string
	got      []string
	versions map[string]uint32
}

const (
	fakeConn, fakeSeat, fakeMouse, fakeBoard = 1<<56 + iota, 1<<56 + 1 + iota, 1<<56 + 2 + iota, 1<<56 + 3 + iota
	fakeMove, fakeWheel, fakeClick, fakeKeys = 1<<57 + 1, 1<<57 + 2, 1<<57 + 3, 1<<57 + 4
)

// startInput also returns the other end, which is closed after the test.
func startInput(t *testing.T) (*fakeInput, int) {
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Error(err)
		return nil, -1
	}
	ours := os.NewFile(uintptr(fds[0]), "desktop")
	conn, err := net.FileConn(ours)
	ours.Close()
	if err != nil {
		t.Error(err)
		return nil, -1
	}
	f := &fakeInput{conn: conn, kinds: map[uint64]string{0: "handshake", fakeConn: "connection", fakeSeat: "seat", fakeMouse: "device", fakeBoard: "device",
		fakeMove: "move", fakeWheel: "wheel", fakeClick: "button", fakeKeys: "key"}, versions: map[string]uint32{}}
	t.Cleanup(func() { conn.Close(); unix.Close(fds[1]) })
	f.send(eiMessage(0, 0, eiNumbers(1)))
	go f.serve()
	return f, fds[1]
}

func (f *fakeInput) send(m []byte) { _, _ = f.conn.Write(m) }

func id(n uint64) []byte { return binary.NativeEndian.AppendUint64(nil, n) }

func (f *fakeInput) serve() {
	r := bufio.NewReader(f.conn)
	for {
		h := make([]byte, eiHeader)
		if _, err := readFull(r, h); err != nil {
			return
		}
		body := make([]byte, binary.NativeEndian.Uint32(h[8:])-eiHeader)
		if _, err := readFull(r, body); err != nil {
			return
		}
		a := &eiArgs{data: body}
		number := binary.NativeEndian.Uint32(h[12:])
		f.mu.Lock()
		kind := f.kinds[binary.NativeEndian.Uint64(h)]
		f.mu.Unlock()
		switch fmt.Sprint(kind, " ", number) {
		case "handshake 4":
			f.mu.Lock()
			f.versions[a.string()] = a.uint32()
			f.mu.Unlock()
		case "handshake 1":
			f.send(eiMessage(0, 2, eiNumbers(1), id(fakeConn), eiNumbers(1)))
			f.send(eiMessage(fakeConn, 3, id(99), eiNumbers(1))) // ping
			f.mu.Lock()
			f.kinds[99] = "ping"
			f.mu.Unlock()
			f.send(eiMessage(fakeConn, 1, id(fakeSeat), eiNumbers(1)))
			for i, name := range []string{eiPointer, eiScroll, eiButton, eiKeyboard, "ei_touchscreen"} {
				f.send(eiMessage(fakeSeat, 2, id(1<<i), eiString(name)))
			}
			f.send(eiMessage(fakeSeat, 3))
		case "seat 1":
			f.note(fmt.Sprintf("bind %d", a.uint64()))
			f.send(eiMessage(fakeSeat, 4, id(fakeMouse), eiNumbers(2)))
			f.send(eiMessage(fakeMouse, 12, eiString("left")))
			f.send(eiMessage(fakeMouse, 4, eiNumbers(0, 0, 1000, 500, math.Float32bits(1))))
			f.send(eiMessage(fakeMouse, 12, eiString("right")))
			f.send(eiMessage(fakeMouse, 4, eiNumbers(1000, 100, 800, 400, math.Float32bits(2))))
			f.send(eiMessage(fakeMouse, 5, id(fakeMove), eiString(eiPointer), eiNumbers(1)))
			f.send(eiMessage(fakeMouse, 5, id(fakeWheel), eiString(eiScroll), eiNumbers(1)))
			f.send(eiMessage(fakeMouse, 5, id(fakeClick), eiString(eiButton), eiNumbers(1)))
			f.send(eiMessage(fakeMouse, 6))
			f.send(eiMessage(fakeMouse, 7, eiNumbers(2)))
			f.send(eiMessage(fakeSeat, 4, id(fakeBoard), eiNumbers(2)))
			f.send(eiMessage(fakeBoard, 5, id(fakeKeys), eiString(eiKeyboard), eiNumbers(1)))
			f.send(eiMessage(fakeBoard, 6))
			f.send(eiMessage(fakeBoard, 7, eiNumbers(3)))
		case "ping 0":
			f.note("pong")
		case "device 1":
			f.note("start")
		case "move 1":
			f.note(fmt.Sprintf("move %g %g", math.Float32frombits(a.uint32()), math.Float32frombits(a.uint32())))
		case "wheel 2":
			f.note(fmt.Sprintf("wheel %d %d", int32(a.uint32()), int32(a.uint32())))
		case "button 1", "key 1":
			f.note(fmt.Sprintf("%s %d %d", kind, a.uint32(), a.uint32()))
		}
	}
}

func readFull(r *bufio.Reader, b []byte) (int, error) {
	for n := 0; n < len(b); {
		m, err := r.Read(b[n:])
		if n += m; err != nil {
			return n, err
		}
	}
	return len(b), nil
}

func (f *fakeInput) note(what string) { f.mu.Lock(); f.got = append(f.got, what); f.mu.Unlock() }

// inputs returns what came after the start.
func (f *fakeInput) inputs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := []string{}
	for _, g := range f.got {
		if g != "start" && g != "pong" && !strings.HasPrefix(g, "bind") {
			out = append(out, g)
		}
	}
	return out
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("this did not happen: %s", what)
		}
	}
}
