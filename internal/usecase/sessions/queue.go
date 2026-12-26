package sessions

import (
	"io"
	"slices"
	"sync"
)

// queue writes input to the PTY from a single goroutine. push never blocks: while a large
// paste waits for the program to read it, the program's output must still be processed.
type queue struct {
	mu     sync.Mutex
	cond   *sync.Cond
	buf    []byte
	closed bool
}

func newQueue() *queue {
	q := &queue{}
	q.cond = sync.NewCond(&q.mu)
	return q
}

func (q *queue) push(p []byte) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if !q.closed {
		q.buf = append(q.buf, p...)
		q.cond.Signal()
	}
}

func (q *queue) close() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.closed = true
	q.cond.Signal()
}

func (q *queue) drain(w io.Writer) {
	for {
		q.mu.Lock()
		for len(q.buf) == 0 && !q.closed {
			q.cond.Wait()
		}
		p := slices.Clone(q.buf)
		q.buf = q.buf[:0]
		closed := q.closed
		q.mu.Unlock()
		if closed {
			return
		}
		if _, err := w.Write(p); err != nil {
			q.close()
			return
		}
	}
}
