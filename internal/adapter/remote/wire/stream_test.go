package wire

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"runtime"
	"slices"
	"sync"
	"syscall"
	"testing"
	"time"
)

// control stands for the messages that the user of a Mux sends.
type control struct {
	Type string `json:"type"` // open, window, or abort
	ID   uint32 `json:"id"`
	N    int    `json:"n,omitempty"`
}

// end is one side of a connection with streams.
type end struct {
	mux  *Mux
	conn net.Conn
	w    *Writer
	work sync.WaitGroup
}

// pipeStreams joins two ends with real frames. opened is called on the second one for each stream that
// the first one opens, and must not block. The connection ends when the test does.
func pipeStreams(t testing.TB, opened func(b *end, id uint32)) (a, b *end) {
	ac, bc := net.Pipe()
	newEnd := func(conn net.Conn, opened func(*end, uint32)) *end {
		e := &end{conn: conn, w: NewWriter(conn, MaxToHost)}
		send := func(c control) { _ = e.w.JSON(c) }
		e.mux = NewMux(MuxConfig{
			Data:   e.w.Stream,
			Window: func(id uint32, n int) { send(control{"window", id, n}) },
			Abort:  func(id uint32) { send(control{Type: "abort", ID: id}) },
		})
		e.work.Go(func() {
			// As the end of a real connection does.
			defer e.mux.Close()
			defer e.conn.Close()
			r := NewReader(conn, MaxToHost)
			r.AllowStreams()
			for {
				kind, body, err := r.Next()
				if err != nil {
					return
				}
				var c control
				switch {
				case kind == Stream:
					err = e.mux.Data(body)
				case Decode(body, &c) != nil:
					err = errors.New("not a message")
				case c.Type == "window":
					err = e.mux.Credit(c.ID, c.N)
				case c.Type == "abort":
					err = e.mux.Drop(c.ID)
				case c.Type == "open" && opened != nil:
					if err = e.mux.Accept(c.ID); err == nil {
						opened(e, c.ID)
					}
				}
				if err != nil {
					t.Error("the connection ends:", err)
					return
				}
			}
		})
		return e
	}
	a, b = newEnd(ac, nil), newEnd(bc, opened)
	t.Cleanup(func() {
		a.close()
		b.close()
	})
	return a, b
}

func (e *end) close() {
	e.conn.Close()
	e.work.Wait()
	e.mux.Wait()
}

func (e *end) open() (uint32, error) {
	return e.mux.Open(func(id uint32) error { return e.w.JSON(control{Type: "open", ID: id}) })
}

// streams returns how many streams there are, how many bytes they keep for TCP, and how much memory
// the buffers of those have.
func (e *end) streams() (count, kept, memory, credit int) {
	m := e.mux
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.streams {
		kept += s.queued + s.taken
		for _, buf := range s.queue {
			memory += cap(buf)
		}
		credit += s.credit
	}
	return len(m.streams), kept, memory, credit
}

func waitFor(t testing.TB, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for " + what)
		}
	}
}

// tcpPair returns two ends of a TCP connection on loopback.
func tcpPair(t testing.TB) (*net.TCPConn, *net.TCPConn) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	one, err := net.Dial("tcp", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	two, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { one.Close(); two.Close() })
	deadline := time.Now().Add(time.Minute)
	_ = one.SetDeadline(deadline)
	_ = two.SetDeadline(deadline)
	return one.(*net.TCPConn), two.(*net.TCPConn)
}

// forward connects the programs of two tests through a new stream: local is what a browser would
// have, and remote what a server would have.
func forward(t testing.TB, a *end, accepted <-chan uint32, b *end) (local, remote *net.TCPConn, done <-chan struct{}) {
	local, near := tcpPair(t)
	far, remote := tcpPair(t)
	id, err := a.open()
	if err != nil {
		t.Fatal(err)
	}
	if got := <-accepted; got != id {
		t.Fatal(got, id)
	}
	a.mux.Start(id, near)
	return local, remote, b.mux.Start(id, far)
}

