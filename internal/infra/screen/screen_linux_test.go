package screen

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"

	"foxterm/internal/domain/screen"
)

func open(t *testing.T, s *system, kind screen.Kind, ask bool) screen.Capture {
	t.Helper()
	c, err := s.Open(t.Context(), kind, ask)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

func next(t *testing.T, c screen.Capture) screen.Picture {
	t.Helper()
	select {
	case p, ok := <-c.Pictures():
		if !ok {
			t.Fatalf("the capture has ended: %v", c.Err())
		}
		return p
	case <-time.After(5 * time.Second):
		t.Fatal("no picture")
		return screen.Picture{}
	}
}

func TestOpenKeepsTheChoice(t *testing.T) {
	d := newDesktop(t)
	s := d.system()
	if st := s.Status(t.Context()); !st.Supported || st.SetUp || st.Problem != "" || st.Extension != screen.ExtensionMissing {
		t.Fatalf("status before: %+v", st)
	}
	if _, err := s.Open(t.Context(), screen.Monitor, false); !errors.Is(err, screen.ErrNotSetUp) {
		t.Fatalf("opened without a choice: %v", err)
	}
	if d.did("sources 1") {
		t.Fatal("the portal was asked although nothing was set up")
	}
	if _, err := os.Stat(s.folder); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the folder is there before it is needed")
	}
	// Sharing once is no reason to let others open the screen later.
	open(t, s, screen.Monitor, true).Close()
	if s.Status(t.Context()).SetUp {
		t.Fatal("a choice for once was kept")
	}
	if control, err := s.SetUp(t.Context()); err != nil || !control {
		t.Fatal(control, err)
	}
	if !d.did("session close") {
		t.Fatal("the screen is still shared after it was set up")
	}
	c := open(t, s, screen.Monitor, true)
	if p := next(t, c); !p.Key || p.Width != 1920 || p.Height != 1080 || p.ShownWidth != 1920 || p.ShownHeight != 1080 {
		t.Fatalf("the first picture: %+v", p)
	}
	c.Close()
	if c.Err() != nil || !d.did("session close") {
		t.Fatalf("after Close: %v", c.Err())
	}
	info, err := os.Stat(filepath.Join(s.folder, tokenFile))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the token: %v %v", info, err)
	}
	// Each opening gives another token.
	d.set(func() { d.next = "token-2" })
	open(t, s, screen.Monitor, false).Close()
	if s.token() != "token-2" || !s.Status(t.Context()).SetUp {
		t.Fatalf("kept %q", s.token())
	}
	if want := []string{"", "", "", "token-1"}; !slices.Equal(d.tokens, want) {
		t.Fatalf("the portal got the tokens %q", d.tokens)
	}
	if err := s.Forget(); err != nil || s.Status(t.Context()).SetUp || s.Forget() != nil {
		t.Fatalf("not forgotten: %v", err)
	}
}

// A user who does not let the desktop keep the choice is told so, because nobody could open the screen.
func TestSetUpWithoutKeeping(t *testing.T) {
	d := newDesktop(t)
	s := d.system()
	d.set(func() { d.next = "" })
	if err := s.keep("old"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetUp(t.Context()); !errors.Is(err, errNotKept) {
		t.Fatal(err)
	}
	if s.token() != "old" {
		t.Fatal("the choice before is gone")
	}
}

func TestTokenThatIsNotAccepted(t *testing.T) {
	defer func(d time.Duration) { silentTimeout = d }(silentTimeout)
	silentTimeout = 50 * time.Millisecond
	for name, change := range map[string]func(*fakeDesktop){
		"dialog":    func(d *fakeDesktop) { d.silent = true },
		"no stream": func(d *fakeDesktop) { d.streams = false },
	} {
		t.Run(name, func(t *testing.T) {
			d := newDesktop(t)
			s := d.system()
			if err := s.keep("old"); err != nil {
				t.Fatal(err)
			}
			d.set(func() { change(d) })
			if _, err := s.Open(t.Context(), screen.Monitor, false); !errors.Is(err, screen.ErrNotSetUp) {
				t.Fatalf("got %v", err)
			}
			if s.token() != "" {
				t.Fatal("the token is still there")
			}
			if name == "dialog" {
				eventually(t, "the dialog is closed", func() bool { return d.did("request close") })
			}
		})
	}
}

func TestOpenRefused(t *testing.T) {
	d := newDesktop(t)
	s := d.system()
	d.set(func() { d.refuse = 1 })
	if _, err := s.Open(t.Context(), screen.Monitor, true); !errors.Is(err, screen.ErrRefused) {
		t.Fatalf("got %v", err)
	}
	// The user of the app gives up while the dialog is open.
	d.set(func() { d.silent = true })
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := s.Open(ctx, screen.Monitor, true); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v", err)
	}
	eventually(t, "the dialog is closed", func() bool { return d.did("request close") })
}

