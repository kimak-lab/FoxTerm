package client

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/wire"
	"foxterm/internal/domain/access"
	"foxterm/internal/usecase/guests"
)

const (
	pingEvery = 5 * time.Second
	// pongTimeout is how long an answer to a ping may take. Then the network is taken for gone.
	pongTimeout = 10 * time.Second
	callTimeout = 30 * time.Second
	// ackEvery must be much less than what the host lets be on its way.
	ackEvery = 128 << 10
)

var (
	errLost    = &Error{Message: "The connection to the other computer was lost."}
	errOffline = errors.New("The other computer is not connected.")
	errTimeout = errors.New("The other computer did not answer in time.")
)

// link is one connection to the app on the host.
type link struct {
	conn *wire.Conn
	w    *wire.Writer
	// event and output are called in order.
	event  func(name string, data []byte)
	output func(watch uint32, data []byte)
	// features are the ones of the app on the host, see api.Hello.
	features []string
	// mux has the streams of a connection for ports, or for the clipboard of a screen, and is nil for one
	// for terminals. It is set before run.
	mux *wire.Mux
	// picture gets the pictures of a connection for the screen, in parts and in order, and reports false
	// if one is wrong. It is nil for another one, and set before run.
	picture func(wire.ScreenPart) bool
	// placed is told when the user is elsewhere, see Client.present.
	placed chan struct{}
	// files has a place for the one transfer of files that runs at a time, see files.go.
	files chan struct{}

	mu      sync.Mutex
	id      uint64
	waiting map[uint64]chan api.Message
	// now is the clock of the host at the time of asked. It was read before that, so what this
	// computer takes for the time of the host is never ahead of it.
	now   int64
	asked time.Time
	done  chan struct{}
	err   error
	// refused is what a computer of somebody else has said before it ended the connection.
	refused error
}

func (l *link) refuse(data []byte) {
	var e api.Error
	if json.Unmarshal(data, &e) != nil {
		return
	}
	text := access.CleanName(e.Message)
	switch e.Code {
	case api.NotShared:
		text = access.ErrNotShared.Error()
	case api.NoInternet:
		text = guests.ErrNoInternet.Error()
	case api.EnrollRefused:
		text = "You were refused on the other computer. Ask its owner. They can let you in after a while."
	case api.Removed:
		text = guests.ErrRemoved.Error()
	case api.ClockWrong:
		text = "The other computer says that your certificate is not valid at this time. Check the clock of both computers."
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.refused = &Error{Message: text, over: e.Code == api.NotShared || e.Code == api.Removed || e.Code == api.NoInternet}
}

func newLink(conn *wire.Conn, event func(string, []byte), output func(uint32, []byte)) *link {
	return &link{
		conn: conn, w: wire.NewWriter(conn, wire.MaxToHost), event: event, output: output,
		waiting: map[uint64]chan api.Message{}, done: make(chan struct{}), files: make(chan struct{}, 1), placed: make(chan struct{}, 1),
	}
}

// newMux returns the streams of this connection. window and end are the operations about them.
func (l *link) newMux(window, end string) *wire.Mux {
	return wire.NewMux(wire.MuxConfig{
		Data: func(id uint32, data []byte) error {
			err := l.w.Stream(id, data)
			if err != nil {
				l.close(errLost)
			}
			return err
		},
		Window: func(id uint32, n int) { l.tell(window, api.PortWindowArgs{Stream: id, Bytes: n}) },
		Abort:  func(id uint32) { l.tell(end, api.PortStreamArgs{Stream: id}) },
	})
}

// run reads messages until the connection ends.
func (l *link) run() {
	r := wire.NewReader(l.conn, wire.MaxToClient)
	if l.mux != nil {
		r.AllowStreams()
	}
	if l.picture != nil {
		r.AllowScreens()
	}
	unacked := 0
	for {
		kind, body, err := r.Next()
		if err != nil {
			l.close(errLost)
			return
		}
		if kind == wire.Stream {
			if l.mux.Data(body) != nil {
				l.close(errLost)
				return
			}
			continue
		}
		if kind == wire.Screen {
			if part, err := wire.ParseScreen(body); err != nil || !l.picture(part) {
				l.close(errLost)
				return
			}
			continue
		}
		if kind == wire.Output {
			watch, data, err := wire.ParseOutput(body)
			if err != nil {
				l.close(errLost)
				return
			}
			l.output(watch, data)
			if unacked += len(data); unacked >= ackEvery {
				n := unacked
				unacked = 0
				// Not here, because writing can wait for the host, which can wait for this.
				go func() {
					args, _ := json.Marshal(api.AckArgs{Bytes: n})
					_ = l.w.JSON(api.Request{Op: api.Ack, Args: args})
				}()
			}
			continue
		}
		var m api.Message
		if err := json.Unmarshal(body, &m); err != nil {
			l.close(errLost)
			return
		}
		if m.ID == 0 {
			l.event(m.Event, m.Data)
			continue
		}
		l.mu.Lock()
		answer := l.waiting[m.ID]
		delete(l.waiting, m.ID)
		l.mu.Unlock()
		if answer != nil {
			answer <- m
		}
	}
}

// close ends the connection. Only the first reason counts.
func (l *link) close(err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.err == nil {
		l.err = err
		close(l.done)
		go l.conn.NetConn().Close()
		if l.mux != nil {
			l.mux.Close() // resets the connections here at once
		}
	}
}

// ping keeps the connection open, notices when the network is gone, and reads the clock of the host.
func (l *link) ping(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, pongTimeout)
	defer cancel()
	var pong api.Pong
	if err := l.call(ctx, api.Ping, nil, &pong); err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.now, l.asked = pong.Now, time.Now()
	return nil
}

