package host

// Devices can watch the screen of this computer, and one of them can use its mouse and keyboard. The
// screen is captured and encoded once, however many watch. The user of this computer chooses it once in a
// dialog of the system, and can share one window instead, or stop it all.
//
// Everything about who may do what is decided here, and never by a client.

import (
	"context"
	"errors"
	"log"
	"math"
	"slices"
	"sync"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/wire"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/screen"
)

const (
	// maxScreenViewers is how many devices can watch at the same time.
	maxScreenViewers = 5
	// screenOpenTimeout limits how long a client waits for the screen. No dialog is involved.
	screenOpenTimeout = 15 * time.Second
	// screenBehind is how long a picture may wait for a slow device. Then everything that waits is dropped,
	// and the device goes on with the next picture that needs no other one.
	screenBehind = 250 * time.Millisecond
	// screenLate is how late the pictures on their way to a device may be before it gets no new ones. This
	// limits the delay of a device that draws them too slowly, or whose network takes too few.
	screenLate = 50 * time.Millisecond
	// screenRefresh is how often a device that is behind may ask for a picture that needs no other one,
	// because everybody gets that.
	screenRefresh = time.Second
	// maxScreenRestarts is how often the screen is opened again when its video has stopped soon after it was
	// opened, which is before restartedLately. That is longer than a capture waits for its first picture.
	maxScreenRestarts = 5
	restartedLately   = 30 * time.Second
	// unlockTime is how long the desktop may take to check a password that a device has typed.
	unlockTime = 30 * time.Second
)

var (
	errScreenUnsupported = errors.New("The other computer cannot share its screen.")
	errScreenNotOpen     = errors.New("The screen is not open.")
	errScreenFull        = &api.Error{Code: api.ScreenFull, Message: "Too many devices watch this screen already."}
	errScreenStopped     = &api.Error{Code: api.ScreenStopped, Message: "Sharing the screen was stopped on the other computer. Somebody has to allow it there again."}
	errScreenNoInput     = errors.New("The desktop of the other computer does not take input. Set up the screen there again, and allow it in the dialog.")
	errScreenNoControl   = &api.Error{Code: api.ScreenNoControl, Message: "Another device has control of this screen now."}
	errScreenOften       = &api.Error{Code: api.Busy, Message: "The screen was opened too often. Wait a moment."}
	errScreenAsking      = errors.New("The dialog of the system is open already.")
	errScreenChoosing    = &api.Error{Code: api.Busy, Message: "Somebody chooses what to share on the other computer. Try again in a moment."}
)

// screens shares the screen of this computer, for one Server.
type screens struct {
	server *Server
	system screen.System
	ctx    context.Context // ends with close
	cancel context.CancelFunc
	work   sync.WaitGroup

	// opening is held while a capture starts, so that two devices do not start two.
	opening chan struct{}
	// input is held while something is done with the mouse and keyboard, or with who may do that. So
	// nothing of a device arrives anymore once another one has control. It is taken before mu.
	input sync.Mutex
	// awake keeps the changes of release in order.
	awake   sync.Mutex
	release func() // of screen.System.KeepAwake

	mu     sync.Mutex
	share  *share // nil while nothing is captured
	asking bool   // a dialog of the system is open
	closed bool
}

// share is what is captured now, and who watches.
type share struct {
	capture screen.Capture
	since   time.Time
	// byHost means that the user of this computer has started it, so it goes on while nobody watches.
	byHost  bool
	unwatch func() // of screen.System.WatchLock and screen.Clipboard.Watch
	viewers []*screenViewer
	holder  *screenViewer
	clip    *clip // of holder, nil if it cannot copy and paste, see clip.go
	locked  bool
	// heard means that WatchLock has told about a change, which is newer than what Status says.
	heard bool
	// typedAt is when a device last typed or clicked on the locked screen. The password may still be
	// checked after it has left or lost control.
	typedAt time.Time
	// relock means that the screen was unlocked from a device, so it has to be locked again once nobody
	// watches anymore.
	relock bool
	// restarts counts how often this was opened again lately, see screens.restart.
	restarts int
	// began means that there was a picture, and held that no device can take one now.
	began, held bool
}

// paceLocked lets the capture wait while no device can take a picture. If nobody watches, it goes on.
func (s *share) paceLocked(now time.Time) {
	held := len(s.viewers) > 0 && !slices.ContainsFunc(s.viewers, func(v *screenViewer) bool { return v.ready(now) })
	if held != s.held {
		s.held = held
		s.capture.Hold(held)
	}
}