// accepting is like pipeStreams, with the numbers that the second end has accepted in a channel.
func accepting(t testing.TB) (a, b *end, accepted chan uint32) {
	accepted = make(chan uint32, 2*MaxStreams)
	a, b = pipeStreams(t, func(_ *end, id uint32) { accepted <- id })
	return a, b, accepted
}

// transfer sends size random bytes into one connection, and checks that the other one gets them.
func transfer(from, to *net.TCPConn, size int) error {
	data := make([]byte, size)
	_, _ = rand.Read(data)
	sent := make(chan error, 1)
	go func() {
		_, err := from.Write(data)
		if err == nil {
			err = from.CloseWrite()
		}
		sent <- err
	}()
	hash := sha256.New()
	n, err := io.Copy(hash, to)
	if err := errors.Join(err, <-sent); err != nil {
		return err
	}
	if n != int64(size) || sha256.Sum256(data) != [32]byte(hash.Sum(nil)) {
		return errors.New("the bytes have changed on the way")
	}
	return nil
}

func TestStreamFrames(t *testing.T) {
	var b bytes.Buffer
	w := NewWriter(&b, MaxToHost)
	if err := w.Stream(7, []byte("\x00x")); err != nil {
		t.Fatal(err)
	}
	if err := w.Stream(1<<32-1, nil); err != nil {
		t.Fatal(err)
	}
	if want := "\x00\x00\x00\x06\x02\x00\x00\x00\x07\x00x\x00\x00\x00\x04\x02\xff\xff\xff\xff"; b.String() != want {
		t.Fatalf("%q", b.String())
	}
	// Only a connection with streams takes them.
	if _, _, err := NewReader(bytes.NewReader(b.Bytes()), MaxToHost).Next(); err == nil {
		t.Error("a stream frame was accepted")
	}
	r := NewReader(&b, MaxToHost)
	r.AllowStreams()
	for _, want := range []struct {
		id   uint32
		data string
	}{{7, "\x00x"}, {1<<32 - 1, ""}} {
		kind, body, err := r.Next()
		if kind != Stream || err != nil {
			t.Fatal(kind, err)
		}
		if id, data, err := ParseStream(body); id != want.id || string(data) != want.data || err != nil {
			t.Fatal(id, data, err)
		}
	}
	r = NewReader(bytes.NewReader([]byte("\x00\x00\x00\x01\x04x")), 10)
	r.AllowStreams()
	r.AllowScreens()
	if _, _, err := r.Next(); err == nil {
		t.Error("an unknown kind was accepted")
	}
	for _, body := range [][]byte{[]byte("abc"), make([]byte, 4+MaxStreamData+1)} {
		if _, _, err := ParseStream(body); err == nil {
			t.Errorf("a stream frame of %d bytes was accepted", len(body))
		}
	}
	b.Reset()
	if w.Stream(1, make([]byte, MaxStreamData+1)) == nil || b.Len() > 0 {
		t.Error("a frame was sent that the other side refuses")
	}
}

func TestManyStreams(t *testing.T) {
	var servers sync.WaitGroup
	// The server of the second end sends everything back.
	a, b := pipeStreams(t, func(b *end, id uint32) {
		far, remote := tcpPair(t)
		b.mux.Start(id, far)
		servers.Go(func() {
			if _, err := io.Copy(remote, remote); err != nil {
				t.Error(err)
			}
			_ = remote.CloseWrite()
		})
	})
	var clients sync.WaitGroup
	for i := range 100 {
		local, near := tcpPair(t)
		clients.Go(func() {
			id, err := a.open()
			if err != nil {
				t.Error(err)
				return
			}
			a.mux.Start(id, near)
			// More than a window, so that the stream has to get room back.
			if err := transfer(local, local, StreamWindow+1+i*5003); err != nil {
				t.Error(i, err)
			}
		})
	}
	clients.Wait()
	servers.Wait()
	for _, e := range []*end{a, b} {
		waitFor(t, "the streams to end", func() bool { n, _, _, _ := e.streams(); return n == 0 })
	}
}

