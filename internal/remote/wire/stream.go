package wire

import (
	"errors"
	"io"
	"math"
	"net"
	"sync"
	"time"
)

// A Mux carries several TCP connections in one connection, as streams. Their bytes go in Stream
// frames. The other messages, which say that a stream begins, that there is room for more bytes, or
// that a stream is broken off, are sent by the user of the Mux.
//
// Two windows limit what is on its way. The window of a stream bounds what the receiver keeps for it,
// so a stream whose TCP connection takes nothing stops alone. The window of the connection bounds
// what waits between the two computers, so that other messages do not wait long behind the streams.
// The sender changes its size with the time that bytes take.

const (
	// MaxStreams is how many streams a connection can have at the same time.
	MaxStreams = 128
	// StreamWindow is how many bytes of a stream can be on their way or wait to be written, in each
	// direction. So a connection keeps at most MaxStreams times this for each direction.
	StreamWindow = 512 << 10

	// streamCredit is how much is written to TCP before the other side is told that there is room.
	streamCredit = StreamWindow / 4
	// connCredit is the same for the window of the connection, which counts what has arrived.
	connCredit = 32 << 10
	// The window of the connection starts at minConnWindow, and stays between the two.
	minConnWindow = 128 << 10
	maxConnWindow = 4 << 20
	// targetDelay is how long bytes may wait on their way. The window of the connection grows while
	// they wait for less, and shrinks while they wait for more.
	targetDelay = 10 * time.Millisecond
	// Small writes that follow each other share one note of the time of sending, see Mux.marks.
	markEvery = time.Millisecond
	markBytes = 4 << 10
	// smallBuffer is the size of the buffer for received bytes, if fewer arrive.
	smallBuffer = 4 << 10
)

var (
	// ErrStreamProtocol means that the other side does not follow the rules of streams, so the
	// connection has to be closed.
	ErrStreamProtocol = errors.New("The other side does not follow the protocol of streams.")
	// ErrTooManyStreams refuses one stream. The connection goes on.
	ErrTooManyStreams = errors.New("Too many connections are open at the same time.")
)

// HalfCloser is a connection whose directions can be ended one by one, such as *net.TCPConn.
type HalfCloser interface {
	net.Conn
	CloseWrite() error
}

// MuxConfig is how a Mux sends. All three are needed. They can block while the connection is busy,
// and must return once it is closed.
type MuxConfig struct {
	// Data writes a Stream frame, as Writer.Stream does. It must not keep data after it returns. An
	// error closes the Mux.
	Data func(id uint32, data []byte) error
	// Window tells the other side that there is room for n more bytes. It passes them to Credit.
	// Stream 0 is the connection.
	Window func(id uint32, n int)
	// Abort tells the other side that a stream is broken off. It passes id to Drop.
	Abort func(id uint32)
}

// Mux has the streams of one connection, on one of its two ends. One end numbers the streams with
// Open, and the other one takes the numbers with Accept.
//
// What arrives goes to Data, Credit, and Drop, which never wait for TCP or for a write, so the
// goroutine that reads the connection can call them. An error of them is ErrStreamProtocol.
type Mux struct {
	cfg  MuxConfig
	wake chan struct{} // for control
	done chan struct{} // closed by Close
	// turn has the stream that sends now. The others wait for it, first come first served.
	turn chan struct{}
	// opening is held while a new stream is announced, so that numbers are announced in their order.
	opening sync.Mutex
	work    sync.WaitGroup

	mu      sync.Mutex
	room    *sync.Cond // for the stream that has the turn
	streams map[uint32]*stream
	last    uint32 // the highest number that was used
	closed  bool
	// What control sends.
	credits map[uint32]int
	aborts  []uint32
	// got counts the received bytes that are not yet in credits.
	got int

	// The window of the connection for what is sent.
	window int
	// inFlight counts the bytes that were sent and have no credit yet.
	inFlight    int
	sent, acked int
	// marks has when the bytes up to a count were sent.
	marks []mark
	// base is the shortest time that bytes have taken until their credit came back.
	base time.Duration
}

// mark says when the bytes from the mark before it up to end were sent.
type mark struct {
	end, size int
	at        time.Time
}