// fromDevice reports whether a device has unlocked the screen, if it is unlocked now. If nobody has control
// or had it just now, it was the user of this computer. This may be wrong if both are there, and then the
// screen is locked once too often.
func (s *share) fromDevice() bool {
	return s.holder != nil && !isGuest(s.holder) || time.Since(s.typedAt) < unlockTime
}

// screenViewer is a device that watches. Its fields belong to screens.mu.
type screenViewer struct {
	conn screenUser
	// entry is the start of the entries of the log about it, because the device may be gone at the end.
	entry access.Event
	since time.Time
	wake  *sync.Cond

	gone  bool       // it has left
	ended *api.Error // sharing has ended, which it has to be told

	queue  []queuedPicture
	queued int       // bytes in queue
	wait   bool      // for the next picture that needs no other one
	asked  time.Time // when the capture was last asked for that

	pointer      *api.ScreenPointerArgs
	tellState    bool
	tellPointers bool
	tellClip     bool
}

type queuedPicture struct {
	screen.Picture
	at time.Time
}

func newScreens(s *Server, system screen.System) *screens {
	if system == nil {
		return nil
	}
	x := &screens{server: s, system: system, opening: make(chan struct{}, 1)}
	x.ctx, x.cancel = context.WithCancel(context.Background())
	return x
}

// close ends sharing, because remote access is turned off or the app quits.
func (x *screens) close() {
	if x == nil {
		return
	}
	x.mu.Lock()
	x.closed = true
	x.mu.Unlock()
	x.cancel()
	x.end(nil, "ok: remote access was turned off", &api.Error{Code: api.ScreenGone, Message: "The screen is not shared anymore."})
	x.work.Wait()
}

func (x *screens) log(e access.Event) { x.server.log(e) }

// here starts an entry of the log about the user of this computer.
func (x *screens) here(event, result string) access.Event {
	return access.Event{Event: event, Result: result, Person: string(access.Owner)}
}

// open lets a device watch, and starts to capture the screen if nothing is shared yet.
func (x *screens) open(c screenUser) (api.ScreenState, error) {
	if !x.server.spendBudget(api.ScreenOpen, c.userID()) {
		return api.ScreenState{}, errScreenOften
	}
	if err := x.guestMayOpen(c); err != nil {
		return api.ScreenState{}, err
	}
	ctx, cancel := context.WithTimeout(c.line().ctx, screenOpenTimeout)
	defer cancel()
	select {
	case x.opening <- struct{}{}:
		defer func() { <-x.opening }()
	case <-ctx.Done():
		return api.ScreenState{}, ctx.Err()
	}
	x.mu.Lock()
	idle, asking := x.share == nil, x.asking
	x.mu.Unlock()
	if idle && asking {
		return api.ScreenState{}, errScreenChoosing // the system has one dialog at a time, and may take long
	}
	if idle && !mayStart(c) {
		return api.ScreenState{}, errScreenNotShared
	}
	if idle {
		if x.server.cfg.Access.ScreenStopped() {
			return api.ScreenState{}, errScreenStopped
		}
		capture, err := x.system.Open(ctx, screen.Monitor, false)
		if err != nil {
			return api.ScreenState{}, x.openError(err)
		}
		e := c.event("screen-start", "ok: "+string(capture.Kind()))
		if !x.begin(capture, false, nil, e) {
			capture.Close()
			if x.server.cfg.Access.ScreenStopped() {
				return api.ScreenState{}, errScreenStopped
			}
			// The user of this computer may have shared something else meanwhile. Then it is that.
		}
	}
	return x.join(c)
}

// openError is an error of screen.System.Open for a device.
func (x *screens) openError(err error) error {
	switch {
	case errors.Is(err, screen.ErrNotSetUp), errors.Is(err, screen.ErrRefused):
		return &api.Error{Code: api.ScreenNotSetUp, Message: "Sharing the screen is not set up on the other computer. Set it up there in Settings > Remote access."}
	case errors.Is(err, screen.ErrLocked):
		return &api.Error{Code: api.ScreenLocked, Message: "The other computer is locked, and its desktop does not show a locked screen to others."}
	case errors.Is(err, context.DeadlineExceeded):
		return errors.New("The desktop of the other computer did not answer in time.")
	}
	return err
}

