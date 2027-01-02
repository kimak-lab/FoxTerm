package screen

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	"foxterm/internal/domain/screen"
)

func (s *system) SetUp(ctx context.Context) (control bool, err error) {
	if s.missing(ctx) != "" || s.noPortal(ctx) != "" {
		return false, screen.ErrNotSupported
	}
	s.opening.Lock()
	defer s.opening.Unlock()
	if err := s.visible(ctx); err != nil {
		return false, err
	}
	conn, err := s.connect()
	if err != nil {
		return false, err
	}
	p, next, err := openPortal(ctx, conn, sourceMonitor, "", true, true)
	if err != nil {
		return false, s.notOpened(ctx, "", err)
	}
	control = p.control
	clip := p.clip != nil
	p.close()
	if next == "" {
		return false, errNotKept
	}
	if err := s.keep(next); err != nil {
		return control, err
	}
	return control, s.keepClipboard(clip)
}

var errNotKept = errors.New("The desktop did not keep the choice. Try again, and let it remember the selection in the dialog.")

func (s *system) Open(ctx context.Context, kind screen.Kind, ask bool) (screen.Capture, error) {
	if kind != screen.Monitor && kind != screen.Window {
		return nil, errors.New("Choose a screen or a window.")
	}
	if s.missing(ctx) != "" || s.noPortal(ctx) != "" {
		return nil, screen.ErrNotSupported
	}
	s.opening.Lock()
	defer s.opening.Unlock()
	token := ""
	if !ask {
		if token = s.token(); kind != screen.Monitor || token == "" {
			return nil, screen.ErrNotSetUp
		}
	}
	if err := s.visible(ctx); err != nil {
		return nil, err
	}
	conn, err := s.connect()
	if err != nil {
		return nil, err
	}
	source := sourceMonitor
	if kind == screen.Window {
		source = sourceWindow
	}
	p, next, err := openPortal(ctx, conn, source, token, !ask, kind == screen.Monitor && (ask || s.clipboard()))
	if err != nil {
		return nil, s.notOpened(ctx, token, err)
	}
	if !ask {
		if err := s.keep(next); err != nil {
			log.Printf("the screen has to be set up again the next time: %v", err)
		}
		// See openPortal, which does not end with ctx.
		if ctx.Err() != nil {
			p.close()
			return nil, ctx.Err()
		}
	}
	c, err := newCapture(ctx, p, kind)
	if err != nil {
		p.close()
		return nil, err
	}
	return c, nil
}

// visible returns ErrLocked if the system would not show the screen now. A token that is used then can
// be lost, or the user finds a dialog when they come back.
func (s *system) visible(ctx context.Context) error {
	if locked, _ := s.locked(ctx); locked && s.extension(ctx) != screen.ExtensionOn {
		return screen.ErrLocked
	}
	return nil
}

// notOpened turns an error of openPortal into one for the caller. The connection is closed already.
func (s *system) notOpened(ctx context.Context, token string, err error) error {
	spent := token != "" && errors.Is(err, errToken)
	if ctx.Err() != nil && !spent {
		return ctx.Err()
	}
	// The screen may have been locked meanwhile.
	if locked := s.visible(context.WithoutCancel(ctx)); locked != nil {
		return locked
	}
	switch {
	case spent:
		// The user has to choose again.
		log.Printf("the screen has to be set up again: %v", err)
		_ = s.Forget()
		return screen.ErrNotSetUp
	case token != "":
		// Such as while the portal starts. Nobody may be there to set it up again, so the token is kept.
		log.Printf("cannot open the screen: %v", err)
		return errNotNow
	}
	return err
}

var errNotNow = errors.New("The desktop does not share its screen at the moment. Try again.")

type capture struct {
	kind   screen.Kind
	portal *portal
	video  *video
	input  *ei // nil without control

	closing sync.Once
	mu      sync.Mutex
	closed  bool // by Close
	ended   bool // by the system
	err     error
	// The last sizes, for Move.
	partX, partY float64

	pictures chan screen.Picture
}

// endTimeout is how long the portal may take to say that it has ended a session, after its video has.
const endTimeout = 300 * time.Millisecond

// inputTimeout is how long the devices for input may take. They need a few milliseconds.
const inputTimeout = 2 * time.Second