func TestStalledStream(t *testing.T) {
	a, b, accepted := accepting(t)
	// One stream in each direction whose receiver does not read.
	for _, up := range []bool{true, false} {
		local, remote, _ := forward(t, a, accepted, b)
		from := local
		if !up {
			from = remote
		}
		go func() { _, _ = from.Write(make([]byte, 64<<20)) }()
	}
	var others sync.WaitGroup
	for i := range 99 {
		local, remote, _ := forward(t, a, accepted, b)
		others.Go(func() {
			from, to := local, remote
			if i%2 == 0 {
				from, to = remote, local
			}
			if err := transfer(from, to, 2*StreamWindow); err != nil {
				t.Error(i, err)
			}
			if err := transfer(to, from, 1000); err != nil {
				t.Error(i, err)
			}
		})
	}
	others.Wait()
	for _, e := range []*end{a, b} {
		// Only the two stalled ones stay, and they keep no more than one window: each end receives one.
		waitFor(t, "the other streams to end", func() bool { n, _, _, _ := e.streams(); return n == 2 })
		if _, kept, _, _ := e.streams(); kept > StreamWindow {
			t.Error("the streams keep", kept, "bytes")
		}
	}
}

// stalled is a connection to a program that sends without end and takes nothing.
type stalled struct {
	net.Conn
	closed chan struct{}
	once   sync.Once
}

func newStalled() *stalled { return &stalled{closed: make(chan struct{})} }

func (s *stalled) Read(p []byte) (int, error) {
	select {
	case <-s.closed:
		return 0, net.ErrClosed
	default:
		return len(p), nil
	}
}

func (s *stalled) Write([]byte) (int, error) {
	<-s.closed
	return 0, net.ErrClosed
}

func (s *stalled) CloseWrite() error { return nil }

func (s *stalled) Close() error {
	s.once.Do(func() { close(s.closed) })
	return nil
}

// quiet sends nothing.
type quiet struct{ *stalled }

func (q quiet) Read([]byte) (int, error) {
	<-q.closed
	return 0, net.ErrClosed
}

func heap() uint64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

// All streams of a connection are stuck in both directions: each side stays below the limit of 64 MiB
// of data.
func TestStalledMemory(t *testing.T) {
	a, b, accepted := accepting(t)
	before := heap()
	for range MaxStreams {
		id, err := a.open()
		if err != nil {
			t.Fatal(err)
		}
		<-accepted
		a.mux.Start(id, newStalled())
		b.mux.Start(id, newStalled())
	}
	if _, err := a.open(); err != ErrTooManyStreams {
		t.Fatal(err)
	}
	const limit = MaxStreams * StreamWindow
	for _, e := range []*end{a, b} {
		waitFor(t, "the windows to be full", func() bool {
			_, kept, _, credit := e.streams()
			return kept == limit && credit == 0
		})
	}
	time.Sleep(100 * time.Millisecond)
	for _, e := range []*end{a, b} {
		_, kept, memory, _ := e.streams()
		if kept != limit || memory > limit+MaxStreams*smallBuffer {
			t.Error("keeps", kept, "bytes in", memory)
		}
	}
	// Both sides are in this process.
	grown := int64(heap()) - int64(before)
	t.Logf("%d bytes of data on each side, the heap has grown by %d for both", limit, grown)
	if grown > 2*96<<20 {
		t.Error("the heap has grown by", grown)
	}
}