// begin makes a capture the one that is shared. Only what the user of this computer has chosen takes the
// place of another one, and whoever watches goes on with it. If again is set, the capture only takes the
// place of that share, while somebody watches it, and who has control keeps it. It reports false if the
// capture may not be shared, and then the caller closes it.
func (x *screens) begin(capture screen.Capture, byHost bool, again *share, e access.Event) bool {
	next := &share{capture: capture, since: time.Now(), byHost: byHost}
	// Before the status is read, so that no change in between is missed.
	next.unwatch = x.system.WatchLock(func(locked bool) { x.lockChanged(next, locked) })
	if b := capture.Clipboard(); b != nil {
		unlock, stop := next.unwatch, b.Watch(func(kinds []screen.ClipKind) { x.hereCopied(next, kinds) })
		next.unwatch = func() { unlock(); stop() }
	}
	status := x.system.Status(x.ctx)
	x.input.Lock()
	x.mu.Lock()
	refused := x.closed
	switch {
	case again != nil:
		refused = refused || x.share != again || len(again.viewers) == 0
	case !byHost:
		// Here, and not before: stop holds first, and then ends what is shared.
		refused = refused || x.share != nil || x.server.cfg.Access.ScreenStopped()
	}
	if refused {
		x.mu.Unlock()
		x.input.Unlock()
		next.unwatch()
		return false
	}
	before := x.share
	if !next.heard {
		next.locked = status.Locked
	}
	if before != nil {
		next.viewers, next.relock, next.typedAt = before.viewers, before.relock, before.typedAt
		if before.locked != next.locked {
			next.relock = before.locked && before.fromDevice()
		}
		for _, v := range next.viewers {
			v.dropQueue()
		}
	}
	if again != nil {
		next.restarts = 1
		if capture.CanControl() {
			next.holder = again.holder
			if x.clipboardLocked(next) == api.ClipOn {
				next.clip, again.clip = again.clip, nil
			}
		}
		if time.Since(again.since) < restartedLately {
			next.restarts += again.restarts
		}
	}
	if before != nil {
		before.endClipLocked()
	}
	x.share = next
	x.stateChangedLocked()
	x.mu.Unlock()
	x.offerHere(next)
	x.input.Unlock()
	if before != nil {
		x.finish(before)
	}
	if again == nil {
		x.log(e)
	}
	x.work.Go(func() { x.pass(next) })
	x.server.cfg.OnChange()
	if byHost && x.server.cfg.Sharing != nil {
		x.server.GuestsChanged() // those who only watch can do that now
	}
	return true
}

// finish ends a capture that is not shared anymore.
func (x *screens) finish(s *share) {
	x.mu.Lock()
	unwatch := s.unwatch
	s.unwatch = nil
	x.mu.Unlock()
	if unwatch != nil {
		unwatch()
	}
	s.capture.Close() // which also lets go of all keys
}

// pass hands the pictures of a share to everyone who watches.
func (x *screens) pass(s *share) {
	for p := range s.capture.Pictures() {
		now := time.Now()
		x.mu.Lock()
		if x.share == s {
			s.began = true
			for _, v := range s.viewers {
				if v.offer(p, now) {
					s.capture.Refresh()
				}
			}
			s.paceLocked(now)
		}
		x.mu.Unlock()
	}
	// The system has ended it, unless it was ended here already.
	x.mu.Lock()
	current := x.share == s
	x.mu.Unlock()
	if !current || errors.Is(s.capture.Err(), screen.ErrStopped) && x.restart(s) {
		return
	}
	reason := &api.Error{Code: api.ScreenGone, Message: "The desktop of the other computer has stopped sharing the screen."}
	if s.capture.Kind() == screen.Window {
		reason.Message = "The window that was shared is closed, or the desktop has stopped sharing it."
	}
	if x.system.Status(x.ctx).Locked {
		reason = x.openError(screen.ErrLocked).(*api.Error)
	}
	if err := s.capture.Err(); err != nil && !errors.Is(err, screen.ErrEnded) {
		log.Printf("sharing the screen failed: %v", err)
	}
	x.end(s, "ok: ended by the system", reason)
}

// restart opens the screen again after its video has stopped, such as after the scale was changed. It
// cannot do that with what the user of this computer has chosen in a dialog.
func (x *screens) restart(s *share) bool {
	if s.byHost || s.restarts >= maxScreenRestarts {
		return false
	}
	select {
	case x.opening <- struct{}{}:
		defer func() { <-x.opening }()
	case <-x.ctx.Done():
		return false
	}
	ctx, cancel := context.WithTimeout(x.ctx, screenOpenTimeout)
	defer cancel()
	capture, err := x.system.Open(ctx, screen.Monitor, false)
	if err != nil {
		log.Printf("cannot share the screen again: %v", err)
		return false
	}
	if !x.begin(capture, false, s, access.Event{}) {
		capture.Close() // it was stopped meanwhile
	}
	return true
}

// ready reports whether a new picture would arrive without much delay.
func (v *screenViewer) ready(now time.Time) bool {
	return len(v.queue) <= 1 && !v.conn.window().Late(screenLate, now)
}

