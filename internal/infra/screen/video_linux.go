package screen

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"foxterm/internal/domain/screen"
)

var (
	// GStreamer repeats the last picture four times a second, so without one for quietTimeout there will be no
	// more. GNOME does not tell when it replaces what is captured, such as after a change of the scale.
	quietTimeout = 2 * time.Second
	// firstTimeout is for the first picture, for which GStreamer has to load its plugins.
	firstTimeout = 15 * time.Second
	// shapeTimeout is how long the first picture of a window waits for its size.
	shapeTimeout = time.Second
)

const (
	// maxPicture is far more than a picture has at this bitrate.
	maxPicture = 16 << 20
	// waiting is how many pictures can wait to be taken.
	waiting = 8
	// shapeSize is the width and height of the small copy of the picture of a window, see shape.
	shapeSize = 512
	// maxStderr is how much of what GStreamer says is kept for the log.
	maxStderr = 2 << 10

	rtpHeader = 12
	// videoSource is the SSRC of the video, which a request for a picture has to name.
	videoSource = 1
)

// The files that GStreamer gets, after the standard ones.
const (
	videoFile = 3 // from PipeWire
	askFile   = 4 // from FoxTerm, see video.refresh
	shapeFile = 5 // to FoxTerm
)

// pipeline returns the arguments of gst-launch-1.0. They are not from outside, and there is no shell.
//
// GNOME sends nothing while the picture stays the same, so the last one is repeated four times a second.
// It offers up to as many pictures a second as the monitor has, such as 59.8, and refuses to agree on more. Of
// a range, it takes the lowest. So max-framerate only limits monitors that are faster than 75.
//
// Converting and encoding have a thread each. Before each of them, only the newest picture waits, so a
// computer that is too slow for all of them makes fewer, and not late ones. The same happens while FoxTerm does
// not read. Nothing may wait after the encoder for that.
//
// Whoever starts to watch needs a picture that is complete in itself. rtpsession asks the encoder for one
// when it gets a request for it from askFile. The small buffer of the encoder keeps such a picture from
// taking as long as many others.
func pipeline(node uint32, kind screen.Kind) []string {
	const queue = "queue max-size-buffers=1 max-size-bytes=0 max-size-time=0 leaky=downstream"
	line := fmt.Sprintf("-q rtpsession name=rtp pipewiresrc fd=%d path=%d do-timestamp=true keepalive-time=250 ! capsfilter caps=video/x-raw,max-framerate=[75/1,80/1];video/x-raw", videoFile, node)
	if kind == screen.Window {
		line += " ! tee name=source source."
	}
	line += " ! " + queue + " ! videoconvert n-threads=2 dither=none ! video/x-raw,format=I420 ! " + queue +
		" ! vp8enc deadline=1 cpu-used=12 threads=4 lag-in-frames=0 keyframe-max-dist=1000000 target-bitrate=8000000 end-usage=cbr static-threshold=100" +
		" buffer-size=600 buffer-initial-size=300 buffer-optimal-size=400" +
		fmt.Sprintf(" ! rtpvp8pay mtu=60000 picture-id-mode=none ssrc=%d ! application/x-rtp,rtcp-fb-nack-pli=true ! rtp.send_rtp_sink", videoSource) +
		" rtp.send_rtp_src ! rtpstreampay ! fdsink fd=1 sync=false" +
		fmt.Sprintf(" fdsrc fd=%d ! application/x-rtcp ! rtp.recv_rtcp_sink", askFile)
	if kind == screen.Window {
		line += " source. ! " + queue + " ! videoscale method=nearest-neighbour add-borders=false" +
			" ! " + fmt.Sprintf("video/x-raw,width=%d,height=%d,pixel-aspect-ratio=1/1", shapeSize, shapeSize) +
			" ! videoconvert ! video/x-raw,format=BGRA ! " + fmt.Sprintf("fdsink fd=%d sync=false", shapeFile)
	}
	return strings.Fields(line)
}