type stream struct {
	id   uint32
	conn HalfCloser
	// changed is for the two goroutines of the stream. Its lock is Mux.mu.
	changed *sync.Cond
	done    chan struct{}
	gone    bool

	// credit is how many bytes can be sent.
	credit  int
	sentEnd bool

	// queue has the received bytes that wait for TCP, and queued counts them. taken counts those that
	// were written and are not yet in credits.
	queue    [][]byte
	queued   int
	taken    int
	gotEnd   bool // the other side will not send more
	wroteEnd bool // and TCP knows that
}

// NewMux returns a Mux without streams. The caller must call Close when the connection ends.
func NewMux(cfg MuxConfig) *Mux {
	m := &Mux{
		cfg: cfg, wake: make(chan struct{}, 1), done: make(chan struct{}), turn: make(chan struct{}, 1),
		streams: map[uint32]*stream{}, credits: map[uint32]int{}, window: minConnWindow,
	}
	m.room = sync.NewCond(&m.mu)
	m.work.Go(m.control)
	return m
}

// Open numbers a new stream. announce tells the other side about it. It only sends the request, and
// does not wait for the answer, because other streams cannot be opened while it runs. The bytes of
// the other side can arrive before Start.
//
// The error is ErrTooManyStreams, the one of announce, or net.ErrClosed. announce only fails if it has
// sent nothing, or if the connection is broken.
func (m *Mux) Open(announce func(id uint32) error) (uint32, error) {
	m.opening.Lock()
	defer m.opening.Unlock()
	m.mu.Lock()
	id := m.last + 1
	var err error
	switch {
	case m.closed:
		err = net.ErrClosed
	case len(m.streams) >= MaxStreams || m.last == math.MaxUint32:
		err = ErrTooManyStreams
	default:
		m.addLocked(id)
	}
	m.mu.Unlock()
	if err != nil {
		return 0, err
	}
	if err := announce(id); err != nil {
		m.mu.Lock()
		defer m.mu.Unlock()
		if s := m.streams[id]; s != nil {
			m.removeLocked(s, true)
		}
		return 0, err
	}
	return id, nil
}

// Accept takes the number of a stream that the other side has opened. The numbers only grow. With
// ErrTooManyStreams, the other side must be told that this stream is not opened.
func (m *Mux) Accept(id uint32) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch {
	case m.closed:
		return net.ErrClosed
	case id <= m.last:
		return ErrStreamProtocol
	}
	m.last = id
	if len(m.streams) >= MaxStreams {
		return ErrTooManyStreams
	}
	m.addLocked(id)
	return nil
}

func (m *Mux) addLocked(id uint32) {
	m.last = id
	m.streams[id] = &stream{id: id, changed: sync.NewCond(&m.mu), done: make(chan struct{}), credit: StreamWindow}
}

// Start copies between a stream and conn, and closes conn when the stream ends. A stream ends after
// both directions have, or when it is broken off, which resets conn. The returned channel is closed
// after conn is. If the stream is gone already, conn is reset at once.
//
// A broken TCP connection is only noticed while the stream reads from it or writes to it. Whoever
// closes conn from outside must also call Reset.
func (m *Mux) Start(id uint32, conn HalfCloser) <-chan struct{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.streams[id]
	if s == nil || s.conn != nil {
		closeConn(conn, true)
		done := make(chan struct{})
		close(done)
		return done
	}
	s.conn = conn
	m.work.Go(func() { m.send(s) })
	m.work.Go(func() { m.receive(s) })
	return s.done
}

// closeConn closes a connection. With reset, the program on the other end sees an error, so that it
// does not take what it has received for all there is.
func closeConn(conn net.Conn, reset bool) {
	if l, ok := conn.(interface{ SetLinger(sec int) error }); reset && ok {
		_ = l.SetLinger(0)
	}
	_ = conn.Close()
}

