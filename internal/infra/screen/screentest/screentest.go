// Package screentest has a screen.System for tests, without a desktop.
package screentest

import (
	"context"
	"fmt"
	"sync"

	"foxterm/internal/domain/screen"
)

// System is a computer whose screen the test decides about. The zero value is not ready, see New.
type System struct {
	mu       sync.Mutex
	status   screen.Status
	openErr  error
	control  bool
	opened   []*Capture
	watchers map[int]func(bool)
	next     int
	locks    int
	awake    int
	forgets  int
	hold     chan struct{}
	board    *Clipboard
}

// AllowClipboard decides what the user chooses about the clipboard. With nil, it is not allowed.
func (s *System) AllowClipboard(board *Clipboard) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.board, s.status.Clipboard = board, board != nil
}

// New returns a computer that can share its screen, which is set up and not locked. Its user allows
// control.
func New() *System {
	return &System{status: screen.Status{Supported: true, SetUp: true}, control: true, watchers: map[int]func(bool){}}
}

// Set changes the status. Those who watch the lock are told if it has changed.
func (s *System) Set(change func(*screen.Status)) {
	s.mu.Lock()
	before := s.status.Locked
	change(&s.status)
	locked := s.status.Locked
	var tell []func(bool)
	if locked != before {
		for _, fn := range s.watchers {
			tell = append(tell, fn)
		}
	}
	s.mu.Unlock()
	for _, fn := range tell {
		fn(locked)
	}
}

// SetLocked locks or unlocks the screen, as its user does.
func (s *System) SetLocked(locked bool) { s.Set(func(st *screen.Status) { st.Locked = locked }) }

// FailOpen makes Open and SetUp fail with an error, until it is called with nil.
func (s *System) FailOpen(err error) { s.mu.Lock(); s.openErr = err; s.mu.Unlock() }

// AllowControl decides what the user chooses in the next dialogs.
func (s *System) AllowControl(on bool) { s.mu.Lock(); s.control = on; s.mu.Unlock() }

// HoldOpen lets Open and SetUp wait, as for a user who has not answered the dialog, until release is called.
func (s *System) HoldOpen() (release func()) {
	hold := make(chan struct{})
	s.mu.Lock()
	s.hold = hold
	s.mu.Unlock()
	return sync.OnceFunc(func() {
		s.mu.Lock()
		if s.hold == hold {
			s.hold = nil
		}
		s.mu.Unlock()
		close(hold)
	})
}

// Captures returns all captures that Open has returned, also the ones that have ended.
func (s *System) Captures() []*Capture {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]*Capture(nil), s.opened...)
}

// Last returns the newest capture, or nil.
func (s *System) Last() *Capture {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.opened) == 0 {
		return nil
	}
	return s.opened[len(s.opened)-1]
}

// Active returns how many captures have not ended.
func (s *System) Active() int {
	n := 0
	for _, c := range s.Captures() {
		if !c.Ended() {
			n++
		}
	}
	return n
}

// Locks returns how often Lock was called, Awake how many KeepAwake are not released, and Forgets how
// often Forget was called.
func (s *System) Locks() int   { s.mu.Lock(); defer s.mu.Unlock(); return s.locks }
func (s *System) Awake() int   { s.mu.Lock(); defer s.mu.Unlock(); return s.awake }
func (s *System) Forgets() int { s.mu.Lock(); defer s.mu.Unlock(); return s.forgets }

func (s *System) Status(context.Context) screen.Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

func (s *System) SetUp(ctx context.Context) (bool, error) {
	if err := s.wait(ctx); err != nil {
		return false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.failsLocked(); err != nil {
		return false, err
	}
	s.status.SetUp = true
	return s.control, nil
}

func (s *System) wait(ctx context.Context) error {
	s.mu.Lock()
	hold := s.hold
	s.mu.Unlock()
	if hold != nil {
		select {
		case <-hold:
		case <-ctx.Done():
		}
	}
	return ctx.Err()
}

func (s *System) failsLocked() error {
	switch {
	case s.openErr != nil:
		return s.openErr
	case !s.status.Supported:
		return screen.ErrNotSupported
	case s.status.Locked && s.status.Extension != screen.ExtensionOn:
		return screen.ErrLocked
	}
	return nil
}

func (s *System) Open(ctx context.Context, kind screen.Kind, ask bool) (screen.Capture, error) {
	if err := s.wait(ctx); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.failsLocked(); err != nil {
		return nil, err
	}
	if !ask && (kind != screen.Monitor || !s.status.SetUp) {
		return nil, screen.ErrNotSetUp
	}
	c := &Capture{kind: kind, control: s.control, board: s.board, pictures: make(chan screen.Picture, 64), done: make(chan struct{}), down: map[string]bool{}}
	s.opened = append(s.opened, c)
	return c, nil
}

func (s *System) Forget() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.forgets++
	s.status.SetUp = false
	return nil
}