// video is a running GStreamer.
type video struct {
	pictures chan screen.Picture
	// done is closed when the process has ended, after pictures.
	done chan struct{}
	err  error // set before done

	process *os.Process
	ended   chan struct{} // closed when the process has
	shape   shape
	gate    gate
	ask     *os.File // where GStreamer takes requests, each in a message of its own
}

// gate is what the video is read through. While it is held, GStreamer cannot write, so it encodes nothing.
type gate struct {
	from io.Reader
	// waits is called before and after a Read has waited because of hold.
	waits func(bool)

	mu     sync.Mutex
	opened chan struct{} // closed once it is not held anymore, or nil
	ended  bool          // it cannot be held anymore
}

func (g *gate) hold(on bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if on && g.opened == nil && !g.ended {
		g.opened = make(chan struct{})
	} else if !on && g.opened != nil {
		close(g.opened)
		g.opened = nil
	}
}

func (g *gate) end() {
	g.mu.Lock()
	g.ended = true
	g.mu.Unlock()
	g.hold(false)
}

func (g *gate) Read(b []byte) (int, error) {
	g.mu.Lock()
	opened := g.opened
	g.mu.Unlock()
	if opened != nil {
		g.waits(true)
		<-opened
		g.waits(false)
	}
	return g.from.Read(b)
}

// refresh asks for a picture that is complete in itself, with a picture loss indication (RFC 4585).
func (v *video) refresh() {
	m := []byte{0x81, 206, 0, 2}
	m = binary.BigEndian.AppendUint32(m, videoSource+1) // who asks
	m = binary.BigEndian.AppendUint32(m, videoSource)
	// It never waits. If there is no room, requests wait there already.
	if c, err := v.ask.SyscallConn(); err == nil {
		_ = c.Write(func(fd uintptr) bool {
			_ = unix.Sendto(int(fd), m, unix.MSG_DONTWAIT|unix.MSG_NOSIGNAL, nil)
			return true
		})
	}
}

// socketPair returns an end for FoxTerm and one for GStreamer.
func socketPair(kind int) (ours, theirs *os.File, err error) {
	fds, err := unix.Socketpair(unix.AF_UNIX, kind|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}
	// Only this end, so that closing it ends what waits for it.
	_ = unix.SetNonblock(fds[0], true)
	return os.NewFile(uintptr(fds[0]), "ours"), os.NewFile(uintptr(fds[1]), "theirs"), nil
}

// start runs GStreamer so that it ends with this app, whatever happens to the app. Without that, it
// would stay: once the portal has ended the session, it has nothing to write that could fail.
//
// The system does that when the thread ends that has started the process, so the thread is kept.
func (v *video) start(cmd *exec.Cmd) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	started := make(chan error)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		err := cmd.Start()
		started <- err
		if err == nil {
			<-v.ended
		}
	}()
	return <-started
}

