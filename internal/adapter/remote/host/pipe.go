package host

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"sync"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/wire"
	"foxterm/internal/usecase/sessions"
)

// pipe is what a connection of the owner and one of a guest have in common: how something is sent. It decides nothing about
// what may be sent.
type pipe struct {
	raw net.Conn
	tls *wire.Conn

	ctx    context.Context // ends with the connection
	cancel context.CancelFunc
	done   <-chan struct{}
	// Answers and events are sent before output.
	first chan func(*wire.Writer) error
	later chan func(*wire.Writer) error

	flow   sync.Mutex
	unread int // bytes of output without an ack
	acked  *sync.Cond
}

func (p *pipe) open(raw net.Conn, tls *wire.Conn) {
	p.raw, p.tls = raw, tls
	p.ctx, p.cancel = context.WithCancel(context.Background())
	p.done = p.ctx.Done()
	p.first, p.later = make(chan func(*wire.Writer) error, maxRunning), make(chan func(*wire.Writer) error)
	p.acked = sync.NewCond(&p.flow)
}

// end closes the connection at once. Closing tls instead could wait for the other side.
func (p *pipe) end() {
	p.cancel()
	p.raw.Close()
	p.flow.Lock()
	p.acked.Broadcast()
	p.flow.Unlock()
}

// writeAll writes what is queued until the connection ends or fails.
func (p *pipe) writeAll() {
	w := wire.NewWriter(p.tls, wire.MaxToClient)
	for {
		var send func(*wire.Writer) error
		select {
		case send = <-p.first:
		default:
			select {
			case send = <-p.first:
			case send = <-p.later:
			case <-p.done:
				return
			}
		}
		_ = p.raw.SetWriteDeadline(time.Now().Add(idleTimeout))
		if send(w) != nil {
			return
		}
	}
}

// send queues a message. It returns false if the connection has ended.
func (p *pipe) send(queue chan func(*wire.Writer) error, fn func(*wire.Writer) error) bool {
	select {
	case queue <- fn:
		return true
	case <-p.done:
		return false
	}
}

func (p *pipe) answer(id uint64, result any, err error) { p.answerIn(p.first, id, result, err) }

// answerIn is answer with a choice of the queue: in later, an answer takes turns with the output.
func (p *pipe) answerIn(queue chan func(*wire.Writer) error, id uint64, result any, err error) {
	if id == 0 {
		return
	}
	m := api.Message{ID: id}
	if err == nil {
		m.Result, err = json.Marshal(result)
	}
	if err == nil && len(m.Result) > wire.MaxToClient/2 {
		err = errors.New("The answer is too large.")
	}
	if err != nil {
		m.Result = nil
		if !errors.As(err, &m.Error) {
			m.Error = &api.Error{Code: api.Failed, Message: err.Error()}
		}
	}
	p.send(queue, func(w *wire.Writer) error { return w.JSON(m) })
}

func (p *pipe) ack(n int) {
	p.flow.Lock()
	defer p.flow.Unlock()
	p.unread = max(0, p.unread-max(0, n))
	p.acked.Broadcast()
}

// show sends what a terminal shows until the viewer or the connection ends, or may returns false. may is asked before
// everything that is sent, and can be nil.
func (p *pipe) show(number uint32, viewer *sessions.Viewer, may func() bool) {
	if may == nil {
		may = func() bool { return true }
	}
	for {
		u, err := viewer.Next(p.ctx)
		if err != nil || !may() {
			return
		}
		ok := true
		switch {
		case u.Screen != nil:
			ok = p.watchEvent(api.Screen, api.SizeArgs{Watch: number, Cols: u.Screen.Cols, Rows: u.Screen.Rows}) &&
				p.output(number, []byte(u.Screen.Data), may)
		case u.Size != nil:
			ok = p.watchEvent(api.Size, api.SizeArgs{Watch: number, Cols: u.Size.Cols, Rows: u.Size.Rows, By: u.Size.By})
		default:
			ok = p.output(number, u.Output, may)
		}
		if !ok {
			return
		}
	}
}

// watchEvent sends an event in one order with the output.
func (p *pipe) watchEvent(name string, data any) bool {
	m := api.Message{Event: name, Data: marshal(data)}
	return p.send(p.later, func(w *wire.Writer) error { return w.JSON(m) })
}

// output sends output, and waits while the client is behind. If that takes long, the viewer drops
// output and goes on with the screen, so the program never waits.
func (p *pipe) output(number uint32, data []byte, may func() bool) bool {
	for len(data) > 0 {
		part := data[:min(len(data), maxOutput)]
		data = data[len(part):]
		p.flow.Lock()
		for p.unread >= window && p.ctx.Err() == nil {
			p.acked.Wait()
		}
		p.unread += len(part)
		p.flow.Unlock()
		if !may() || !p.send(p.later, func(w *wire.Writer) error { return w.Output(number, part) }) {
			return false
		}
	}
	return true
}