// The other side can send its bytes in frames of any size.
func TestSmallFrames(t *testing.T) {
	m := NewMux(MuxConfig{Data: func(uint32, []byte) error { return nil }, Window: func(uint32, int) {}, Abort: func(uint32) {}})
	defer m.Wait()
	defer m.Close()
	e := &end{mux: m}
	for id, sizes := range [][]int{{1}, {1, smallBuffer}, {MaxStreamData}, {smallBuffer - 1, 2}, {100, MaxStreamData, 1}} {
		id := uint32(id + 1)
		if err := m.Accept(id); err != nil {
			t.Fatal(err)
		}
		var want []byte
		for i := 0; ; i++ {
			size := min(sizes[i%len(sizes)], StreamWindow-len(want))
			if size == 0 {
				break
			}
			body := binary.BigEndian.AppendUint32(nil, id)
			body = append(body, bytes.Repeat([]byte{byte(i)}, size)...)
			want = append(want, body[4:]...)
			if err := m.Data(body); err != nil {
				t.Fatal(err)
			}
			clear(body) // the Mux must not keep it
		}
		_, kept, memory, _ := e.streams()
		if kept != StreamWindow || memory > kept+smallBuffer {
			t.Error(sizes, "keeps", kept, "bytes in", memory)
		}
		if got := bytes.Join(m.streams[id].queue, nil); !bytes.Equal(got, want) {
			t.Error(sizes, "has changed the bytes")
		}
		if m.Data(append(binary.BigEndian.AppendUint32(nil, id), 0)) != ErrStreamProtocol {
			t.Error("more than the window was accepted")
		}
		if err := m.Drop(id); err != nil {
			t.Fatal(err)
		}
	}
}

func TestHalfClose(t *testing.T) {
	a, b, accepted := accepting(t)
	for _, clientFirst := range []bool{true, false} {
		local, remote, done := forward(t, a, accepted, b)
		first, second := local, remote
		if !clientFirst {
			first, second = remote, local
		}
		if _, err := io.WriteString(first, "request"); err != nil {
			t.Fatal(err)
		}
		if err := first.CloseWrite(); err != nil {
			t.Fatal(err)
		}
		// The end arrives, and the other direction still works, also after a while.
		if got, err := io.ReadAll(second); string(got) != "request" || err != nil {
			t.Fatal(string(got), err)
		}
		time.Sleep(50 * time.Millisecond)
		if n, _, _, _ := b.streams(); n != 1 {
			t.Fatal(n, "streams")
		}
		if err := transfer(second, first, 2*StreamWindow); err != nil {
			t.Fatal(err)
		}
		<-done
		for _, e := range []*end{a, b} {
			waitFor(t, "the stream to end", func() bool { n, _, _, _ := e.streams(); return n == 0 })
		}
	}
}

// reset reports whether err says that the connection was broken off.
func reset(err error) bool {
	// 10054 is WSAECONNRESET.
	return errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.Errno(10054))
}

func TestBrokenConnection(t *testing.T) {
	a, b, accepted := accepting(t)
	// A program that resets its connection is seen as that on the other side, and not as the end.
	local, remote, done := forward(t, a, accepted, b)
	_ = remote.SetLinger(0)
	remote.Close()
	if _, err := io.ReadAll(local); !reset(err) {
		t.Error(err)
	}
	<-done
	// The same for Reset, and for a connection whose writing fails.
	local, remote, done = forward(t, a, accepted, b)
	b.mux.Reset(2)
	<-done
	for _, conn := range []net.Conn{local, remote} {
		if _, err := io.ReadAll(conn); !reset(err) {
			t.Error(err)
		}
	}
	id, err := a.open()
	if err != nil {
		t.Fatal(err)
	}
	<-accepted
	broken := newStalled()
	broken.Close()
	a.mux.Start(id, quiet{newStalled()})
	b.mux.Start(id, broken)
	for _, e := range []*end{a, b} {
		waitFor(t, "the streams to end", func() bool { n, _, _, _ := e.streams(); return n == 0 })
	}
	// A stream that has ended takes no connection.
	near, far := tcpPair(t)
	<-a.mux.Start(id, near)
	if _, err := io.ReadAll(far); !reset(err) {
		t.Error(err)
	}
}