// startVideo takes over the connection to PipeWire.
func startVideo(pipeWire *os.File, node uint32, kind screen.Kind) (*video, error) {
	defer pipeWire.Close()
	cmd := exec.Command("gst-launch-1.0", pipeline(node, kind)...)
	stderr := &tail{}
	cmd.Stderr = stderr
	// Not a pipe, which has room for many small pictures. They would be late after gate.hold.
	out, encoded, err := socketPair(unix.SOCK_STREAM)
	if err != nil {
		return nil, err
	}
	defer encoded.Close()
	_ = unix.SetsockoptInt(int(encoded.Fd()), unix.SOL_SOCKET, unix.SO_SNDBUF, 1) // the system makes it as small as it can be
	cmd.Stdout = encoded
	ask, asked, err := socketPair(unix.SOCK_SEQPACKET)
	if err != nil {
		out.Close()
		return nil, err
	}
	defer asked.Close()
	cmd.ExtraFiles = []*os.File{pipeWire, asked}
	v := &video{pictures: make(chan screen.Picture, waiting), done: make(chan struct{}), ask: ask}
	fail := func(err error) (*video, error) {
		out.Close()
		ask.Close()
		return nil, err
	}
	var small *os.File
	if kind == screen.Window {
		read, write, err := os.Pipe()
		if err != nil {
			return fail(err)
		}
		defer write.Close()
		small = read
		v.shape.first = make(chan struct{})
		cmd.ExtraFiles = append(cmd.ExtraFiles, write)
	}
	v.ended = make(chan struct{})
	if err := v.start(cmd); err != nil {
		if small != nil {
			small.Close()
		}
		return fail(err)
	}
	v.process = cmd.Process
	go func() {
		defer close(v.done)
		var shapes sync.WaitGroup
		if small != nil {
			shapes.Go(func() {
				defer small.Close()
				v.shape.read(small)
			})
		}
		// Killing it ends the reading.
		timeout := firstTimeout
		quiet := time.AfterFunc(timeout, func() { _ = cmd.Process.Kill() })
		pass := v.pass()
		v.gate.from = out
		v.gate.waits = func(on bool) {
			if on {
				quiet.Stop()
			} else {
				quiet.Reset(timeout)
			}
		}
		err := readVideo(&v.gate, func(p screen.Picture) {
			timeout = quietTimeout
			quiet.Reset(timeout)
			pass(p)
		})
		quiet.Stop()
		out.Close()
		ask.Close()
		_ = cmd.Process.Kill() // it has nobody to write to anymore
		shapes.Wait()
		_ = cmd.Wait()
		close(v.ended)
		if text := stderr.String(); text != "" && !errors.Is(err, errStopped) {
			log.Printf("sharing the screen has ended: %v: %s", err, text)
		}
		v.err = err
		close(v.pictures)
	}()
	return v, nil
}

func (v *video) stop() {
	_ = v.process.Kill()
	v.gate.end()
	<-v.done
}

var errStopped = errors.New("the video has ended")

// pass returns what takes the pictures. If they are not taken in time, the ones that wait are dropped
// for the next one that is complete, because the ones between cannot be shown without them.
func (v *video) pass() func(screen.Picture) {
	skipping, first := false, v.shape.first
	return func(p screen.Picture) {
		if first != nil {
			// Both branches of the pipeline start with the same picture, so this is a moment at most.
			select {
			case <-first:
			case <-time.After(shapeTimeout):
			}
			first = nil
		}
		p.ShownWidth, p.ShownHeight = v.shape.of(p.Width, p.Height)
		if skipping && !p.Key {
			return
		}
		if len(v.pictures) == cap(v.pictures) {
			if skipping = !p.Key; skipping {
				return
			}
			for len(v.pictures) > 0 {
				select {
				case <-v.pictures:
				default:
				}
			}
		}
		skipping = false
		v.pictures <- p // there is room, and nobody else sends
	}
}

// readVideo reads RTP packets with their length before them (RFC 4571), and puts the pictures together
// (RFC 7741). It returns errStopped at the end.
func readVideo(from io.Reader, pass func(screen.Picture)) error {
	r := bufio.NewReaderSize(from, 256<<10)
	var picture []byte
	width, height := 0, 0
	packet := make([]byte, 1<<16)
	for {
		var size [2]byte
		if _, err := io.ReadFull(r, size[:]); err == io.EOF {
			return errStopped
		} else if err != nil {
			return err
		}
		p := packet[:binary.BigEndian.Uint16(size[:])]
		if _, err := io.ReadFull(r, p); err != nil {
			return err
		}
		// Version 2, and nothing that GStreamer does not send here: no padding, extension, or sources.
		if len(p) < rtpHeader+1 || p[0] != 0x80 {
			return errors.New("a packet of the video is not valid")
		}
		last := p[1]&0x80 != 0
		data, err := vp8Payload(p[rtpHeader:])
		if err != nil {
			return err
		}
		if len(picture)+len(data) > maxPicture {
			return errors.New("a picture of the video is too large")
		}
		picture = append(picture, data...)
		if !last {
			continue
		}
		if len(picture) == 0 {
			return errors.New("a picture of the video is empty")
		}
		key := picture[0]&1 == 0
		if key {
			if len(picture) < 10 || !bytes.Equal(picture[3:6], []byte{0x9d, 0x01, 0x2a}) {
				return errors.New("a picture of the video is not VP8")
			}
			width = int(binary.LittleEndian.Uint16(picture[6:])) & 0x3fff
			height = int(binary.LittleEndian.Uint16(picture[8:])) & 0x3fff
		}
		if width > 0 && height > 0 {
			pass(screen.Picture{Data: picture, Key: key, Width: width, Height: height})
		}
		picture = nil // it is not ours anymore
	}
}