// offer queues a picture for a device, or drops it while the device is behind. It reports whether the device
// needs one now that needs no other one.
func (v *screenViewer) offer(p screen.Picture, now time.Time) (refresh bool) {
	if len(v.queue) > 0 && (now.Sub(v.queue[0].at) > screenBehind || v.queued+len(p.Data) > wire.MaxPicture) {
		v.dropQueue()
	}
	if v.wait && !p.Key {
		if !v.ready(now) || now.Sub(v.asked) < screenRefresh {
			return false
		}
		v.asked = now
		return true
	}
	v.wait = false
	v.queue = append(v.queue, queuedPicture{p, now})
	v.queued += len(p.Data)
	v.wake.Signal()
	return false
}

func (v *screenViewer) dropQueue() { v.queue, v.queued, v.wait = nil, 0, true }

// end stops sharing for everyone. Without a share, it ends the one that there is.
func (x *screens) end(s *share, result string, reason *api.Error) {
	x.mu.Lock()
	if x.share == nil || s != nil && x.share != s {
		x.mu.Unlock()
		return
	}
	s = x.share
	x.share = nil
	s.endClipLocked()
	for _, v := range s.viewers {
		v.ended = reason
		v.dropQueue()
		v.wake.Signal()
	}
	viewers := s.viewers
	x.mu.Unlock()
	x.finish(s)
	for _, v := range viewers {
		x.left(v)
	}
	x.log(x.here("screen-end", result))
	x.nobodyWatches(s)
	if s.byHost {
		x.guestsDone()
	}
	x.server.cfg.OnChange()
}

func (x *screens) left(v *screenViewer) {
	e := v.entry
	e.Event = "screen-leave"
	x.log(e)
}

// nobodyWatches is called once the last device has left a share.
func (x *screens) nobodyWatches(s *share) {
	x.mu.Lock()
	lock, typed := s.relock, s.typedAt
	s.relock, s.typedAt = false, time.Time{}
	if left := time.Until(typed.Add(unlockTime)); !lock && left > 0 && !x.closed {
		x.work.Go(func() { x.lockOnceUnlocked(left) })
	}
	x.mu.Unlock()
	if lock {
		x.lockAgain()
	}
	x.keepAwake()
}

func (x *screens) lockAgain() {
	result := "ok"
	if err := x.system.Lock(); err != nil {
		result = "failed"
		log.Printf("cannot lock the screen again: %v", err)
	}
	x.log(x.here("screen-lock", result))
}

// lockOnceUnlocked locks the screen again if a password that was typed just before the last device has left
// still unlocks it.
func (x *screens) lockOnceUnlocked(within time.Duration) {
	late := time.NewTimer(within)
	defer late.Stop()
	unlocked := make(chan struct{}, 1)
	unwatch := x.system.WatchLock(func(locked bool) {
		if !locked {
			select {
			case unlocked <- struct{}{}:
			default:
			}
		}
	})
	defer unwatch()
	if x.system.Status(x.ctx).Locked {
		select {
		case <-unlocked:
		case <-late.C:
			return
		case <-x.ctx.Done():
			return
		}
	}
	x.mu.Lock()
	again := x.share != nil && x.share.ownersWatch()
	if again {
		x.share.relock = true // once they have left too
	}
	x.mu.Unlock()
	if !again && x.ctx.Err() == nil {
		x.lockAgain()
	}
}

// keepAwake keeps the screen from locking itself while someone watches.
func (x *screens) keepAwake() {
	x.awake.Lock()
	defer x.awake.Unlock()
	x.mu.Lock()
	want := x.share != nil && x.share.ownersWatch()
	x.mu.Unlock()
	switch {
	case want && x.release == nil:
		release, err := x.system.KeepAwake()
		if err != nil {
			log.Printf("the screen may lock itself while it is watched: %v", err)
			return
		}
		x.release = release
	case !want && x.release != nil:
		x.release()
		x.release = nil
	}
}

