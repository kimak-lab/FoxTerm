package host

// Copying on one computer and pasting on the other, for the device that has control of the screen. Each side
// says at once what kinds of things were copied, and sends them when somebody pastes them. So the clipboard
// of the desktop here only has a promise of what is on the device.
//
// What the device offers is taken in one order with its keys, so a paste never gets what was there before.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"slices"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/wire"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/screen"
)

const (
	// clipAnswer is how long the device may take until it begins to send, or refuses. clipFilesAnswer is the
	// same for files, where its user may be asked first.
	clipAnswer      = 15 * time.Second
	clipFilesAnswer = 5 * time.Minute
	// maxClips is how many things can be on their way from here to a device at the same time.
	maxClips = 4
)

var (
	errClipGone    = &api.Error{Code: api.ScreenClipGone, Message: screen.ErrClipGone.Error()}
	errClipBusy    = &api.Error{Code: api.Busy, Message: "Too much is being copied at the same time."}
	errClipRefused = errors.New("the device does not send it")
	errClipBroken  = errors.New("it did not arrive whole")
)

// clip is what was copied while one device has control. A device that takes control gets a new one. Its fields
// belong to screens.mu.
type clip struct {
	viewer *screenViewer
	on     *conn           // of viewer
	ctx    context.Context // ends when the device loses control, and everything on its way with it
	cancel context.CancelFunc

	// offer is what the device has copied last.
	offer clipOffer
	// copied counts what was copied here, and kinds has the last one of it.
	copied int
	kinds  []screen.ClipKind

	// wants are the requests to the device that it has not answered.
	wants map[uint64]clipWant
	asked uint64
	// sending has a place for each thing on its way to the device.
	sending chan struct{}
}

type clipOffer struct {
	number int
	kinds  []screen.ClipKind
	// got has what was asked for, because programs ask more than once.
	got map[screen.ClipKind]*clipLoad
}

// clipLoad is something from the device. done is closed once data or err is set.
type clipLoad struct {
	done chan struct{}
	data []byte
	err  error
}

type clipWant struct {
	kind   screen.ClipKind
	stream chan clipStream // for one
}

// clipStream is a stream that the device has opened. The request is not answered yet.
type clipStream struct {
	request uint64
	args    api.ScreenClipOpenArgs
}

// clipboardLocked says whether the holder of a share can copy and paste, see api.ScreenState.
func (x *screens) clipboardLocked(s *share) string {
	switch {
	case s.capture.Kind() != screen.Monitor:
		return ""
	case !x.server.cfg.Access.ScreenClipboard():
		return api.ClipOff
	case s.capture.Clipboard() == nil:
		return api.ClipNotAllowed
	}
	return api.ClipOn
}

// startClipLocked is called when a device gets control.
func (x *screens) startClipLocked(s *share) {
	if s.holder == nil || s.holder.conn.clips() == nil || x.clipboardLocked(s) != api.ClipOn {
		return
	}
	c := &clip{viewer: s.holder, on: s.holder.conn.clips(), wants: map[uint64]clipWant{}, sending: make(chan struct{}, maxClips)}
	c.ctx, c.cancel = context.WithCancel(c.on.ctx)
	s.clip = c
}

// endClipLocked is called when a device loses control. letGo has to follow.
func (s *share) endClipLocked() {
	if s.clip != nil {
		s.clip.cancel()
		s.clip = nil
	}
}

// letGo releases what a device has pressed, and takes its things out of the clipboard. The caller holds
// screens.input.
func (s *share) letGo() {
	s.capture.Release()
	if b := s.capture.Clipboard(); b != nil {
		if err := b.Offer(nil, nil); err != nil {
			log.Printf("cannot empty the clipboard: %v", err)
		}
	}
}

// hereCopied is told what a program here has copied.
func (x *screens) hereCopied(s *share, kinds []screen.ClipKind) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.share != s || s.clip == nil || s.locked {
		return
	}
	s.clip.copied++
	s.clip.kinds = x.clipKinds(kinds)
	if len(s.clip.kinds) > 0 {
		s.clip.viewer.tellClip = true
		s.clip.viewer.wake.Signal()
	}
}