// vp8Payload removes the descriptor.
func vp8Payload(p []byte) ([]byte, error) {
	n := 1
	if p[0]&0x80 != 0 { // X
		if len(p) < 2 {
			return nil, errors.New("a packet of the video is too short")
		}
		x := p[1]
		n = 2
		if x&0x80 != 0 { // I
			if len(p) <= n {
				return nil, errors.New("a packet of the video is too short")
			}
			if p[n]&0x80 != 0 {
				n++
			}
			n++
		}
		if x&0x40 != 0 { // L
			n++
		}
		if x&0x30 != 0 { // T or K
			n++
		}
	}
	if len(p) < n {
		return nil, errors.New("a packet of the video is too short")
	}
	return p[n:], nil
}

// shape finds out how large a window is. Its picture is as large as the screen, with the window in the
// upper left corner, and the rest is transparent. VP8 cannot tell what is transparent, so GStreamer
// also sends small copies of the picture before it is encoded.
type shape struct {
	mu sync.Mutex
	// How many of shapeSize columns and rows show something. 0 is for not known.
	columns, rows int
	// first is closed once the size is known, or never will be. It is nil without a window.
	first chan struct{}
}

func (s *shape) read(from io.Reader) {
	known := sync.OnceFunc(func() { close(s.first) })
	defer known()
	pixels := make([]byte, shapeSize*shapeSize*4)
	for {
		if _, err := io.ReadFull(from, pixels); err != nil {
			return
		}
		columns, rows := bounds(pixels)
		if columns == 0 {
			continue // such as a window that is minimized: the size it had is better than none
		}
		s.mu.Lock()
		s.columns, s.rows = columns, rows
		s.mu.Unlock()
		known()
	}
}

// bounds returns how many columns and rows are needed for everything that is not transparent.
func bounds(pixels []byte) (columns, rows int) {
	for y := range shapeSize {
		line := pixels[y*shapeSize*4:][:shapeSize*4]
		x := shapeSize
		for x > columns && line[x*4-1] == 0 {
			x--
		}
		if x > columns {
			columns = x
		}
		if rows <= y && (x > 0 && line[x*4-1] != 0 || visible(line[:x*4])) {
			rows = y + 1
		}
	}
	return columns, rows
}

func visible(line []byte) bool {
	for i := 3; i < len(line); i += 4 {
		if line[i] != 0 {
			return true
		}
	}
	return false
}

// of returns the part of a picture that shows something.
func (s *shape) of(width, height int) (int, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.columns == 0 {
		return width, height
	}
	// One more than what was seen, because the edge can be between two columns, and an even number.
	part := func(n, size int) int { return min(size, ((n+1)*size/shapeSize+1)&^1) }
	return part(s.columns, width), part(s.rows, height)
}

// tail keeps the end of what is written.
type tail struct {
	mu   sync.Mutex
	kept []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.kept = append(t.kept, p...)
	if n := len(t.kept) - maxStderr; n > 0 {
		t.kept = append([]byte(nil), t.kept[n:]...)
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strconv.Quote(strings.TrimSpace(string(t.kept)))
}