// join adds a device to those who watch.
func (x *screens) join(c screenUser) (api.ScreenState, error) {
	v := &screenViewer{conn: c, entry: c.event("screen-watch", "ok"), since: time.Now(), wake: sync.NewCond(&x.mu), wait: true, tellPointers: true}
	starts := mayStart(c)
	x.mu.Lock()
	s := x.share
	if s == nil || c.line().ctx.Err() != nil {
		x.mu.Unlock()
		if s != nil {
			x.endIfUnused(s)
		}
		return api.ScreenState{}, errScreenNotOpen
	}
	if !starts && !s.byHost {
		x.mu.Unlock()
		return api.ScreenState{}, errScreenNotShared
	}
	var before *screenViewer
	others, guests := 0, 0
	for _, o := range s.viewers {
		switch {
		case o.conn.userID() == c.userID():
			before = o
		case isGuest(o):
			guests++
			others++
		default:
			others++
		}
	}
	if before != nil && before.conn == c {
		state := x.stateLocked(s, before)
		x.mu.Unlock()
		return state, nil
	}
	if others >= maxScreenViewers || c.guest() != nil && guests >= maxScreenGuests {
		x.mu.Unlock()
		x.endIfUnused(s)
		return api.ScreenState{}, errScreenFull
	}
	s.viewers = append(s.viewers, v)
	if s.began { // otherwise the first picture is one that needs no other one
		v.asked = v.since
		s.capture.Refresh()
	}
	s.paceLocked(v.since)
	x.stateChangedLocked()
	v.tellState = false // it is in the answer
	state := x.stateLocked(s, v)
	x.mu.Unlock()
	if before != nil {
		// The same device has connected again, for example after another network.
		x.remove(before)
		before.conn.close()
	}
	x.log(v.entry)
	if g := c.guest(); g != nil && before == nil && x.server.cfg.Sharing.OnScreen != nil {
		x.server.cfg.Sharing.OnScreen(g.state())
	}
	x.server.work.Go(func() { x.feed(v) })
	x.keepAwake()
	x.server.cfg.OnChange()
	return state, nil
}

// leave removes a connection from those who watch.
func (x *screens) leave(c screenUser) {
	if x == nil {
		return
	}
	x.mu.Lock()
	var v *screenViewer
	if x.share != nil {
		if i := slices.IndexFunc(x.share.viewers, func(o *screenViewer) bool { return o.conn == c }); i >= 0 {
			v = x.share.viewers[i]
		}
	}
	x.mu.Unlock()
	if v != nil {
		x.remove(v)
	}
}

func (x *screens) remove(v *screenViewer) {
	x.input.Lock()
	x.mu.Lock()
	s := x.share
	v.gone = true
	v.wake.Signal()
	i := -1
	if s != nil {
		i = slices.Index(s.viewers, v)
	}
	if i < 0 {
		x.mu.Unlock()
		x.input.Unlock()
		return
	}
	s.viewers = slices.Delete(slices.Clone(s.viewers), i, i+1)
	s.paceLocked(time.Now())
	held := s.holder == v
	if held {
		s.holder = nil
		s.endClipLocked()
	}
	x.stateChangedLocked()
	// A guest who stays does not keep the screen awake, or unlocked after a device of the owner has done that.
	last := len(s.viewers) == 0 || !isGuest(v) && !s.ownersWatch()
	x.mu.Unlock()
	if held {
		s.letGo()
	}
	x.input.Unlock()
	x.left(v)
	if last {
		x.nobodyWatches(s)
		x.endIfUnused(s)
	}
	x.server.cfg.OnChange()
}

// endIfUnused ends a share that nobody watches, unless the user of this computer has started it.
func (x *screens) endIfUnused(s *share) {
	x.mu.Lock()
	unused := x.share == s && len(s.viewers) == 0 && !s.byHost
	x.mu.Unlock()
	if unused {
		x.end(s, "ok: nobody watches", nil)
	}
}

// feed sends pictures and events to a device until it leaves or sharing ends.
func (x *screens) feed(v *screenViewer) {
	c := v.conn.line()
	event := func(name string, data any) bool {
		m := api.Message{Event: name, Data: marshal(data)}
		return c.send(c.first, func(w *wire.Writer) error { return w.JSON(m) })
	}
	for ok := true; ok; {
		x.mu.Lock()
		for !v.gone && v.ended == nil && !v.tellState && !v.tellClip && !v.tellPointers && len(v.queue) == 0 {
			v.wake.Wait()
		}
		s := x.share
		switch {
		case v.gone:
			x.mu.Unlock()
			return
		case v.ended != nil:
			reason := v.ended
			x.mu.Unlock()
			event(api.ScreenEnded, reason)
			return
		case v.tellState:
			v.tellState = false
			state := x.stateLocked(s, v)
			x.mu.Unlock()
			ok = event(api.ScreenChanged, state)
		case v.tellClip:
			v.tellClip = false
			held := s.clip
			if held == nil || held.viewer != v {
				x.mu.Unlock()
				continue
			}
			news := held.copiedNews()
			x.mu.Unlock()
			ok = event(api.ScreenClipCopied, news)
		case v.tellPointers:
			v.tellPointers = false
			list := api.ScreenPointerList{Pointers: []api.ScreenPointerOf{}}
			for _, o := range s.viewers {
				if o != v && o.pointer != nil {
					list.Pointers = append(list.Pointers, api.ScreenPointerOf{ID: x.shownAs(v, o).ID, X: o.pointer.X, Y: o.pointer.Y})
				}
			}
			x.mu.Unlock()
			ok = event(api.ScreenPointers, list)
		default:
			p := v.queue[0].Picture
			v.queue = v.queue[1:]
			v.queued -= len(p.Data)
			x.mu.Unlock()
			if !v.conn.may(api.ScreenOpen) {
				v.conn.close()
				return
			}
			ok = x.sendPicture(v, p)
		}
	}
}