// clipKinds leaves out what cannot be sent.
func (x *screens) clipKinds(kinds []screen.ClipKind) []screen.ClipKind {
	if x.server.cfg.ClipFiles == nil {
		return slices.DeleteFunc(slices.Clone(kinds), func(k screen.ClipKind) bool { return k == screen.ClipFiles })
	}
	return kinds
}

func (c *clip) copiedNews() api.ScreenClipCopiedOf {
	out := api.ScreenClipCopiedOf{After: c.offer.number}
	out.Offer, out.Kinds = c.copied, []string{}
	for _, k := range c.kinds {
		out.Kinds = append(out.Kinds, string(k))
	}
	return out
}

// clipOffered puts what a device has copied into the clipboard here, before anything that it types next.
func (x *screens) clipOffered(c *conn, a api.ScreenClipArgs) {
	x.input.Lock()
	defer x.input.Unlock()
	x.mu.Lock()
	s, v := x.viewerLocked(ownScreen{c})
	if v == nil || s.holder != v || s.clip == nil || s.locked || a.Offer <= s.clip.offer.number {
		x.mu.Unlock()
		return
	}
	// What programs already wait for still comes.
	s.clip.offer = clipOffer{number: a.Offer, kinds: x.clipKinds(screen.CleanKinds(a.Kinds)), got: map[screen.ClipKind]*clipLoad{}}
	x.mu.Unlock()
	x.offerHere(s)
}

// offerHere puts the last offer of the device into the clipboard of a share. The caller holds input.
//
// If the device has copied something that it does not give away, what it had before stays there, but cannot be
// pasted. Taking it out would let the desktop bring back what it has kept of it, as something new.
func (x *screens) offerHere(s *share) {
	x.mu.Lock()
	c := s.clip
	if c == nil || len(c.offer.kinds) == 0 {
		x.mu.Unlock()
		return
	}
	offer := c.offer
	x.mu.Unlock()
	err := s.capture.Clipboard().Offer(offer.kinds, func(ctx context.Context, kind screen.ClipKind) ([]byte, error) {
		return x.fromDevice(ctx, c, offer, kind)
	})
	if err != nil {
		log.Printf("cannot change the clipboard: %v", err)
	}
}