func TestLockedScreen(t *testing.T) {
	d := newDesktop(t)
	s := d.system()
	if err := s.keep("kept"); err != nil {
		t.Fatal(err)
	}
	d.lock(true)
	for _, state := range []screen.Extension{screen.ExtensionMissing, screen.ExtensionOff} {
		if state == screen.ExtensionOff {
			d.set(func() { d.extension = options{"state": dbus.MakeVariant(2.0)} })
		}
		if st := s.Status(t.Context()); !st.Locked || st.Extension != state {
			t.Fatalf("status: %+v", st)
		}
		for _, ask := range []bool{false, true} {
			if _, err := s.Open(t.Context(), screen.Monitor, ask); !errors.Is(err, screen.ErrLocked) {
				t.Fatalf("got %v", err)
			}
		}
	}
	if s.token() != "kept" || len(d.tokens) != 0 {
		t.Fatal("the token was used while the screen is locked")
	}
	d.set(func() { d.extension = options{"state": dbus.MakeVariant(1.0)} })
	open(t, s, screen.Monitor, false)
}

func TestLockAndWatch(t *testing.T) {
	d := newDesktop(t)
	s := d.system()
	seen := make(chan bool, 10)
	stop := s.WatchLock(func(on bool) { seen <- on })
	if err := s.Lock(); err != nil {
		t.Fatal(err)
	}
	d.lock(false)
	for _, want := range []bool{true, false} {
		select {
		case on := <-seen:
			if on != want {
				t.Fatalf("told %v, not %v", on, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("not told")
		}
	}
	stop()
	d.lock(true)
	time.Sleep(50 * time.Millisecond)
	if len(seen) != 0 || d.did("lock org.freedesktop.ScreenSaver") || !d.did("lock org.gnome.ScreenSaver") {
		t.Fatalf("%d more, calls %q", len(seen), d.calls)
	}
	release, err := s.KeepAwake()
	if err != nil || !d.did("inhibit") {
		t.Fatal(err)
	}
	release()
	release()
	eventually(t, "the screen may lock again", func() bool { return d.did("uninhibit 7") })
}

func TestStatusNamesThePackage(t *testing.T) {
	d := newDesktop(t)
	s := d.system()
	s.inspect = func(_ context.Context, element string) error {
		if element == "pipewiresrc" {
			return errors.New("missing")
		}
		return nil
	}
	if st := s.Status(t.Context()); st.Supported || !strings.Contains(st.Problem, "gstreamer1.0-pipewire") {
		t.Fatalf("status: %+v", st)
	}
	if _, err := s.Open(t.Context(), screen.Monitor, true); !errors.Is(err, screen.ErrNotSupported) {
		t.Fatalf("got %v", err)
	}
	s.look = func(string) (string, error) { return "", errors.New("missing") }
	if st := s.Status(t.Context()); !strings.Contains(st.Problem, "gstreamer1.0-tools") {
		t.Fatalf("status: %+v", st)
	}
}

func TestInput(t *testing.T) {
	d := newDesktop(t)
	s := d.system()
	c := open(t, s, screen.Window, true)
	if !c.CanControl() || !d.did("sources 2") || s.token() != "" {
		t.Fatalf("control %v, calls %q, token %q", c.CanControl(), d.calls, s.token())
	}
	// The window takes a quarter of the width and half of the height of the picture.
	if p := next(t, c); p.ShownWidth != 484 || p.ShownHeight != 542 {
		t.Fatalf("shown: %d x %d", p.ShownWidth, p.ShownHeight)
	}
	d.mu.Lock()
	in := d.input
	d.mu.Unlock()
	c.Move(0, 0)
	c.Move(1, 1)
	c.Button(screen.Left, true)
	c.Button(screen.Left, true) // once is enough
	c.Button(screen.Button(9), true)
	c.Wheel(0, 0.5)
	c.Wheel(0, 0.001)
	c.Wheel(-1, 0)
	if !c.Key("KeyA", true) || !c.Key("ShiftLeft", true) || c.Key("Power", true) || !c.Key("KeyA", false) || !c.Key("KeyB", false) {
		t.Fatal("known keys")
	}
	c.Release()
	c.Key("Enter", true)
	c.Close()
	want := []string{"move 1000 100", "move 1201.6666 300.74075", "button 272 1", "wheel 0 60", "wheel -120 0",
		"key 30 1", "key 42 1", "key 30 0", "key 42 0", "button 272 0", "key 28 1", "key 28 0"}
	c.Move(0, 0) // does nothing anymore
	eventually(t, "all input arrives", func() bool { return len(in.inputs()) >= len(want) })
	if got := in.inputs(); !slices.Equal(got, want) {
		t.Fatalf("got\n%q, not\n%q", got, want)
	}
	in.mu.Lock()
	defer in.mu.Unlock()
	if !slices.Contains(in.got, "pong") || !slices.Contains(in.got, "bind 15") || in.versions[eiDeviceName] != 2 {
		t.Fatalf("got %q, versions %v", in.got, in.versions)
	}
}

func TestWithoutControl(t *testing.T) {
	d := newDesktop(t)
	d.set(func() { d.granted = 0 })
	c := open(t, d.system(), screen.Monitor, true)
	c.Button(screen.Left, true)
	c.Release()
	if c.CanControl() || !c.Key("KeyA", true) || d.did("eis") {
		t.Fatal("control without permission")
	}
}

func TestSystemEndsCapture(t *testing.T) {
	d := newDesktop(t)
	c := open(t, d.system(), screen.Monitor, true)
	next(t, c)
	c.Key("KeyA", true)
	d.mu.Lock()
	session := d.session
	d.mu.Unlock()
	if err := d.conn.Emit(session, sessionInterface+".Closed"); err != nil {
		t.Fatal(err)
	}
	for range c.Pictures() {
	}
	if !errors.Is(c.Err(), screen.ErrEnded) {
		t.Fatalf("got %v", c.Err())
	}
	eventually(t, "the key is let go", func() bool { return slices.Contains(d.input.inputs(), "key 30 0") })
}

func TestGStreamerEnds(t *testing.T) {
	d := newDesktop(t)
	c := open(t, d.system(), screen.Monitor, true).(*capture)
	next(t, c)
	_ = c.video.process.Kill()
	for range c.Pictures() {
	}
	if !errors.Is(c.Err(), screen.ErrStopped) {
		t.Fatalf("got %v", c.Err())
	}
}

// GStreamer keeps running, but the desktop has replaced what it shows.
func TestPicturesStop(t *testing.T) {
	defer func(d time.Duration) { quietTimeout = d }(quietTimeout)
	quietTimeout = 300 * time.Millisecond
	d := newDesktop(t)
	c := open(t, d.system(), screen.Monitor, true).(*capture)
	next(t, c)
	if err := c.video.process.Signal(syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	for range c.Pictures() {
	}
	if !errors.Is(c.Err(), screen.ErrStopped) {
		t.Fatalf("got %v", c.Err())
	}
	c.Close()
	if err := c.video.process.Signal(syscall.Signal(0)); err == nil {
		t.Fatal("GStreamer is still there")
	}
}

func TestRefresh(t *testing.T) {
	c := open(t, newDesktop(t).system(), screen.Monitor, true)
	if !next(t, c).Key {
		t.Fatal("the first picture needs another one")
	}
	for range 20 {
		if next(t, c).Key {
			t.Fatal("nobody has asked for this one")
		}
	}
	c.Refresh()
	for range 50 {
		if next(t, c).Key {
			return
		}
	}
	t.Fatal("no picture that is complete in itself")
}

// While nobody takes pictures, GStreamer makes none, and that is not a reason to end.
func TestHold(t *testing.T) {
	defer func(d time.Duration) { quietTimeout = d }(quietTimeout)
	quietTimeout = 300 * time.Millisecond
	c := open(t, newDesktop(t).system(), screen.Monitor, true)
	number := func(p screen.Picture) int { return int(p.Data[1]) | int(p.Data[2])<<8 }
	next(t, c)
	c.Hold(true)
	c.Hold(true)
	last := number(next(t, c))
	for end := time.After(time.Second); end != nil; {
		select {
		case p, ok := <-c.Pictures():
			if !ok {
				t.Fatal(c.Err())
			}
			last = number(p)
		case <-end:
			end = nil
		}
	}
	c.Hold(false)
	for range 50 {
		n := number(next(t, c))
		if n != last+1 {
			t.Fatalf("%d after %d", n, last)
		}
		last = n
	}
	// 200 would have been made meanwhile.
	if last > 120 {
		t.Fatalf("number %d: they were made while nobody took them", last)
	}
	c.Hold(true)
	time.Sleep(50 * time.Millisecond)
	closed := make(chan struct{})
	go func() { c.Close(); close(closed) }()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("it does not end while it is held")
	}
}

// Whoever is late gets a picture that can be shown, and not the ones that need another before them.
func TestLatePicturesAreDropped(t *testing.T) {
	v := &video{pictures: make(chan screen.Picture, 3)}
	pass := v.pass()
	send := func(keys ...bool) {
		for _, key := range keys {
			pass(screen.Picture{Key: key})
		}
	}
	got := func() (out []bool) {
		for len(v.pictures) > 0 {
			out = append(out, (<-v.pictures).Key)
		}
		return out
	}
	send(true, false, false, false)
	if g := got(); !slices.Equal(g, []bool{true, false, false}) {
		t.Fatalf("got %v", g)
	}
	send(false, false, true, false)
	if g := got(); !slices.Equal(g, []bool{true, false}) {
		t.Fatalf("after a gap: %v", g)
	}
	send(true, false, false, true)
	if g := got(); !slices.Equal(g, []bool{true}) {
		t.Fatalf("a new start: %v", g)
	}
}

func TestReadVideo(t *testing.T) {
	key := keyPicture(1280, 720, 100)
	whole := slices.Concat(packet([]byte{1}, true), packet(key[:50], false), packet(key[50:], true), packet([]byte{1, 2}, true))
	var got []screen.Picture
	if err := readVideo(bytes.NewReader(whole), func(p screen.Picture) { got = append(got, p) }); !errors.Is(err, errStopped) {
		t.Fatal(err)
	}
	if len(got) != 2 || !bytes.Equal(got[0].Data, key) || !got[0].Key || got[0].Width != 1280 || got[0].Height != 720 || got[1].Key || got[1].Width != 1280 {
		t.Fatalf("got %+v", got)
	}
	for name, bad := range map[string][]byte{
		"cut off":     packet(key, true)[:20],
		"no header":   {0, 3, 1, 2, 3},
		"not RTP":     append([]byte{0, 14}, make([]byte, 14)...),
		"not VP8":     packet(make([]byte, 20), true),
		"empty":       packet(nil, true),
		"descriptor":  {0, 13, 0x80, 0x80, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0x80},
		"descriptor2": {0, 14, 0x80, 0x80, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0x80, 0x80},
	} {
		if err := readVideo(bytes.NewReader(bad), func(screen.Picture) { t.Errorf("%s: a picture", name) }); err == nil || errors.Is(err, errStopped) {
			t.Errorf("%s: %v", name, err)
		}
	}
	endless := &repeat{part: packet(make([]byte, 60000), false)}
	if err := readVideo(endless, nil); err == nil || endless.n > maxPicture+1<<20 {
		t.Fatalf("read %d bytes: %v", endless.n, err)
	}
}

type repeat struct {
	part []byte
	at   int
	n    int
}

func (r *repeat) Read(b []byte) (int, error) {
	n := copy(b, r.part[r.at:])
	r.at = (r.at + n) % len(r.part)
	r.n += n
	return n, nil
}

func TestShape(t *testing.T) {
	pixels := make([]byte, shapeSize*shapeSize*4)
	if c, r := bounds(pixels); c != 0 || r != 0 {
		t.Fatalf("empty: %d %d", c, r)
	}
	set := func(x, y int) { pixels[(y*shapeSize+x)*4+3] = 1 }
	set(0, 0)
	set(200, 10)
	set(30, 99)
	if c, r := bounds(pixels); c != 201 || r != 100 {
		t.Fatalf("got %d %d", c, r)
	}
	s := shape{first: make(chan struct{})}
	s.read(io.MultiReader(bytes.NewReader(pixels), bytes.NewReader(make([]byte, len(pixels)))))
	if w, h := s.of(1920, 1080); w != 758 || h != 214 {
		t.Fatalf("got %d x %d", w, h)
	}
	s.columns, s.rows = shapeSize, shapeSize
	if w, h := s.of(1366, 768); w != 1366 || h != 768 {
		t.Fatalf("got %d x %d", w, h)
	}
}

// What the desktop sends cannot make the app wait or crash.
func TestBrokenInputMessages(t *testing.T) {
	for name, m := range map[string][]byte{
		"too small": append(id(0), eiNumbers(8, 0)...),
		"too large": append(id(0), eiNumbers(maxEiMessage+1, 0)...),
		"no args":   eiMessage(0, 2),
		"string":    eiMessage(fakeSeat, 2, id(1), eiNumbers(1<<31)),
	} {
		in, fd := startInput(t)
		fd, err := unix.Dup(fd)
		if err != nil {
			t.Fatal(err)
		}
		// The others are there before the app answers, because it ignores the handshake once that is over.
		ready := name == "string"
		if !ready {
			in.send(m)
		}
		e, err := newEI(os.NewFile(uintptr(fd), "eis"), "", 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		if ready {
			eventually(t, "the input is ready", e.ready)
			in.send(m)
		}
		select {
		case <-e.done:
		case <-time.After(5 * time.Second):
			t.Errorf("%s: still connected", name)
		}
		e.close()
	}
}

func TestTokenIsKept(t *testing.T) {
	t.Run("portal is starting", func(t *testing.T) {
		d := newDesktop(t)
		s := d.system()
		if err := s.keep("old"); err != nil {
			t.Fatal(err)
		}
		if err := d.conn.ExportMethodTable(map[string]any{"CreateSession": func(options) (dbus.ObjectPath, *dbus.Error) {
			return "/", dbus.MakeFailedError(errors.New("not ready"))
		}}, portalPath, remoteDesktop); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Open(t.Context(), screen.Monitor, false); err == nil || errors.Is(err, screen.ErrNotSetUp) {
			t.Error(err)
		}
		if s.token() != "old" {
			t.Errorf("%q is left", s.token())
		}
	})
	// The portal has used up the token by then, so the next one must not be lost.
	t.Run("caller gives up", func(t *testing.T) {
		d := newDesktop(t)
		s := d.system()
		if err := s.keep("old"); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		d.set(func() { d.chosen = cancel })
		if _, err := s.Open(ctx, screen.Monitor, false); !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
		if got := s.token(); got == "" || got == "old" {
			t.Errorf("%q is left", got)
		}
	})
}

func TestInputEnds(t *testing.T) {
	d := newDesktop(t)
	c := open(t, d.system(), screen.Monitor, true)
	next(t, c)
	if !c.CanControl() {
		t.Fatal("no control")
	}
	d.mu.Lock()
	input := d.input
	d.mu.Unlock()
	input.conn.Close()
	eventually(t, "the end is noticed", func() bool { return !c.CanControl() })
	next(t, c) // the video goes on
}
