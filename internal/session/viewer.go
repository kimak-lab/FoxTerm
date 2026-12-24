package session

import (
	"cmp"
	"context"
	"crypto/rand"
	"io"
	"slices"
	"time"
)

const (
	// AllHistory asks for everything above the screen.
	AllHistory = -1
	// NoLimit is for a viewer in the same process that must not miss output, however late it is.
	NoLimit = -1

	defaultBuffer = 1 << 20
)

type WatchOptions struct {
	// History is the number of lines above the screen that the viewer starts with.
	History int
	// Buffer is how many bytes of output are kept for a viewer that does not read them, 1 MiB if it
	// is 0. After more than that, the viewer gets the screen instead, without lines above it.
	Buffer int
}

// Update is one step of what a terminal shows. It has either a Screen or Output.
type Update struct {
	// Seq counts the updates of one viewer, from 1.
	Seq uint64
	// Screen replaces everything that was shown before. The first update always has one, and so has
	// the one after output that was dropped because the viewer was too slow.
	Screen *Screen
	Output []byte
}

// Viewer follows one terminal. Viewers do not affect each other.
type Viewer struct {
	id   string
	term *terminal
	// wake is signaled when there may be something new for Next.
	wake chan struct{}

	// Guarded by terminal.mu.
	options WatchOptions
	// fresh means that the next update is the screen, so output is not collected until then.
	fresh   bool
	pending []Update
	size    int // of the pending output
	seq     uint64
	closed  bool
}

// ID tells the viewers of all terminals apart.
func (v *Viewer) ID() string { return v.id }

func (v *Viewer) signal() {
	select {
	case v.wake <- struct{}{}:
	default:
	}
}

// Next waits for the next update. It returns io.EOF once the program has ended and everything was
// returned, or when the viewer is closed. Only one goroutine may call it.
func (v *Viewer) Next(ctx context.Context) (Update, error) {
	for {
		if u, ok, err := v.take(); ok || err != nil {
			return u, err
		}
		select {
		case <-v.wake:
		case <-ctx.Done():
			return Update{}, ctx.Err()
		}
		// Output is collected briefly so that viewers are not flooded with small updates.
		select {
		case <-time.After(flushDelay):
		case <-v.term.ended:
		case <-ctx.Done():
			return Update{}, ctx.Err()
		}
	}
}

func (v *Viewer) take() (u Update, ok bool, err error) {
	t := v.term
	t.mu.Lock()
	defer t.mu.Unlock()
	switch {
	case v.closed:
		return Update{}, false, io.EOF
	case v.fresh:
		screen := t.screenLocked(v.options.History)
		u.Screen = &screen
		v.fresh = false
	case len(v.pending) > 0:
		u = v.pending[0]
		v.pending = slices.Delete(v.pending, 0, 1)
		v.size -= len(u.Output)
	default:
		select {
		case <-t.ended:
			return Update{}, false, io.EOF
		default:
			return Update{}, false, nil
		}
	}
	v.seq++
	u.Seq = v.seq
	return u, true, nil
}

// outputLocked collects output for the next update.
func (v *Viewer) outputLocked(p []byte) {
	if v.fresh {
		return // it will be on the screen already
	}
	if limit := cmp.Or(v.options.Buffer, defaultBuffer); limit != NoLimit && v.size+len(p) > limit {
		v.pending, v.size = nil, 0
		v.fresh, v.options.History = true, 0
		v.signal()
		return
	}
	v.size += len(p)
	if n := len(v.pending); n > 0 && v.pending[n-1].Output != nil {
		v.pending[n-1].Output = append(v.pending[n-1].Output, p...)
	} else {
		v.pending = append(v.pending, Update{Output: slices.Clone(p)})
	}
	v.signal()
}

// Close stops the viewer. The program and other viewers are not affected.
func (v *Viewer) Close() {
	t := v.term
	t.mu.Lock()
	defer t.mu.Unlock()
	v.closed, v.pending = true, nil
	t.viewers = slices.DeleteFunc(t.viewers, func(x *Viewer) bool { return x == v })
	v.signal()
}

func (t *terminal) watch(o WatchOptions) *Viewer {
	v := &Viewer{id: rand.Text(), term: t, wake: make(chan struct{}, 1), options: o, fresh: true}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.viewers = append(t.viewers, v)
	return v
}

// Watch follows a terminal, also one whose program has ended. The caller must close the viewer.
func (m *Manager) Watch(id string, o WatchOptions) (*Viewer, error) {
	s, err := m.running(id)
	if err != nil {
		return nil, err
	}
	return s.term.watch(o), nil
}