// fromDevice returns what a device has offered. ctx belongs to the program that wants it, and not to the
// transfer: another one may want the same.
func (x *screens) fromDevice(ctx context.Context, c *clip, offer clipOffer, kind screen.ClipKind) ([]byte, error) {
	x.mu.Lock()
	if c.offer.number != offer.number || !slices.Contains(offer.kinds, kind) || c.ctx.Err() != nil {
		x.mu.Unlock()
		return nil, screen.ErrClipGone
	}
	load := offer.got[kind]
	if load == nil {
		load = &clipLoad{done: make(chan struct{})}
		offer.got[kind] = load
		x.work.Go(func() {
			data, err := x.load(c, offer.number, kind)
			x.mu.Lock()
			if load.data, load.err = data, err; err != nil && offer.got[kind] == load {
				delete(offer.got, kind) // so that the user can try again
			}
			x.mu.Unlock()
			close(load.done)
		})
	}
	x.mu.Unlock()
	select {
	case <-load.done:
		return load.data, load.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// load asks a device for something, and waits until all of it is here.
func (x *screens) load(c *clip, offer int, kind screen.ClipKind) (data []byte, err error) {
	want := clipWant{kind: kind, stream: make(chan clipStream, 1)}
	x.mu.Lock()
	c.asked++
	ask := c.asked
	c.wants[ask] = want
	x.mu.Unlock()
	defer func() {
		x.mu.Lock()
		delete(c.wants, ask)
		x.mu.Unlock()
		select {
		case s, ok := <-want.stream: // it came too late
			if ok {
				c.on.refuseClip(s, errClipGone)
			}
		default:
		}
	}()
	to := c.on
	to.message(api.ScreenClipWanted, api.ScreenClipWantedOf{Ask: ask, Offer: offer, Kind: string(kind)})
	limit := clipAnswer
	if kind == screen.ClipFiles {
		limit = clipFilesAnswer
	}
	late := time.NewTimer(limit)
	defer late.Stop()
	select {
	case s, ok := <-want.stream:
		if !ok {
			return nil, errClipRefused
		}
		data, err = x.receiveClip(c, kind, s)
	case <-late.C:
		return nil, errClipRefused
	case <-c.ctx.Done():
		return nil, screen.ErrClipGone
	}
	x.logClip(c, "from the device", kind, len(data), err)
	return data, err
}

func (x *screens) receiveClip(c *clip, kind screen.ClipKind, s clipStream) ([]byte, error) {
	on := c.on
	if kind == screen.ClipFiles {
		return x.receiveFiles(c, s)
	}
	defer context.AfterFunc(c.ctx, func() { on.mux.Reset(s.args.Stream) })()
	on.answer(s.request, struct{}{}, nil)
	data, err := wire.TakeAll(on.mux, s.args.Stream, kind.Max())
	return screen.CleanClip(kind, data), err
}

func (x *screens) receiveFiles(c *clip, s clipStream) ([]byte, error) {
	on, files := c.on, x.server.cfg.ClipFiles
	if err := files.HasSpace(s.args.Size); err != nil {
		on.refuseClip(s, err)
		return nil, err
	}
	ctx, cancel := context.WithCancel(c.ctx)
	defer cancel()
	defer context.AfterFunc(ctx, func() { on.mux.Reset(s.args.Stream) })()
	on.answer(s.request, struct{}{}, nil)
	return wire.TakeStream(on.mux, s.args.Stream, func(r io.Reader) ([]byte, error) { return files.Unpack(ctx, r, s.args.Size) })
}

// logClip writes what was sent, without what it is or the names of files.
func (x *screens) logClip(c *clip, way string, kind screen.ClipKind, size int, err error) {
	e := c.viewer.entry
	e.Event, e.Result = "screen-clipboard", fmt.Sprintf("ok: %s %s, %d bytes", kind, way, size)
	if kind == screen.ClipFiles {
		e.Result = fmt.Sprintf("ok: %s %s", kind, way)
	}
	if err != nil {
		e.Result = fmt.Sprintf("failed: %s %s", kind, way)
	}
	x.log(e)
}

// refuseClip answers a request for a stream, and ends the stream.
func (c *conn) refuseClip(s clipStream, err error) {
	_ = c.mux.Drop(s.args.Stream)
	c.answer(s.request, nil, err)
}

// clipOpen takes a stream that the device has opened, in one of the two directions.
func (x *screens) clipOpen(c *conn, s clipStream) {
	x.mu.Lock()
	share, v := x.viewerLocked(ownScreen{c})
	if v == nil || share.clip == nil || share.clip.viewer != v || share.locked {
		x.mu.Unlock()
		c.refuseClip(s, errClipGone)
		return
	}
	held := share.clip
	if s.args.Ask != 0 {
		want, ok := held.wants[s.args.Ask]
		delete(held.wants, s.args.Ask)
		if ok {
			want.stream <- s // it has room, and is used once
		}
		x.mu.Unlock()
		if !ok {
			c.refuseClip(s, errClipGone)
		}
		return
	}
	kind := screen.ClipKind(s.args.Kind)
	current := s.args.Offer == held.copied && slices.Contains(held.kinds, kind)
	x.mu.Unlock()
	if !current {
		c.refuseClip(s, errClipGone)
		return
	}
	select {
	case held.sending <- struct{}{}:
	default:
		c.refuseClip(s, errClipBusy)
		return
	}
	c.server.work.Go(func() {
		defer func() { <-held.sending }()
		size, err := x.sendClip(held, share.capture.Clipboard(), kind, s)
		if held.ctx.Err() == nil || err == nil {
			x.logClip(held, "to the device", kind, size, err)
		}
	})
}

// sendClip sends what the clipboard here has to the device.
func (x *screens) sendClip(c *clip, from screen.Clipboard, kind screen.ClipKind, s clipStream) (int, error) {
	on := c.on
	ctx, cancel := context.WithCancel(c.ctx)
	defer cancel()
	data, err := from.Read(ctx, kind)
	var pack screen.ClipPack
	if err == nil && kind == screen.ClipFiles {
		pack, err = x.server.cfg.ClipFiles.Pack(ctx, data)
	}
	if err != nil {
		on.refuseClip(s, err)
		return 0, err
	}
	var body io.Reader = bytes.NewReader(data)
	if kind == screen.ClipFiles {
		body = wire.Written(func(w io.Writer) error { return pack.Write(ctx, w) })
	}
	defer context.AfterFunc(ctx, func() { on.mux.Reset(s.args.Stream) })()
	on.answer(s.request, api.ScreenClipOpened{Count: pack.Count, Size: pack.Size, Skipped: pack.Skipped}, nil)
	if !wire.GiveAll(on.mux, s.args.Stream, body) {
		return 0, errClipBroken
	}
	return len(data), nil
}

// clipRefused is called when the device does not send what was asked for.
func (x *screens) clipRefused(c *conn, ask uint64) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if s, v := x.viewerLocked(ownScreen{c}); v != nil && s.clip != nil && s.clip.viewer == v {
		if want, ok := s.clip.wants[ask]; ok {
			delete(s.clip.wants, ask)
			close(want.stream)
		}
	}
}

// setClipboard lets whoever has control copy and paste between the two computers, or ends that at once.
func (x *screens) setClipboard(on bool) error {
	if err := x.server.cfg.Access.SetScreenClipboard(on); err != nil {
		return err
	}
	x.input.Lock()
	x.mu.Lock()
	s := x.share
	if s != nil {
		s.endClipLocked()
		x.startClipLocked(s)
		x.stateChangedLocked()
	}
	x.mu.Unlock()
	if s != nil {
		if b := s.capture.Clipboard(); b != nil {
			_ = b.Offer(nil, nil)
		}
	}
	x.input.Unlock()
	result := "ok: turned off"
	if on {
		result = "ok: turned on"
	}
	x.log(access.Event{Event: "screen-clipboard", Result: result, Person: string(access.Owner)})
	x.server.cfg.OnChange()
	return nil
}

// The operations of devices.

func (c *conn) clipOffer(a api.ScreenClipArgs) (any, error) {
	if x := c.server.screens; x != nil {
		x.clipOffered(c, a)
	}
	return struct{}{}, nil
}

func (c *conn) clipOpen(req api.Request) (any, error) {
	var a api.ScreenClipOpenArgs
	if err := wire.Decode(req.Args, &a); err != nil {
		return nil, err
	}
	x := c.server.screens
	if x == nil {
		return nil, errScreenUnsupported
	}
	if c.mux == nil {
		mux := c.newMux(api.ScreenClipWindow, api.ScreenClipClose)
		c.mu.Lock()
		c.mux = mux
		c.mu.Unlock()
		if c.ctx.Err() != nil {
			mux.Close() // close may not have seen it
		}
	}
	// First, so that the number is taken also if the stream is refused.
	if err := c.mux.Accept(a.Stream); err != nil {
		if errors.Is(err, wire.ErrTooManyStreams) {
			return nil, errClipBusy
		}
		c.close() // the client does not follow the protocol
		return nil, err
	}
	x.clipOpen(c, clipStream{request: req.ID, args: a})
	return nil, errAnswerLater
}

func (c *conn) clipRefuse(a api.ScreenClipAskArgs) (any, error) {
	if x := c.server.screens; x != nil {
		x.clipRefused(c, a.Ask)
	}
	return struct{}{}, nil
}
