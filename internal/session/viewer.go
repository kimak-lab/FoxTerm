package session

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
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
	// Local is for the app window on this computer.
	Local bool
}

// Size is the size of a terminal. Output after it is meant for that size.
type Size struct {
	Cols int `json:"cols"`
	Rows int `json:"rows"`
	// By is the ID of the viewer that set it.
	By string `json:"by"`
}

// Update is one step of what a terminal shows. It has one of Screen, Output, and Size.
type Update struct {
	// Seq counts the updates of one viewer, from 1.
	Seq uint64
	// Screen replaces everything that was shown before. The first update always has one, and so has
	// the one after output that was dropped because the viewer was too slow.
	Screen *Screen
	Output []byte
	Size   *Size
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

// sizeLocked puts a new size in order with the output.
func (v *Viewer) sizeLocked(size Size) {
	if v.fresh {
		return // the screen has it
	}
	if n := len(v.pending); n > 0 && v.pending[n-1].Size != nil {
		v.pending[n-1].Size = &size
	} else {
		v.pending = append(v.pending, Update{Size: &size})
	}
	v.signal()
}

// Close stops the viewer. The program and other viewers are not affected, but if it had control, that
// goes back to the app window.
func (v *Viewer) Close() {
	t := v.term
	t.mu.Lock()
	v.closed, v.pending = true, nil
	t.viewers = slices.DeleteFunc(t.viewers, func(x *Viewer) bool { return x == v })
	v.signal()
	had := t.controller == v.id
	if had {
		t.controller = ""
	}
	t.mu.Unlock()
	if had && t.onControl != nil {
		t.onControl()
	}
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

// control returns the ID that a viewer has control with. It is "" for every viewer in the app window,
// so that control does not depend on whether the window shows the terminal right now.
func (t *terminal) control(viewer string) (string, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	i := slices.IndexFunc(t.viewers, func(v *Viewer) bool { return v.id == viewer })
	if i < 0 {
		return "", errors.New("The terminal is no longer shown here.")
	}
	if t.viewers[i].options.Local {
		return "", nil
	}
	return viewer, nil
}

// TakeControl lets a viewer decide on the size of a terminal. The app window has control until then.
func (m *Manager) TakeControl(id, viewer string) error {
	s, err := m.running(id)
	if err != nil {
		return err
	}
	// A resize that has started must not end after control has changed.
	s.resizing.Lock()
	defer s.resizing.Unlock()
	controller, err := s.term.control(viewer)
	if err != nil {
		return err
	}
	s.term.mu.Lock()
	changed := s.term.controller != controller
	s.term.controller = controller
	s.term.mu.Unlock()
	if changed {
		m.cfg.OnChange()
	}
	return nil
}

// Resize changes the size of a terminal for its program and all viewers. It returns false, and does
// nothing, if another viewer has control.
func (m *Manager) Resize(id, viewer string, cols, rows int) (bool, error) {
	s, err := m.running(id)
	if err != nil {
		return false, err
	}
	s.resizing.Lock()
	defer s.resizing.Unlock()
	controller, err := s.term.control(viewer)
	if err != nil {
		return false, err
	}
	size := Size{Cols: min(max(cols, 20), 500), Rows: min(max(rows, 5), 300), By: viewer}
	if !s.term.resize(controller, size) {
		return false, nil
	}
	return true, s.pty.Resize(size.Cols, size.Rows)
}