// sendPicture sends a picture in parts, and waits while too much is on its way. It returns false if the
// connection has ended.
func (x *screens) sendPicture(v *screenViewer, p screen.Picture) bool {
	c, on := v.conn.line(), v.conn.window()
	if len(p.Data) == 0 || len(p.Data) > wire.MaxPicture {
		return true
	}
	size := func(n int) uint16 { return uint16(max(0, min(n, math.MaxUint16))) }
	for at := 0; at < len(p.Data); {
		part := p.Data[at:min(len(p.Data), at+wire.MaxScreenData)]
		x.mu.Lock()
		for !on.HasRoom(len(part)) && !v.gone && v.ended == nil {
			v.wake.Wait()
		}
		if v.gone || v.ended != nil {
			x.mu.Unlock()
			return true // what was sent of the picture is dropped by the client
		}
		on.Sent(len(part), time.Now())
		x.mu.Unlock()
		f := wire.ScreenPart{First: at == 0, Last: at+len(part) == len(p.Data), Key: p.Key, Width: size(p.ShownWidth), Height: size(p.ShownHeight), Data: part}
		if !c.send(c.later, func(w *wire.Writer) error { return w.Screen(f) }) {
			return false
		}
		at += len(part)
	}
	return true
}

// arrived takes what a device says about the bytes that it has got. It reports false if that is wrong.
func (x *screens) arrived(c screenUser, n int) bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	now := time.Now()
	if !c.window().Arrived(n, now) {
		return false
	}
	if x.share != nil {
		x.share.paceLocked(now)
		for _, v := range x.share.viewers {
			if v.conn == c {
				v.wake.Signal()
			}
		}
	}
	return true
}

// stateChangedLocked has everyone told who watches and who has control.
func (x *screens) stateChangedLocked() {
	for _, v := range x.share.viewers {
		v.tellState, v.tellPointers = true, true
		v.wake.Signal()
	}
}

func (x *screens) stateLocked(s *share, you *screenViewer) api.ScreenState {
	c := you.conn
	out := api.ScreenState{Kind: string(s.capture.Kind()), Locked: s.locked, Viewers: []api.ScreenViewer{}, Clipboard: x.clipboardLocked(s),
		CanControl: s.capture.CanControl() && c.may(api.ScreenControl)}
	if isGuest(you) {
		out.Clipboard = ""
	}
	if s.holder != nil {
		out.Holder = x.shownAs(you, s.holder).ID
	}
	for _, v := range s.viewers {
		if v.conn.userID() == c.userID() && v != you {
			continue // an old connection of the same device, which is about to end
		}
		out.Viewers = append(out.Viewers, x.shownAs(you, v))
	}
	return out
}

// viewerLocked returns the one of a connection.
func (x *screens) viewerLocked(c screenUser) (*share, *screenViewer) {
	if x.share != nil {
		for _, v := range x.share.viewers {
			if v.conn == c && !v.gone {
				return x.share, v
			}
		}
	}
	return nil, nil
}

func (x *screens) point(c screenUser, a api.ScreenPointerArgs) {
	x.mu.Lock()
	defer x.mu.Unlock()
	s, v := x.viewerLocked(c)
	if v == nil {
		return
	}
	if a.Away {
		if v.pointer == nil {
			return
		}
		v.pointer = nil
	} else {
		v.pointer = &api.ScreenPointerArgs{X: part(a.X), Y: part(a.Y)}
	}
	for _, o := range s.viewers {
		if o != v {
			o.tellPointers = true
			o.wake.Signal()
		}
	}
}

// part keeps a place within what is shown.
func part(v float64) float64 { return max(0, min(1, v)) }