func TestCloseStreams(t *testing.T) {
	before := runtime.NumGoroutine()
	t.Run("connection", func(t *testing.T) {
		a, b, accepted := accepting(t)
		var done []<-chan struct{}
		var programs []*net.TCPConn
		var writers sync.WaitGroup
		// Idle, stuck with full windows in each direction, and half closed.
		for i := range 8 {
			local, remote, d := forward(t, a, accepted, b)
			done, programs = append(done, d), append(programs, local, remote)
			switch i % 4 {
			case 1:
				writers.Go(func() { _, _ = local.Write(make([]byte, 64<<20)) })
			case 2:
				writers.Go(func() { _, _ = remote.Write(make([]byte, 64<<20)) })
			case 3:
				_ = local.CloseWrite()
				if _, err := io.ReadAll(remote); err != nil {
					t.Fatal(err)
				}
			}
		}
		// And one that was never started.
		if _, err := a.open(); err != nil {
			t.Fatal(err)
		}
		<-accepted
		time.Sleep(50 * time.Millisecond)

		a.conn.Close()
		for _, e := range []*end{a, b} {
			e.work.Wait()
			e.mux.Wait()
			if n, _, _, _ := e.streams(); n != 0 {
				t.Error(n, "streams are left")
			}
		}
		for _, d := range done {
			<-d
		}
		writers.Wait()
		for _, p := range programs {
			// An error other than a timeout: the connection is gone.
			if _, err := io.Copy(io.Discard, p); errors.Is(err, os.ErrDeadlineExceeded) {
				t.Error("a connection is still open")
			}
		}
		if _, err := a.open(); err != net.ErrClosed {
			t.Error(err)
		}
		if err := b.mux.Accept(100); err != net.ErrClosed {
			t.Error(err)
		}
		a.mux.Close()
		a.mux.Reset(1)
	})
	waitFor(t, "the goroutines to end", func() bool { return runtime.NumGoroutine() <= before })
}

// sends records what a Mux sends.
type sends struct {
	mu     sync.Mutex
	list   []string
	credit map[uint32]int
}

func (s *sends) add(what string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.list = append(s.list, what)
}

func (s *sends) all() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.list)
}

func testMux(t testing.TB) (*Mux, *sends) {
	s := &sends{credit: map[uint32]int{}}
	m := NewMux(MuxConfig{
		Data: func(uint32, []byte) error { s.add("data"); return nil },
		Window: func(id uint32, n int) {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.credit[id] += n
		},
		Abort: func(uint32) { s.add("abort") },
	})
	t.Cleanup(func() {
		m.Close()
		m.Wait()
	})
	return m, s
}

func frame(id uint32, n int) []byte {
	return append(binary.BigEndian.AppendUint32(nil, id), make([]byte, n)...)
}