func (s *System) WatchLock(fn func(bool)) (stop func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := s.next
	s.next++
	s.watchers[id] = fn
	return func() { s.mu.Lock(); delete(s.watchers, id); s.mu.Unlock() }
}

func (s *System) Lock() error {
	s.mu.Lock()
	s.locks++
	s.mu.Unlock()
	s.SetLocked(true)
	return nil
}

func (s *System) KeepAwake() (release func(), err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.awake++
	return sync.OnceFunc(func() { s.mu.Lock(); s.awake--; s.mu.Unlock() }), nil
}

// Capture is a capture whose pictures come from the test.
type Capture struct {
	kind     screen.Kind
	control  bool
	board    *Clipboard
	pictures chan screen.Picture

	mu     sync.Mutex
	ended  bool
	err    error
	done   chan struct{}
	inputs []string
	down   map[string]bool
	// How often Refresh was called, and the last Hold.
	refreshes int
	held      bool
}

func (c *Capture) Refresh()     { c.mu.Lock(); c.refreshes++; c.mu.Unlock() }
func (c *Capture) Hold(on bool) { c.mu.Lock(); c.held = on; c.mu.Unlock() }

// Refreshes returns how often a Key picture was asked for, and Held whether nobody can take pictures. Send
// works also then.
func (c *Capture) Refreshes() int { c.mu.Lock(); defer c.mu.Unlock(); return c.refreshes }
func (c *Capture) Held() bool     { c.mu.Lock(); defer c.mu.Unlock(); return c.held }

// Send passes on a picture. It returns false if the capture has ended, or if nobody takes the pictures.
func (c *Capture) Send(p screen.Picture) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ended {
		return false
	}
	select {
	case c.pictures <- p:
		return true
	default:
		return false
	}
}

// Test returns a picture of 1920 to 1080 with n bytes.
func Test(n int, key bool) screen.Picture {
	return screen.Picture{Data: make([]byte, n), Key: key, Width: 1920, Height: 1080, ShownWidth: 1920, ShownHeight: 1080}
}

// End ends the capture, as the system does.
func (c *Capture) End(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.ended {
		c.ended, c.err = true, err
		close(c.pictures)
		close(c.done)
	}
}

// Ended reports whether the capture has ended, and Done is closed then.
func (c *Capture) Ended() bool           { c.mu.Lock(); defer c.mu.Unlock(); return c.ended }
func (c *Capture) Done() <-chan struct{} { return c.done }

// Inputs returns what was sent, in order: "move 0.5 0.25", "button 0 down", "wheel 0 1", "key KeyA up",
// and "release", which is there also if nothing was pressed.
func (c *Capture) Inputs() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.inputs...)
}

// Down returns how many keys and buttons are pressed.
func (c *Capture) Down() int { c.mu.Lock(); defer c.mu.Unlock(); return len(c.down) }

func (c *Capture) Kind() screen.Kind               { return c.kind }
func (c *Capture) Pictures() <-chan screen.Picture { return c.pictures }
func (c *Capture) CanControl() bool                { c.mu.Lock(); defer c.mu.Unlock(); return c.control }
func (c *Capture) Err() error                      { c.mu.Lock(); defer c.mu.Unlock(); return c.err }

func (c *Capture) Clipboard() screen.Clipboard {
	if c.board == nil || c.kind != screen.Monitor {
		return nil
	}
	return c.board
}

// EndInput lets the desktop take no input anymore, while the pictures go on.
func (c *Capture) EndInput() { c.mu.Lock(); c.control = false; c.mu.Unlock() }

func (c *Capture) input(what string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.control || c.ended {
		return false
	}
	c.inputs = append(c.inputs, what)
	return true
}

func (c *Capture) press(what string, down bool) {
	if !c.input(what + " " + map[bool]string{true: "down", false: "up"}[down]) {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if down {
		c.down[what] = true
	} else {
		delete(c.down, what)
	}
}

func (c *Capture) Move(x, y float64)  { c.input(fmt.Sprintf("move %g %g", x, y)) }
func (c *Capture) Wheel(x, y float64) { c.input(fmt.Sprintf("wheel %g %g", x, y)) }

func (c *Capture) Button(b screen.Button, down bool) { c.press(fmt.Sprintf("button %d", b), down) }

func (c *Capture) Key(code string, down bool) bool {
	if !screen.KnownKey(code) {
		return false
	}
	c.press("key "+code, down)
	if c.board != nil && down {
		c.board.pressed(code)
	}
	return true
}

func (c *Capture) Release() {
	c.input("release")
	c.mu.Lock()
	clear(c.down)
	c.mu.Unlock()
}

func (c *Capture) Close() {
	c.Release()
	c.End(nil)
}
