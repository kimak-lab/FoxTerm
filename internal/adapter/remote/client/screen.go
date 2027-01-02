package client

// The screen of another computer, for a window that shows it. Like the ports, it has a connection of its
// own next to the one for terminals, so that typing there does not wait behind the pictures. It is made
// when the window opens, and lives as long as the window, and as the connection for terminals.
//
// Only a window of the app may use this. Agents never get a way to it, see Backend and Agents.

import (
	"cmp"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"sync"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/wire"
	"foxterm/internal/domain/access"
)

// ScreenView is the connection to the page that shows the screen: a stream of Wails.
type ScreenView interface {
	// Send must fail once the connection has ended.
	Send([]byte) error
	Receive() ([]byte, error)
	Close() error
}

// SystemKeys are the keys that the desktop of this computer takes before the window of the page gets them, such as
// Super and Alt+Tab.
type SystemKeys interface {
	// Take asks the desktop for them, or gives them back. It must not wait. changed is told when the desktop hands
	// them over and when it takes them back, and may be told nothing if it refuses.
	Take(take bool, changed func(got bool))
}

const (
	// The first byte of a message to the page says what follows: JSON, or a picture. That has a byte which
	// is 1 if the picture needs no other one, then the width and height that are shown, with two bytes
	// each, and then the picture in VP8.
	viewText    = 0
	viewPicture = 1

	// maxUndrawn is how many pictures the page may have before it has drawn them. Then the host is not
	// told about more, so it stops making them. Each one that waits is a delay.
	maxUndrawn = 3
	// maxQueued limits what waits for the page. A host that follows the protocol does not send that much.
	maxQueued = 2 * wire.MaxPicture
	// maxRequests is how many requests of the page can wait for a network that takes nothing.
	maxRequests = 1024
	// maxPointers is more than the devices that can watch a screen.
	maxPointers = 32
)

// ScreenStatus is what the window shows about the connection.
type ScreenStatus string

const (
	ScreenConnecting ScreenStatus = "connecting"
	ScreenOn         ScreenStatus = "on"
	// ScreenWaiting means that the app tries again by itself.
	ScreenWaiting ScreenStatus = "waiting"
	// ScreenStopped means that the user has to choose to try again.
	ScreenStopped ScreenStatus = "stopped"
)

// screenNews is a JSON message to the page. Type is "state", which has all of the first part, "pointers",
// "delay", "moves", "keys", or "notice".
type screenNews struct {
	Type string `json:"type"`

	Name   string       `json:"name,omitempty"`
	Status ScreenStatus `json:"status,omitempty"`
	// Code is that of the host, if it has refused or ended this. Message says what is wrong.
	Code    api.Code         `json:"code,omitempty"`
	Message string           `json:"message,omitempty"`
	Screen  *api.ScreenState `json:"screen,omitempty"`

	Pointers []api.ScreenPointerOf `json:"pointers,omitempty"`
	// Delay is how long a message takes to the host and back, in milliseconds.
	Delay int64 `json:"delay,omitempty"`
	// Moves are the files on their way between the two computers.
	Moves []clipMoveNews `json:"moves,omitempty"`
	// Got says whether the page gets the keys of SystemKeys.
	Got bool `json:"got,omitempty"`
}

// screenMessage is a message of the page.
type screenMessage struct {
	// Type is "drawn" for each picture, "visible", "pointer", "control", "input", "retry", "keys", or "move". That
	// has the ID of a clipMoveNews, and Take says whether it may go on. For "keys", it says whether the page wants
	// those of SystemKeys.
	Type    string `json:"type"`
	Visible bool   `json:"visible"`
	Take    bool   `json:"take"`
	api.ScreenPointerArgs
	Inputs []api.ScreenInputOne `json:"inputs"`
	ID     int                  `json:"id"`
}

// screenViewer is one window that shows the screen.
type screenViewer struct {
	client *Client
	view   ScreenView
	keys   SystemKeys // nil if there is no way to get them
	ctx    context.Context
	cancel context.CancelFunc
	wake   chan struct{} // there may be a connection for terminals now
	retry  chan struct{} // the user wants to try again
	work   sync.WaitGroup

	mu    sync.Mutex
	ready *sync.Cond // for the page
	out   [][]byte   // messages for the page
	size  int        // bytes in out
	shown screenNews // the last state
	link  *link      // while the host sends pictures
	told  *link      // whose host has sent an event with its state
	// owed are bytes that have arrived and that the host was not told about, and undrawn the pictures
	// that the page has not drawn. Hidden means that nobody sees it.
	owed, undrawn int
	hidden        bool
	acks          chan struct{}
	requests      chan api.Request // of link, in order

	// clip is set while things can be copied between the two computers, see clipboard.go. offers counts what
	// was copied here meanwhile.
	clip     *clipSide
	offers   int
	moves    []*clipMove
	lastMove int
}