func TestBadStreams(t *testing.T) {
	for name, bad := range map[string]func(m *Mux) error{
		"data too short":            func(m *Mux) error { return m.Data([]byte{0, 0, 1}) },
		"data too long":             func(m *Mux) error { return m.Data(frame(1, MaxStreamData+1)) },
		"data of stream 0":          func(m *Mux) error { return m.Data(frame(0, 1)) },
		"data of an unknown stream": func(m *Mux) error { return m.Data(frame(3, 1)) },
		"data after the end": func(m *Mux) error {
			_ = m.Data(frame(1, 0))
			return m.Data(frame(1, 1))
		},
		"two ends": func(m *Mux) error {
			_ = m.Data(frame(1, 0))
			return m.Data(frame(1, 0))
		},
		"data beyond the window": func(m *Mux) error {
			for range StreamWindow / MaxStreamData {
				if err := m.Data(frame(1, MaxStreamData)); err != nil {
					return nil
				}
			}
			return m.Data(frame(1, 1))
		},
		"the same stream twice":     func(m *Mux) error { return m.Accept(2) },
		"an earlier number":         func(m *Mux) error { return m.Accept(1) },
		"stream 0":                  func(m *Mux) error { return m.Accept(0) },
		"room of an unknown stream": func(m *Mux) error { return m.Credit(3, 1) },
		"more room than a window":   func(m *Mux) error { return m.Credit(1, 1) },
		"a huge amount of room":     func(m *Mux) error { return m.Credit(1, int(^uint(0)>>1)) },
		"no room":                   func(m *Mux) error { return m.Credit(1, 0) },
		"negative room":             func(m *Mux) error { return m.Credit(1, -1) },
		"room of nothing sent":      func(m *Mux) error { return m.Credit(0, 1) },
		"drop of an unknown stream": func(m *Mux) error { return m.Drop(3) },
		"drop of stream 0":          func(m *Mux) error { return m.Drop(0) },
	} {
		m, _ := testMux(t)
		if err := errors.Join(m.Accept(1), m.Accept(2)); err != nil {
			t.Fatal(err)
		}
		if err := bad(m); err != ErrStreamProtocol {
			t.Error(name, err)
		}
	}
}

func TestEndedStreams(t *testing.T) {
	m, s := testMux(t)
	if err := errors.Join(m.Accept(1), m.Accept(2), m.Drop(1)); err != nil {
		t.Fatal(err)
	}
	// What was on its way is dropped, and the room in the connection is given back.
	for range 8 {
		if err := m.Data(frame(1, MaxStreamData)); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(m.Data(frame(1, 0)), m.Data(frame(1, 0)), m.Credit(1, 1), m.Drop(1)); err != nil {
		t.Fatal(err)
	}
	m.Reset(1)
	waitFor(t, "the room", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.credit[0] == 8*MaxStreamData
	})
	if got := s.all(); len(got) > 0 {
		t.Error("sent", got)
	}
}