// send copies from TCP to frames.
func (m *Mux) send(s *stream) {
	buf := make([]byte, MaxStreamData)
	for {
		m.mu.Lock()
		for s.credit == 0 && !s.gone {
			s.changed.Wait()
		}
		size, gone := min(s.credit, len(buf)), s.gone
		m.mu.Unlock()
		if gone {
			return
		}
		// Read first, and take room in the connection after that, so that a quiet stream holds none.
		n, err := s.conn.Read(buf[:size])
		if n > 0 && !m.pass(s, buf[:n]) {
			return
		}
		switch {
		case err == nil:
		case errors.Is(err, io.EOF):
			if m.pass(s, nil) {
				m.mu.Lock()
				s.sentEnd = true
				m.finishLocked(s)
				m.mu.Unlock()
			}
			return
		default:
			m.Reset(s.id)
			return
		}
	}
}

// pass waits for room in the connection, and sends one frame.
func (m *Mux) pass(s *stream, data []byte) bool {
	m.turn <- struct{}{}
	defer func() { <-m.turn }()
	m.mu.Lock()
	// One frame is always allowed, however small the window is.
	for m.inFlight > 0 && m.inFlight+len(data) > m.window && !s.gone {
		m.room.Wait()
	}
	if s.gone {
		m.mu.Unlock()
		return false
	}
	s.credit -= len(data)
	if len(data) > 0 {
		m.inFlight += len(data)
		m.markLocked(len(data), time.Now())
	}
	m.mu.Unlock()
	if m.cfg.Data(s.id, data) != nil {
		m.Close()
		return false
	}
	return true
}

// markLocked notes when n more bytes were sent. Few bytes that follow each other closely share a
// mark, so that a program that writes byte by byte does not make many of them. Larger writes keep
// their own time, which is more exact.
func (m *Mux) markLocked(n int, now time.Time) {
	m.sent += n
	if i := len(m.marks) - 1; i >= 0 {
		if last := &m.marks[i]; now.Sub(last.at) < markEvery && last.size+n <= markBytes {
			last.end, last.size = m.sent, last.size+n
			return
		}
	}
	m.marks = append(m.marks, mark{m.sent, n, now})
}

// adaptLocked changes the window of the connection after n bytes have arrived. It grows while they
// take about as long as the fastest ones, and shrinks when they wait in a queue on the way.
func (m *Mux) adaptLocked(n int, now time.Time) {
	m.acked += n
	i := 0
	for i < len(m.marks) && m.marks[i].end <= m.acked {
		i++
	}
	if i == 0 {
		return
	}
	rtt := now.Sub(m.marks[i-1].at)
	m.marks = m.marks[i:]
	if m.base == 0 || rtt < m.base {
		m.base = rtt
	}
	off := float64(targetDelay-(rtt-m.base)) / float64(targetDelay)
	off = max(-1, min(1, off))
	m.window = max(minConnWindow, min(maxConnWindow, m.window+int(off*float64(n)/4)))
}

// receive copies from the queue to TCP.
func (m *Mux) receive(s *stream) {
	for {
		m.mu.Lock()
		for len(s.queue) == 0 && !s.gotEnd && !s.gone {
			s.changed.Wait()
		}
		if s.gone {
			m.mu.Unlock()
			return
		}
		if len(s.queue) == 0 {
			m.mu.Unlock()
			// An error shows in the reading or writing of a connection that is broken.
			_ = s.conn.CloseWrite()
			m.mu.Lock()
			s.wroteEnd = true
			m.finishLocked(s)
			m.mu.Unlock()
			return
		}
		data := s.queue[0]
		s.queue[0] = nil
		s.queue = s.queue[1:]
		m.mu.Unlock()
		if _, err := s.conn.Write(data); err != nil {
			m.Reset(s.id)
			return
		}
		m.mu.Lock()
		if !s.gone {
			s.queued -= len(data)
			if s.taken += len(data); s.taken >= streamCredit {
				m.credits[s.id] += s.taken
				s.taken = 0
				m.signal()
			}
		}
		m.mu.Unlock()
	}
}