// control gives a device control, or takes it back.
func (x *screens) control(c screenUser, take bool) error {
	if take && !x.server.spendBudget(api.ScreenControl, c.userID()) {
		return errScreenOften
	}
	x.input.Lock()
	defer x.input.Unlock()
	x.mu.Lock()
	s, v := x.viewerLocked(c)
	switch {
	case v == nil:
		x.mu.Unlock()
		return errScreenNotOpen
	case take && !s.capture.CanControl():
		x.mu.Unlock()
		return errScreenNoInput
	case take == (s.holder == v):
		x.mu.Unlock()
		return nil
	case take && isGuest(v) && s.locked:
		x.mu.Unlock()
		return errScreenGuestLock
	case take && isGuest(v) && s.holder != nil:
		x.mu.Unlock()
		return errScreenHeld
	case !take && s.holder != v:
		x.mu.Unlock()
		return nil
	}
	e := v.entry
	e.Event, e.Result = "screen-control", "ok: given up"
	before := s.holder
	s.holder = nil
	s.endClipLocked()
	if take {
		e.Result = "ok: taken"
		if before != nil {
			e.Other = viewerName(before.entry)
		}
		s.holder = v
		x.startClipLocked(s)
	}
	x.stateChangedLocked()
	x.mu.Unlock()
	if before != nil {
		s.letGo()
	}
	x.log(e)
	x.server.cfg.OnChange()
	return nil
}

// loseControl takes control from a device, or from any if c is nil. If the screen was unlocked from there,
// it is still locked again at the end: whoever asked for this may not be at this computer.
func (x *screens) loseControl(c screenUser, e access.Event) {
	x.input.Lock()
	defer x.input.Unlock()
	x.mu.Lock()
	s := x.share
	if s == nil || s.holder == nil || c != nil && s.holder.conn != c {
		x.mu.Unlock()
		return
	}
	e.Other = viewerName(s.holder.entry)
	s.holder = nil
	s.endClipLocked()
	x.stateChangedLocked()
	x.mu.Unlock()
	s.letGo()
	x.log(e)
	x.server.cfg.OnChange()
}

// tooLate is called when something that a device has done with the mouse and keyboard arrives so late that
// it is refused. That may have been letting go of a key.
func (x *screens) tooLate(c screenUser) {
	if x != nil {
		x.loseControl(c, x.here("screen-control", "ok: the input arrived too late"))
	}
}

// silent is called when nothing arrives from a device anymore. A key that it has pressed must not stay
// down until the connection ends.
func (x *screens) silent(c screenUser) {
	if x != nil && c.isSilent() {
		x.loseControl(c, x.here("screen-control", "ok: the device was silent"))
	}
}

// typed passes on what a device does with the mouse and keyboard, if it has control.
func (x *screens) typed(c screenUser, list []api.ScreenInputOne) error {
	x.input.Lock()
	defer x.input.Unlock()
	x.mu.Lock()
	s, v := x.viewerLocked(c)
	holds := v != nil && s.holder == v && !(isGuest(v) && s.locked)
	dead := holds && !s.capture.CanControl()
	switch {
	case dead:
		s.holder = nil
		s.endClipLocked()
		x.stateChangedLocked()
	case holds && s.locked && slices.ContainsFunc(list, func(i api.ScreenInputOne) bool { return i.Kind == "key" || i.Kind == "button" }):
		s.typedAt = time.Now()
	}
	x.mu.Unlock()
	if !holds {
		return errScreenNoControl
	}
	if dead {
		s.letGo()
		e := x.here("screen-control", "ok: the desktop does not take input anymore")
		e.Other = viewerName(v.entry)
		x.log(e)
		x.server.cfg.OnChange()
		return errScreenNoInput
	}
	to := s.capture
	for _, i := range list {
		switch i.Kind {
		case "move":
			to.Move(part(i.X), part(i.Y))
		case "button":
			if i.Button >= int(screen.Left) && i.Button <= int(screen.Forward) {
				to.Button(screen.Button(i.Button), i.Down)
			}
		case "wheel":
			to.Wheel(max(-10, min(10, i.X)), max(-10, min(10, i.Y)))
		case "key":
			to.Key(i.Key, i.Down)
		case "release":
			to.Release()
		}
	}
	return nil
}

func (x *screens) lockChanged(s *share, locked bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	before := s.locked
	s.heard, s.locked = true, locked
	// Without viewers, nobodyWatches takes care of it.
	if x.share != s || before == locked || len(s.viewers) == 0 {
		return
	}
	s.relock = !locked && s.fromDevice()
	if locked && !x.closed {
		x.work.Go(func() { x.guestLocked(s) })
	}
	s.typedAt = time.Time{}
	x.stateChangedLocked()
}

// ask runs a dialog of the system, one at a time.
func (x *screens) ask(ctx context.Context, dialog func(context.Context) error) error {
	x.mu.Lock()
	if x.asking || x.closed {
		x.mu.Unlock()
		return errScreenAsking
	}
	x.asking = true
	x.mu.Unlock()
	defer func() {
		x.mu.Lock()
		x.asking = false
		x.mu.Unlock()
	}()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(x.ctx, cancel)()
	return dialog(ctx)
}