// ServeScreen shows the screen of the host in a page, until the connection to the page ends. Only one is
// served at a time: a new one ends the one before. keys can be nil.
func (c *Client) ServeScreen(view ScreenView, keys SystemKeys) {
	v := &screenViewer{client: c, view: view, keys: keys, wake: make(chan struct{}, 1), retry: make(chan struct{}, 1), acks: make(chan struct{}, 1)}
	v.ctx, v.cancel = context.WithCancel(c.ctx)
	v.ready = sync.NewCond(&v.mu)
	c.mu.Lock()
	before := c.screen
	c.screen = v
	c.mu.Unlock()
	if before != nil {
		before.cancel()
	}
	v.work.Go(v.write)
	v.work.Go(v.run)
	stop := context.AfterFunc(v.ctx, func() {
		v.mu.Lock()
		v.ready.Signal()
		v.mu.Unlock()
		_ = view.Close()
	})
	defer stop()
	for {
		data, err := view.Receive()
		if err != nil {
			break
		}
		var m screenMessage
		if json.Unmarshal(data, &m) == nil {
			v.receive(m)
		}
	}
	v.cancel()
	if keys != nil {
		keys.Take(false, nil)
	}
	v.work.Wait()
	_ = view.Close()
	c.mu.Lock()
	if c.screen == v {
		c.screen = nil
	}
	c.mu.Unlock()
}

// signal tells a window that the connection for terminals was made.
func (c *Client) signalScreen() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.screen != nil {
		poke(c.screen.wake)
	}
}

func poke(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// write passes messages on to the page, in order.
func (v *screenViewer) write() {
	for {
		v.mu.Lock()
		for len(v.out) == 0 && v.ctx.Err() == nil {
			v.ready.Wait()
		}
		if v.ctx.Err() != nil {
			v.mu.Unlock()
			return
		}
		m := v.out[0]
		v.out = v.out[1:]
		v.size -= len(m)
		v.mu.Unlock()
		if v.view.Send(m) != nil {
			v.cancel()
			return
		}
	}
}

// putLocked queues a message for the page. It reports false if too much waits.
func (v *screenViewer) putLocked(m []byte) bool {
	if v.size+len(m) > maxQueued {
		return false
	}
	v.out = append(v.out, m)
	v.size += len(m)
	v.ready.Signal()
	return true
}

func (v *screenViewer) tell(n screenNews) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.tellLocked(n)
}

func (v *screenViewer) tellLocked(n screenNews) {
	if body, err := json.Marshal(n); err == nil {
		v.putLocked(append([]byte{viewText}, body...))
	}
}

// show tells the page how it goes, if that has changed.
func (v *screenViewer) show(n screenNews) { v.showOf(nil, false, n) }

// showOf shows what the host has said over l. The answer to the first request is left out if an event has
// been faster, because that is newer.
func (v *screenViewer) showOf(l *link, event bool, n screenNews) {
	v.client.mu.Lock()
	n.Name = v.client.host.Name
	v.client.mu.Unlock()
	n.Type = "state"
	v.mu.Lock()
	defer v.mu.Unlock()
	if event {
		v.told = l
	} else if l != nil && v.told == l {
		return
	}
	if n.Screen == nil && v.shown.Screen == nil && n.Status == v.shown.Status && n.Message == v.shown.Message && n.Code == v.shown.Code {
		return
	}
	v.shown = n
	v.tellLocked(n)
	v.clipLocked(l, n.Screen)
}