func (l *link) keepAlive() {
	for {
		select {
		case <-time.After(pingEvery):
		case <-l.done:
			return
		}
		if l.ping(context.Background()) != nil {
			l.close(errLost)
			return
		}
	}
}

// hostNow is the time on the host, or earlier. The time that this computer was asleep does not count,
// so that what was typed before is refused.
func (l *link) hostNow() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.now + time.Since(l.asked).Milliseconds()
}

// pending is a request that waits for its answer.
type pending struct {
	req    api.Request
	answer chan api.Message
}

// request makes a request that expects an answer. await or forget must follow.
func (l *link) request(op string, args any) (*pending, error) {
	p := &pending{req: api.Request{Op: op, At: l.hostNow()}, answer: make(chan api.Message, 1)}
	if args != nil {
		body, err := json.Marshal(args)
		if err != nil {
			return nil, err
		}
		p.req.Args = body
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.id++
	p.req.ID = l.id
	l.waiting[p.req.ID] = p.answer
	return p, nil
}

func (l *link) forget(p *pending) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.waiting, p.req.ID)
}

// send writes a request without waiting for its answer, which await does.
func (l *link) send(op string, args any) (*pending, error) {
	p, err := l.request(op, args)
	if err != nil {
		return nil, err
	}
	if err := l.w.JSON(p.req); err != nil {
		l.forget(p)
		return nil, err
	}
	return p, nil
}

// tell writes a request that is not answered.
func (l *link) tell(op string, args any) {
	body, err := json.Marshal(args)
	if err == nil {
		_ = l.w.JSON(api.Request{Op: op, At: l.hostNow(), Args: body})
	}
}

// call asks the host to do something, and waits for the answer.
func (l *link) call(ctx context.Context, op string, args, result any) error {
	p, err := l.request(op, args)
	if err != nil {
		return err
	}
	written := make(chan error, 1)
	go func() { written <- l.w.JSON(p.req) }()
	return l.await(ctx, p, written, result)
}

// await waits for the answer to a request. written is nil if the request was written already.
func (l *link) await(ctx context.Context, p *pending, written <-chan error, result any) error {
	defer l.forget(p)
	for {
		select {
		case err := <-written:
			if err != nil {
				return err
			}
			written = nil
		case m := <-p.answer:
			if m.Error != nil {
				if m.Error.Code == api.Stale {
					go l.ping(context.Background()) // the clocks may have changed
				}
				return m.Error
			}
			if result == nil {
				return nil
			}
			return json.Unmarshal(m.Result, result)
		case <-l.done:
			return errLost
		case <-ctx.Done():
			return errTimeout
		}
	}
}