// Data takes the body of a Stream frame, and does not keep it. Bytes of a stream that has ended are
// dropped, because they can still be on their way after it was broken off.
func (m *Mux) Data(body []byte) error {
	id, data, err := ParseStream(body)
	if err != nil {
		return ErrStreamProtocol
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if id == 0 || id > m.last {
		return ErrStreamProtocol
	}
	// Room in the connection is given back on arrival, also for what is dropped, because the sender
	// has counted it. So a stream whose TCP connection takes nothing does not use it up.
	if m.got += len(data); m.got >= connCredit {
		m.credits[0] += m.got
		m.got = 0
		m.signal()
	}
	s := m.streams[id]
	switch {
	case s == nil:
		return nil
	case s.gotEnd || len(data) > StreamWindow-s.queued-s.taken:
		return ErrStreamProtocol
	case len(data) == 0:
		s.gotEnd = true
	default:
		s.keep(data)
	}
	s.changed.Broadcast()
	return nil
}

// keep copies data into the queue. It fills the last buffer first, so that the memory stays close to
// the number of bytes, however small the frames are.
func (s *stream) keep(data []byte) {
	s.queued += len(data)
	if i := len(s.queue) - 1; i >= 0 {
		last := s.queue[i]
		n := min(cap(last)-len(last), len(data))
		s.queue[i] = append(last, data[:n]...)
		data = data[n:]
	}
	if len(data) > 0 {
		buf := make([]byte, len(data), max(len(data), smallBuffer))
		copy(buf, data)
		s.queue = append(s.queue, buf)
	}
}

// Credit takes what the Window of the other side says.
func (m *Mux) Credit(id uint32, n int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if n <= 0 || id > m.last {
		return ErrStreamProtocol
	}
	if id == 0 {
		if n > m.inFlight {
			return ErrStreamProtocol
		}
		m.inFlight -= n
		m.adaptLocked(n, time.Now())
		m.room.Broadcast()
		return nil
	}
	if s := m.streams[id]; s != nil {
		if n > StreamWindow-s.credit {
			return ErrStreamProtocol
		}
		s.credit += n
		s.changed.Broadcast()
	}
	return nil
}

// Drop ends a stream that the other side has broken off, or has refused. Nothing is sent. It is not
// an error if the stream has ended already.
func (m *Mux) Drop(id uint32) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if id == 0 || id > m.last {
		return ErrStreamProtocol
	}
	if s := m.streams[id]; s != nil {
		m.removeLocked(s, true)
	}
	return nil
}

// Reset breaks a stream off, and tells the other side.
func (m *Mux) Reset(id uint32) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if s := m.streams[id]; s != nil {
		m.removeLocked(s, true)
		m.aborts = append(m.aborts, id)
		m.signal()
	}
}

// Close breaks all streams off, without telling the other side. It is for when the connection ends.
// It does not wait, see Wait. It can be called more than once.
func (m *Mux) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return
	}
	m.closed = true
	for _, s := range m.streams {
		m.removeLocked(s, true)
	}
	close(m.done)
}

// Wait returns after Close, once the goroutines of the Mux have ended. Those that are sending only
// end after the connection is closed.
func (m *Mux) Wait() {
	<-m.done
	m.work.Wait()
}

func (m *Mux) finishLocked(s *stream) {
	if s.sentEnd && s.wroteEnd && !s.gone {
		m.removeLocked(s, false)
	}
}

// removeLocked must not be called after Close has returned, because there are no streams then.
func (m *Mux) removeLocked(s *stream, reset bool) {
	s.gone = true
	s.queue, s.queued = nil, 0
	delete(m.streams, s.id)
	delete(m.credits, s.id)
	s.changed.Broadcast()
	m.room.Broadcast()
	if s.conn == nil {
		close(s.done)
		return
	}
	m.work.Go(func() {
		closeConn(s.conn, reset)
		close(s.done)
	})
}

func (m *Mux) signal() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// control sends credits and aborts, so that the reader of the frames never waits for a write.
func (m *Mux) control() {
	for {
		select {
		case <-m.wake:
		case <-m.done:
			return
		}
		m.mu.Lock()
		credits, aborts := m.credits, m.aborts
		m.credits, m.aborts = map[uint32]int{}, nil
		m.mu.Unlock()
		if len(aborts) > 0 {
			// An abort must not get there before the announcement of its stream.
			m.opening.Lock()
			m.opening.Unlock()
		}
		for _, id := range aborts {
			m.cfg.Abort(id)
		}
		for id, n := range credits {
			m.cfg.Window(id, n)
		}
	}
}