// setUp lets the user of this computer choose the screen that devices can open from then on. control
// reports whether they can use the mouse and keyboard there.
func (x *screens) setUp(ctx context.Context) (control bool, err error) {
	err = x.ask(ctx, func(ctx context.Context) (err error) {
		control, err = x.system.SetUp(ctx)
		return err
	})
	if err != nil {
		return false, err
	}
	if err := x.server.cfg.Access.SetScreenStopped(false); err != nil {
		return control, err
	}
	x.log(x.here("screen-set-up", "ok"))
	x.server.cfg.OnChange()
	return control, nil
}

// start shares what the user of this computer chooses now, until they stop it. Devices that watch already
// go on with it.
func (x *screens) start(ctx context.Context, kind screen.Kind) error {
	var capture screen.Capture
	err := x.ask(ctx, func(ctx context.Context) (err error) {
		capture, err = x.system.Open(ctx, kind, true)
		return err
	})
	if err != nil {
		return err
	}
	if !x.begin(capture, true, nil, x.here("screen-start", "ok: "+string(kind))) {
		capture.Close()
		return errOff
	}
	return nil
}

// stop ends sharing. Devices cannot open the screen again until the user allows it.
func (x *screens) stop() error {
	// It ends before it is saved, because the disk may be slow.
	x.server.cfg.Access.HoldScreen()
	x.end(nil, "ok: stopped here", errScreenStopped)
	err := x.server.cfg.Access.SetScreenStopped(true)
	x.server.cfg.OnChange()
	return err
}

// ScreenSharing is what the app window shows about the screen.
type ScreenSharing struct {
	Kind   string    `json:"kind"`
	Since  time.Time `json:"since"`
	ByHost bool      `json:"byHost"`
	Locked bool      `json:"locked"`
	// Holder is the ID of the device that has control, or empty.
	Holder  string          `json:"holder"`
	Viewers []ScreenWatcher `json:"viewers"`
}

// ScreenWatcher is a device that watches the screen.
type ScreenWatcher struct {
	DeviceID string    `json:"deviceId"`
	Name     string    `json:"name"`
	Since    time.Time `json:"since"`
	// Guest means that it is a member of an organization, and not a device of the user.
	Guest bool `json:"guest"`
}

// sharing returns nil while nothing is shared.
func (x *screens) sharing() *ScreenSharing {
	if x == nil {
		return nil
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	s := x.share
	if s == nil {
		return nil
	}
	out := &ScreenSharing{Kind: string(s.capture.Kind()), Since: s.since, ByHost: s.byHost, Locked: s.locked, Viewers: []ScreenWatcher{}}
	if s.holder != nil {
		out.Holder = s.holder.conn.userID()
	}
	for _, v := range s.viewers {
		out.Viewers = append(out.Viewers, ScreenWatcher{DeviceID: v.conn.userID(), Name: viewerName(v.entry), Since: v.since, Guest: isGuest(v)})
	}
	return out
}

// The operations of devices.

func (c *conn) screenOpen(struct{}) (any, error) {
	if c.server.screens == nil {
		return nil, errScreenUnsupported
	}
	if c.relay != nil && !c.dug && c.server.relayRefuses(access.Guest{Account: c.relay.Account, Org: c.relay.Org}) {
		return nil, errScreenRelay
	}
	state, err := c.server.screens.open(ownScreen{c})
	if err != nil {
		code := api.Failed
		if e := (*api.Error)(nil); errors.As(err, &e) {
			code = e.Code
		}
		c.logRefused(api.ScreenOpen, code)
		return nil, err
	}
	return state, nil
}

func (c *conn) screenClose(struct{}) (any, error) {
	c.server.screens.leave(ownScreen{c})
	return struct{}{}, nil
}

func (c *conn) screenAck(a api.AckArgs) (any, error) {
	if x := c.server.screens; x == nil || !x.arrived(ownScreen{c}, a.Bytes) {
		c.close()
	}
	return struct{}{}, nil
}

func (c *conn) screenPointer(a api.ScreenPointerArgs) (any, error) {
	if x := c.server.screens; x != nil {
		x.point(ownScreen{c}, a)
	}
	return struct{}{}, nil
}

func (c *conn) screenControl(a api.ScreenControlArgs) (any, error) {
	if c.server.screens == nil {
		return nil, errScreenUnsupported
	}
	return struct{}{}, c.server.screens.control(ownScreen{c}, a.Take)
}

func (c *conn) screenInput(a api.ScreenInputArgs) (any, error) {
	if c.server.screens == nil {
		return nil, errScreenUnsupported
	}
	if len(a.Inputs) > api.MaxScreenInputs {
		c.close() // this is not a client that follows the protocol
		return nil, errScreenNoControl
	}
	return struct{}{}, c.server.screens.typed(ownScreen{c}, a.Inputs)
}