func newCapture(ctx context.Context, p *portal, kind screen.Kind) (*capture, error) {
	c := &capture{kind: kind, portal: p, pictures: make(chan screen.Picture), partX: 1, partY: 1}
	pipeWire, err := p.pipeWire(ctx)
	if err != nil {
		return nil, err
	}
	if c.video, err = startVideo(pipeWire, p.stream, kind); err != nil {
		return nil, err
	}
	if p.control {
		// Now, and not with the first input: programs need a moment until they know the new devices.
		if c.input, err = p.input(ctx); err != nil {
			log.Printf("the screen is shared without control: %v", err)
		}
	}
	go c.run()
	return c, nil
}

func (p *portal) input(ctx context.Context) (*ei, error) {
	f, err := p.eis(ctx)
	if err != nil {
		return nil, err
	}
	e, err := newEI(f, p.mapping, p.x, p.y)
	if err != nil {
		return nil, err
	}
	for end := time.Now().Add(inputTimeout); !e.ready(); {
		select {
		case <-time.After(2 * time.Millisecond):
		case <-e.done:
			return nil, errors.New("the desktop did not accept input")
		}
		if time.Now().After(end) || ctx.Err() != nil {
			e.close()
			return nil, errors.New("the desktop has no mouse and keyboard for input")
		}
	}
	return e, nil
}

// run ends the capture when the system or GStreamer does, and notes the sizes of the pictures.
func (c *capture) run() {
	go func() {
		select {
		case <-c.portal.closed:
			c.mu.Lock()
			c.ended = true
			c.mu.Unlock()
			c.finish()
		case <-c.video.done:
		}
	}()
	stop := c.video.done
	for p := range c.video.pictures {
		c.mu.Lock()
		c.partX, c.partY = float64(p.ShownWidth)/float64(p.Width), float64(p.ShownHeight)/float64(p.Height)
		c.mu.Unlock()
		select {
		case c.pictures <- p:
		case <-stop:
		}
	}
	<-c.video.done
	c.mu.Lock()
	closed := c.closed
	c.mu.Unlock()
	if !closed {
		// The video may notice the end first. It matters who has ended it: what the user has stopped is not
		// opened again.
		select {
		case <-c.portal.closed:
			c.mu.Lock()
			c.ended = true
			c.mu.Unlock()
		case <-time.After(endTimeout):
		}
	}
	c.mu.Lock()
	switch {
	case c.closed:
	case c.ended:
		c.err = screen.ErrEnded
	default:
		c.err = screen.ErrStopped
	}
	c.mu.Unlock()
	close(c.pictures)
	c.finish()
}

// finish ends everything once. The input goes first, so that nothing stays pressed.
func (c *capture) finish() {
	c.closing.Do(func() {
		if c.input != nil {
			c.input.close()
		}
		c.video.stop()
		c.portal.close()
	})
}

func (c *capture) Close() {
	c.mu.Lock()
	c.closed = true
	c.mu.Unlock()
	c.finish()
}

func (c *capture) Kind() screen.Kind               { return c.kind }
func (c *capture) Pictures() <-chan screen.Picture { return c.pictures }
func (c *capture) Refresh()                        { c.video.refresh() }
func (c *capture) Hold(on bool)                    { c.video.gate.hold(on) }
func (c *capture) CanControl() bool                { return c.input != nil && c.input.works() }
func (c *capture) Clipboard() screen.Clipboard {
	if c.portal.clip == nil {
		return nil // and not an interface with nil in it
	}
	return c.portal.clip
}
func (c *capture) Err() error { c.mu.Lock(); defer c.mu.Unlock(); return c.err }

func (c *capture) Move(x, y float64) {
	if c.input == nil {
		return
	}
	c.mu.Lock()
	x, y = min(max(x, 0), 1)*c.partX, min(max(y, 0), 1)*c.partY
	c.mu.Unlock()
	c.input.move(x, y)
}

// buttons has the codes of linux/input-event-codes.h.
var buttons = map[screen.Button]uint32{screen.Left: 0x110, screen.Right: 0x111, screen.Middle: 0x112, screen.Back: 0x113, screen.Forward: 0x114}

func (c *capture) Button(b screen.Button, down bool) {
	if code := buttons[b]; c.input != nil && code != 0 {
		c.input.press(eiButton, code, down)
	}
}

func (c *capture) Wheel(x, y float64) {
	if c.input != nil {
		c.input.wheel(x, y)
	}
}

func (c *capture) Key(code string, down bool) bool {
	n := screen.KeyCode(code)
	if c.input != nil && n != 0 {
		c.input.press(eiKeyboard, n, down)
	}
	return n != 0
}

func (c *capture) Release() {
	if c.input != nil {
		c.input.release()
	}
}