// receive takes a message of the page. It must not wait for the network: what the user does gets the time
// at which it arrives here.
func (v *screenViewer) receive(m screenMessage) {
	switch m.Type {
	case "retry":
		poke(v.retry)
		return
	case "keys":
		changed := func(got bool) { v.tell(screenNews{Type: "keys", Got: got}) }
		if v.keys != nil {
			v.keys.Take(m.Take, changed)
		} else if m.Take {
			changed(false)
		}
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	switch m.Type {
	case "drawn":
		v.undrawn = max(0, v.undrawn-1)
		poke(v.acks)
		return
	case "visible":
		v.hidden = !m.Visible
		poke(v.acks)
		return
	case "move":
		v.answerMoveLocked(m.ID, m.Take)
		return
	}
	if v.link == nil {
		return
	}
	switch m.Type {
	case "pointer":
		v.askLocked(api.ScreenPointer, m.ScreenPointerArgs)
	case "input":
		for part := range slices.Chunk(m.Inputs, api.MaxScreenInputs) {
			v.askLocked(api.ScreenInput, api.ScreenInputArgs{Inputs: part})
		}
	case "control":
		// The answer matters only if it is an error. That who has control has changed comes as an event.
		l := v.link
		v.work.Go(func() {
			ctx, cancel := context.WithTimeout(v.ctx, callTimeout)
			defer cancel()
			if err := l.call(ctx, api.ScreenControl, api.ScreenControlArgs{Take: m.Take}, nil); err != nil && l.running() {
				v.tell(screenNews{Type: "notice", Message: v.toldBy(err).Error()})
			}
		})
	}
}

// askLocked queues a request without an answer, with the time of now.
func (v *screenViewer) askLocked(op string, args any) {
	body, err := json.Marshal(args)
	if err != nil {
		return
	}
	select {
	case v.requests <- api.Request{Op: op, At: v.link.hostNow(), Args: body}:
	default:
		// The network takes nothing anymore. Leaving something out could leave a key pressed.
		v.link.close(errLost)
	}
}

// run keeps a connection for the screen while the window is open.
func (v *screenViewer) run() {
	attempt := 0
	for v.ctx.Err() == nil {
		terminals, err := v.client.online()
		if err != nil {
			v.offline()
			select {
			case <-v.wake:
			case <-v.retry:
				v.client.Retry()
			case <-v.ctx.Done():
			}
			continue
		}
		v.show(screenNews{Status: ScreenConnecting})
		started := time.Now()
		err = v.connect(terminals)
		if v.ctx.Err() != nil {
			return
		}
		// See forwarder.run about another app that has the same key.
		if time.Since(started) >= retryAfter[len(retryAfter)-1] {
			attempt = 0
		}
		n := screenNews{Status: ScreenWaiting, Message: fmt.Sprintf("The connection to %s was lost. FoxTerm connects again.", v.name())}
		var refused *api.Error
		var local *Error
		switch {
		case errors.As(err, &refused):
			n = screenNews{Status: ScreenStopped, Code: refused.Code, Message: refused.Message}
		case errors.As(err, &local) && local.Permanent:
			n = screenNews{Status: ScreenStopped, Message: local.Message}
		case errors.Is(err, errTimeout), errors.Is(err, ErrNoAnswer), errors.Is(err, context.DeadlineExceeded):
			n.Message = fmt.Sprintf("%s did not answer in time. FoxTerm tries again.", v.name())
		}
		var wait <-chan time.Time
		if n.Status == ScreenWaiting {
			wait = time.After(retryAfter[min(attempt, len(retryAfter)-1)])
			attempt++
		}
		v.show(n)
		for again := false; !again; {
			select {
			case <-wait:
				again = true
			case <-v.wake:
				again = n.Status == ScreenWaiting // the network works again
			case <-v.retry:
				attempt, again = 0, true
			case <-v.ctx.Done():
				return
			}
		}
	}
}

func (v *screenViewer) name() string {
	v.client.mu.Lock()
	defer v.client.mu.Unlock()
	return v.client.host.Name
}

// offline says why there is no connection for terminals.
func (v *screenViewer) offline() {
	v.client.mu.Lock()
	status, message := v.client.status, v.client.message
	v.client.mu.Unlock()
	n := screenNews{Status: ScreenWaiting, Message: cmp.Or(message, errOffline.Error())}
	switch status {
	case Connecting:
		n = screenNews{Status: ScreenConnecting}
	case Stopped:
		n.Status = ScreenStopped
	}
	v.show(n)
}

// unable says why the host has no screen to show.
func (v *screenViewer) unable(os string) error {
	if os != "" && os != "linux" {
		return &Error{Permanent: true, Message: fmt.Sprintf("FoxTerm on %s cannot share its screen. For now, this only works on Linux.", v.name())}
	}
	return &Error{Permanent: true, Message: fmt.Sprintf("FoxTerm on %s is too old for this.", v.name())}
}

// connect makes the connection for the screen, and shows it until the connection or sharing ends. The
// error says why.
func (v *screenViewer) connect(terminals *link) error {
	v.client.mu.Lock()
	cfg, os := v.client.cfg, v.client.os
	cfg.Host = v.client.host // with the command that has worked
	v.client.mu.Unlock()
	if offer, _ := v.client.offered(); cfg.guest != nil && !offer.Watch {
		return errNoScreen
	} else if cfg.guest == nil && !slices.Contains(terminals.features, api.FeatureScreen) {
		return v.unable(os)
	}

	ctx, cancel := context.WithCancel(v.ctx)
	defer cancel()
	// It goes over the same network as the connection for terminals, and ends with that one.
	go func() {
		select {
		case <-terminals.done:
			cancel()
		case <-ctx.Done():
		}
	}()
	ended := make(chan *api.Error, 1)
	// Whoever calls open calls end, which returns once nothing of the connection arrives anymore.
	open := func(conn *wire.Conn, hello wire.Hello) (l *link, end func()) {
		l = newLink(conn, nil, func(uint32, []byte) {})
		l.features = hello.Features
		l.event = func(name string, data []byte) { v.event(l, ended, name, data) }
		l.picture = v.assemble(l)
		if cfg.desk != nil && slices.Contains(hello.Features, api.FeatureScreenClipboard) {
			l.mux = l.newMux(api.ScreenClipWindow, api.ScreenClipClose)
		}
		stop := context.AfterFunc(ctx, func() { l.close(errLost) })
		read := make(chan struct{})
		go func() { l.run(); close(read) }()
		return l, func() {
			stop()
			l.close(errLost)
			<-read
			if l.mux != nil {
				l.mux.Wait()
			}
		}
	}
	var l *link
	var end func()
	if cfg.guest != nil {
		var err error
		if l, end, err = v.asGuest(ctx, cfg, open); err != nil {
			return err
		}
	} else {
		conn, hello, err := dial(withHello(ctx, api.ScreenHello(cfg.App)), cfg, wire.Pin(cfg.Host.Key))
		if err != nil {
			return err
		}
		if !slices.Contains(hello.Features, api.FeatureScreen) {
			conn.NetConn().Close()
			return v.unable(hello.OS)
		}
		l, end = open(conn, hello)
	}
	defer end()
	if err := l.ping(ctx); err != nil {
		return l.reason(err)
	}

	requests := make(chan api.Request, maxRequests)
	v.mu.Lock()
	v.link, v.requests, v.owed, v.undrawn = l, requests, 0, 0
	v.mu.Unlock()
	defer func() {
		v.mu.Lock()
		v.link = nil
		v.endClipLocked()
		// The page does not get old pictures of a connection that is gone.
		v.out = slices.DeleteFunc(v.out, func(m []byte) bool {
			old := m[0] == viewPicture
			if old {
				v.size -= len(m)
			}
			return old
		})
		v.mu.Unlock()
	}()
	v.work.Go(func() { v.life(l) })
	v.work.Go(func() { v.acknowledge(l) })
	v.work.Go(func() {
		for {
			select {
			case r := <-requests:
				_ = l.w.JSON(r)
			case <-l.done:
				return
			}
		}
	})

	var state api.ScreenState
	soon, done := context.WithTimeout(ctx, callTimeout)
	defer done()
	if err := l.call(soon, api.ScreenOpen, struct{}{}, &state); err != nil {
		return v.toldBy(err)
	}
	v.showOf(l, false, screenNews{Status: ScreenOn, Screen: v.screenOf(l, state)})
	select {
	case reason := <-ended:
		return v.toldBy(reason)
	case <-l.done:
	}
	select {
	case reason := <-ended: // it came just before the connection ended
		return v.toldBy(reason)
	default:
		return l.reason(errLost)
	}
}

// event takes what the host says about the screen.
func (v *screenViewer) event(l *link, ended chan<- *api.Error, name string, data []byte) {
	var err error
	switch name {
	case api.Refused:
		l.refuse(data)
	case api.ScreenChanged:
		var state api.ScreenState
		if err = json.Unmarshal(data, &state); err == nil {
			v.showOf(l, true, screenNews{Status: ScreenOn, Screen: v.screenOf(l, state)})
		}
	case api.ScreenPointers:
		var list api.ScreenPointerList
		if err = json.Unmarshal(data, &list); err == nil {
			list.Pointers = list.Pointers[:min(len(list.Pointers), maxPointers)]
			for i := range list.Pointers {
				p := &list.Pointers[i]
				p.ID, p.X, p.Y = access.CleanName(p.ID), max(0, min(1, p.X)), max(0, min(1, p.Y))
			}
			v.tell(screenNews{Type: "pointers", Pointers: list.Pointers})
		}
	case api.ScreenEnded:
		reason := &api.Error{}
		if err = json.Unmarshal(data, reason); err == nil {
			reason.Message = cmp.Or(reason.Message, "The screen is not shared anymore.")
			select {
			case ended <- reason:
			default:
			}
		}
	default:
		err = v.clipEvent(l, name, data)
	}
	if err != nil {
		l.close(errLost)
	}
}

// screenOf returns what the page is told about the screen.
func (v *screenViewer) screenOf(l *link, s api.ScreenState) *api.ScreenState {
	switch {
	case v.client.cfg.desk == nil:
		s.Clipboard = "" // it does not work here
	case l.mux == nil:
		s.Clipboard = clipOld
	}
	out := cleanScreen(s)
	if g := v.client.cfg.guest; g != nil {
		for i := range out.Viewers {
			if o := &out.Viewers[i]; !o.You && o.Person.Name == "" {
				// The host does not say which computers its owner has, or who somebody of another organization is.
				if o.Person.ID == api.OwnerID {
					o.Person.Name = cmp.Or(g.host.Person, "The owner")
				}
				o.Device = ""
			}
		}
	}
	return out
}

// cleanScreen makes what another computer says about its screen safe to show.
func cleanScreen(s api.ScreenState) *api.ScreenState {
	s.Kind, s.Holder, s.Clipboard = access.CleanName(s.Kind), access.CleanName(s.Holder), access.CleanName(s.Clipboard)
	s.Viewers = slices.Clone(s.Viewers[:min(len(s.Viewers), maxPointers)])
	for i := range s.Viewers {
		o := &s.Viewers[i]
		for _, text := range []*string{&o.ID, &o.Device, &o.Person.ID, &o.Person.Name} {
			*text = access.CleanName(*text)
		}
		o.Device = cmp.Or(o.Device, "Unnamed")
	}
	if s.Viewers == nil {
		s.Viewers = []api.ScreenViewer{}
	}
	return &s
}

// assemble returns what puts the pictures of a connection together for the page.
func (v *screenViewer) assemble(l *link) func(wire.ScreenPart) bool {
	const head = 6
	var open []byte
	return func(p wire.ScreenPart) bool {
		if p.First {
			open = append(make([]byte, 0, head+len(p.Data)), viewPicture, 0)
			if p.Key {
				open[1] = 1
			}
			open = binary.BigEndian.AppendUint16(open, p.Width)
			open = binary.BigEndian.AppendUint16(open, p.Height)
		} else if open == nil {
			return false
		}
		if len(open)+len(p.Data) > head+wire.MaxPicture {
			return false
		}
		open = append(open, p.Data...)
		v.mu.Lock()
		defer v.mu.Unlock()
		v.owed += len(p.Data)
		if p.Last {
			if v.link == l {
				if !v.putLocked(open) {
					return false
				}
				v.undrawn++
			}
			open = nil
		}
		poke(v.acks)
		return true
	}
}

// acknowledge tells the host what has arrived, unless the page is behind or nobody sees it.
func (v *screenViewer) acknowledge(l *link) {
	for {
		select {
		case <-v.acks:
		case <-l.done:
			return
		}
		v.mu.Lock()
		n := v.owed
		if v.hidden || v.undrawn >= maxUndrawn || v.link != l {
			n = 0
		} else {
			v.owed = 0
		}
		v.mu.Unlock()
		if n > 0 {
			l.tell(api.ScreenAck, api.AckArgs{Bytes: n})
		}
	}
}

// life gives a sign of life, without which the host takes control away, and measures the delay.
func (v *screenViewer) life(l *link) {
	beat := time.NewTicker(lifeEvery)
	defer beat.Stop()
	free := make(chan struct{}, 1)
	free <- struct{}{}
	told := int64(math.MinInt64)
	for {
		select {
		case <-free:
			v.work.Go(func() {
				start := time.Now()
				if l.ping(v.ctx) != nil {
					l.close(errLost)
					return
				}
				if ms := max(1, time.Since(start).Milliseconds()); ms != told {
					told = ms
					v.tell(screenNews{Type: "delay", Delay: ms})
				}
				free <- struct{}{}
			})
		default:
			l.tell(api.Ping, nil) // the last one is still on its way
		}
		select {
		case <-beat.C:
		case <-l.done:
			return
		}
	}
}