func TestStreamLimit(t *testing.T) {
	m, _ := testMux(t)
	for id := range uint32(MaxStreams) {
		if err := m.Accept(id + 1); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Accept(MaxStreams + 1); err != ErrTooManyStreams {
		t.Fatal(err)
	}
	// The number is used up, and its bytes are dropped.
	if err := m.Accept(MaxStreams + 1); err != ErrStreamProtocol {
		t.Error(err)
	}
	if err := errors.Join(m.Data(frame(MaxStreams+1, 1)), m.Drop(1), m.Accept(MaxStreams+2)); err != nil {
		t.Error(err)
	}

	m, _ = testMux(t)
	for range MaxStreams {
		if _, err := m.Open(func(uint32) error { return nil }); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := m.Open(func(uint32) error { t.Error("announced"); return nil }); err != ErrTooManyStreams {
		t.Error(err)
	}
}

func TestOpenFails(t *testing.T) {
	m, s := testMux(t)
	broken := errors.New("broken")
	if _, err := m.Open(func(uint32) error { return broken }); err != broken {
		t.Fatal(err)
	}
	if id, err := m.Open(func(uint32) error { return nil }); id != 2 || err != nil {
		t.Fatal(id, err)
	}
	if got := s.all(); len(got) > 0 || len(m.streams) != 1 {
		t.Error("sent", got, "streams", len(m.streams))
	}
}

// The other side does not know a number before it is announced.
func TestAbortAfterAnnouncement(t *testing.T) {
	m, s := testMux(t)
	_, err := m.Open(func(id uint32) error {
		m.Reset(id)
		time.Sleep(50 * time.Millisecond)
		s.add("announce")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the abort", func() bool { return len(s.all()) == 2 })
	if got := s.all(); !slices.Equal(got, []string{"announce", "abort"}) {
		t.Error(got)
	}
}

func TestSendFails(t *testing.T) {
	m := NewMux(MuxConfig{
		Data:   func(uint32, []byte) error { return errors.New("broken") },
		Window: func(uint32, int) {}, Abort: func(uint32) {},
	})
	if err := m.Accept(1); err != nil {
		t.Fatal(err)
	}
	done := m.Start(1, newStalled())
	m.Wait()
	<-done
}

func TestConnectionWindow(t *testing.T) {
	now := time.Now()
	w := NewWindow()
	// Each round sends the whole window, and gets it back after rtt.
	round := func(rtt time.Duration) {
		now = now.Add(time.Second)
		n := 0
		for n < w.size {
			w.Sent(MaxStreamData, now)
			n += MaxStreamData
		}
		if !w.Arrived(n, now.Add(rtt)) {
			t.Fatal("what was sent did not arrive")
		}
	}
	for range 100 {
		round(5 * time.Millisecond)
	}
	if w.size != maxConnWindow || w.base != 5*time.Millisecond || len(w.marks) != 0 {
		t.Error("without a queue:", w.size, w.base, len(w.marks))
	}
	for range 100 {
		round(5*time.Millisecond + targetDelay)
	}
	if w.size != maxConnWindow {
		t.Error("at the target:", w.size)
	}
	for range 100 {
		round(5*time.Millisecond + 3*targetDelay)
	}
	if w.size != minConnWindow {
		t.Error("with a queue:", w.size)
	}

	// Something is always allowed, but not more than the window after that.
	if !w.HasRoom(maxConnWindow) {
		t.Error("no room although nothing is on its way")
	}
	w.Sent(1, now)
	if w.HasRoom(minConnWindow) || !w.HasRoom(minConnWindow-1) {
		t.Error("the window is not kept to")
	}
	// The other side cannot make room that there is not.
	if w.Arrived(2, now) || w.Arrived(0, now) || w.Arrived(-1, now) || !w.Arrived(1, now) {
		t.Error("a wrong count was taken")
	}

	// Bytes that follow closely share a mark.
	for i := range 100_000 {
		w.Sent(1, now.Add(time.Duration(i)*time.Microsecond))
	}
	if len(w.marks) > 100 {
		t.Error(len(w.marks), "marks")
	}
}

// FuzzStreams does what another computer could make a Mux do: each 6 bytes are one message.
func FuzzStreams(f *testing.F) {
	f.Add([]byte("\x00\x00\x00\x01\x00\x00\x01\x00\x00\x01\x00\x10\x01\x00\x00\x01\x00\x00\x03\x00\x00\x01\x00\x00"))
	f.Add([]byte("\x00\x00\x00\x02\x00\x00\x02\x00\x00\x00\x00\x01\x02\x00\x00\x02\xff\xff\x04\x00\x00\x02\x00\x00"))
	f.Add(bytes.Repeat([]byte("\x01\x00\x00\x00\xff\xff"), 4))
	f.Fuzz(func(t *testing.T, input []byte) {
		m, _ := testMux(t)
		e := &end{mux: m}
		for ; len(input) >= 6; input = input[6:] {
			id := uint32(binary.BigEndian.Uint16(input[1:]))<<8 | uint32(input[3])
			n := int(binary.BigEndian.Uint16(input[4:]))
			var err error
			switch input[0] % 5 {
			case 0:
				err = m.Accept(id)
			case 1:
				err = m.Data(frame(id, n%(MaxStreamData+2)))
			case 2:
				err = m.Credit(id, n-1)
			case 3:
				err = m.Drop(id)
			case 4:
				m.Reset(id)
			}
			if err != nil && err != ErrStreamProtocol && err != ErrTooManyStreams {
				t.Fatal(err)
			}
			count, kept, memory, _ := e.streams()
			if count > MaxStreams || kept > count*StreamWindow || memory > kept+count*smallBuffer {
				t.Fatal(count, "streams keep", kept, "bytes in", memory)
			}
			if err != nil {
				return // the connection ends
			}
		}
	})
}
