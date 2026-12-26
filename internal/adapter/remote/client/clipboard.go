package client

// Copying here and pasting on the computer whose screen a window shows, or the other way around, while the
// window has control there. See the operations in package api. Only the kinds of what is copied here are told
// at once. The contents follow when the host asks for them, which a desktop may do by itself.
//
// What was copied last wins, on both computers: what the host has copied before it knew about something newer
// from here is ignored, and what comes from there is not announced as copied here.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/wire"
	shared "foxterm/internal/domain/screen"
)

// LocalClipboard is the clipboard of this computer.
type LocalClipboard interface {
	shared.Clipboard
	// Now calls fn once with what is there, as Watch does, unless Offer has put it there.
	Now(fn func(kinds []shared.ClipKind))
}

// clipDesk is the clipboard of this computer for the windows of all computers.
type clipDesk struct {
	board LocalClipboard
	files shared.ClipFileSystem // nil if files cannot be copied

	mu   sync.Mutex
	last *clipSide // whose things are there, if they are not from here
}

func newDesk(board LocalClipboard, files shared.ClipFileSystem) *clipDesk {
	if board == nil {
		return nil
	}
	return &clipDesk{board: board, files: files}
}

func (d *clipDesk) kinds(list []shared.ClipKind) []shared.ClipKind {
	if d.files == nil {
		return slices.DeleteFunc(slices.Clone(list), func(k shared.ClipKind) bool { return k == shared.ClipFiles })
	}
	return list
}

func (d *clipDesk) offer(s *clipSide, kinds []shared.ClipKind, give func(context.Context, shared.ClipKind) ([]byte, error)) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if s.ctx.Err() != nil {
		return s.ctx.Err()
	}
	d.last = s
	return d.board.Offer(kinds, give)
}

// takeBack takes the things of a window out of the clipboard, unless something newer is there.
func (d *clipDesk) takeBack(s *clipSide) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.last == s {
		d.last = nil
		_ = d.board.Offer(nil, nil)
	}
}

const (
	// clipOld is another value of api.ScreenState.Clipboard for the page: the host is too old.
	clipOld = "old"
	// movesEvery is how often the page is told how far files are. What takes less time is not shown.
	movesEvery = 250 * time.Millisecond
)

// askAbove is the size of files above which the user is asked first.
var askAbove = int64(100 << 20)

var (
	errNotWanted = errors.New("The user does not want it.")
	errClipGone  = shared.ErrClipGone
)

// clipSide is a window that has control of a host, and can copy and paste between the two computers. Its
// fields belong to screenViewer.mu.
type clipSide struct {
	v       *screenViewer
	desk    *clipDesk
	link    *link
	ctx     context.Context // ends with the control
	cancel  context.CancelFunc
	unwatch func()

	// offer is the number of what was copied here last, 0 for nothing yet, and kinds what that has.
	offer int
	kinds []shared.ClipKind
	// copied is the number of what was copied on the host last.
	copied int
	files  bool // files of the host are in the clipboard here, and not yet on this computer
}

// clipMove is files on their way.
type clipMove struct {
	id     int
	toHost bool
	count  int
	size   int64
	done   atomic.Int64
	// asks means that the user has to agree first. The answer comes over answer.
	asks bool
	// shown means that the page knows about it.
	shown  bool
	answer chan struct{}
	cancel context.CancelCauseFunc
}

// clipMoveNews is a clipMove for the page.
type clipMoveNews struct {
	ID     int   `json:"id"`
	ToHost bool  `json:"toHost"`
	Count  int   `json:"count"`
	Size   int64 `json:"size"`
	Done   int64 `json:"done"`
	Asks   bool  `json:"asks"`
}

// clipLocked starts or ends copying between the two computers, after what a host has said over l.
func (v *screenViewer) clipLocked(l *link, state *api.ScreenState) {
	may := state != nil && l != nil && v.link == l && l.mux != nil && state.Clipboard == api.ClipOn && !state.Locked &&
		slices.ContainsFunc(state.Viewers, func(o api.ScreenViewer) bool { return o.You && o.ID == state.Holder })
	switch {
	case !may:
		v.endClipLocked()
	case v.clip == nil:
		s := &clipSide{v: v, desk: v.client.cfg.desk, link: l}
		s.ctx, s.cancel = context.WithCancel(v.ctx)
		v.clip = s
		s.unwatch = s.desk.board.Watch(s.hereCopied)
		// What was copied here before the user has taken control is what they are about to paste there.
		go s.desk.board.Now(func(kinds []shared.ClipKind) {
			if len(kinds) > 0 {
				s.hereCopied(kinds)
			}
		})
	}
}

func (v *screenViewer) endClipLocked() {
	s := v.clip
	if s == nil {
		return
	}
	v.clip = nil
	s.cancel()
	s.unwatch()
	if s.files {
		go s.desk.takeBack(s) // nobody could send them anymore
	}
}

// hereCopied tells the host what was copied here, in one order with the keys.
func (s *clipSide) hereCopied(kinds []shared.ClipKind) {
	s.v.mu.Lock()
	defer s.v.mu.Unlock()
	if s.v.clip != s {
		return
	}
	s.v.offers++
	s.offer, s.kinds = s.v.offers, s.desk.kinds(kinds)
	args := api.ScreenClipArgs{Offer: s.offer, Kinds: []string{}}
	for _, k := range s.kinds {
		args.Kinds = append(args.Kinds, string(k))
	}
	s.v.askLocked(api.ScreenClipOffer, args)
}

// has reports whether something that was copied here is still the last one.
func (s *clipSide) has(offer int, kind shared.ClipKind) bool {
	s.v.mu.Lock()
	defer s.v.mu.Unlock()
	return s.v.clip == s && s.offer == offer && slices.Contains(s.kinds, kind)
}

// clipEvent takes what the host says about the clipboard. It must not wait.
func (v *screenViewer) clipEvent(l *link, name string, data []byte) (err error) {
	switch name {
	case api.ScreenClipWindow:
		var a api.PortWindowArgs
		if err = json.Unmarshal(data, &a); err == nil && l.mux != nil {
			err = l.mux.Credit(a.Stream, a.Bytes)
		}
	case api.ScreenClipClose:
		var a api.PortStreamArgs
		if err = json.Unmarshal(data, &a); err == nil && l.mux != nil {
			err = l.mux.Drop(a.Stream)
		}
	case api.ScreenClipWanted:
		var w api.ScreenClipWantedOf
		if err = json.Unmarshal(data, &w); err != nil {
			return err
		}
		v.mu.Lock()
		s := v.clip
		v.mu.Unlock()
		if s == nil || s.link != l {
			go l.tell(api.ScreenClipRefuse, api.ScreenClipAskArgs{Ask: w.Ask})
			return nil
		}
		go s.give(w)
	case api.ScreenClipCopied:
		var c api.ScreenClipCopiedOf
		if err = json.Unmarshal(data, &c); err != nil {
			return err
		}
		v.mu.Lock()
		defer v.mu.Unlock()
		s := v.clip
		if s == nil || s.link != l || c.After < s.offer {
			return nil // what was copied here is newer
		}
		kinds := s.desk.kinds(shared.CleanKinds(c.Kinds))
		if len(kinds) == 0 {
			return nil
		}
		s.copied = c.Offer
		go s.take(c.Offer, kinds)
	}
	return err
}

// open opens a stream for something in a clipboard, and waits until it may begin.
func (s *clipSide) open(args api.ScreenClipOpenArgs) (id uint32, opened api.ScreenClipOpened, err error) {
	l := s.link
	var answer *pending
	id, err = l.mux.Open(func(id uint32) (err error) {
		args.Stream = id
		if answer, err = l.send(api.ScreenClipOpen, args); err != nil {
			l.close(errLost)
		}
		return err
	})
	if err != nil {
		return 0, opened, err
	}
	ctx, cancel := context.WithTimeout(s.ctx, callTimeout)
	defer cancel()
	if err = l.await(ctx, answer, nil, &opened); err != nil {
		if e := (*api.Error)(nil); errors.As(err, &e) {
			_ = l.mux.Drop(id)
		} else {
			l.mux.Reset(id)
		}
	}
	return id, opened, err
}

// give sends the host what a program there wants.
func (s *clipSide) give(w api.ScreenClipWantedOf) {
	kind := shared.ClipKind(w.Kind)
	refuse := func() { s.link.tell(api.ScreenClipRefuse, api.ScreenClipAskArgs{Ask: w.Ask}) }
	if !s.has(w.Offer, kind) {
		refuse()
		return
	}
	data, err := s.desk.board.Read(s.ctx, kind)
	if err == nil && !s.has(w.Offer, kind) {
		err = errClipGone // it may be from something newer
	}
	if err != nil {
		refuse()
		s.failed(kind, true, err)
		return
	}
	args := api.ScreenClipOpenArgs{Ask: w.Ask}
	if kind != shared.ClipFiles {
		if err := s.send(s.ctx, args, bytes.NewReader(data)); err != nil {
			s.failed(kind, true, err)
		}
		return
	}
	pack, err := s.desk.files.Pack(s.ctx, data)
	if err != nil {
		refuse()
		s.failed(kind, true, err)
		return
	}
	args.Count, args.Size = pack.Count, pack.Size
	ctx, m := s.v.move(s.ctx, true, pack.Count, pack.Size)
	defer s.v.moved(m)
	if err = m.wait(ctx); err != nil {
		refuse()
	} else {
		err = s.send(ctx, args, wire.Written(func(w io.Writer) error { return pack.Write(ctx, counting{w, &m.done}) }))
	}
	if err != nil {
		s.failed(kind, true, cmpErr(ctx, err))
		return
	}
	s.skipped(pack.Skipped)
}

// skipped tells the user that not everything was copied.
func (s *clipSide) skipped(n int) {
	switch {
	case n == 1:
		s.v.tell(screenNews{Type: "notice", Message: "A link or special file was not copied."})
	case n > 1:
		s.v.tell(screenNews{Type: "notice", Message: fmt.Sprintf("%d links and special files were not copied.", n)})
	}
}

// cmpErr returns why a context has ended, if that was the reason for err.
func cmpErr(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	return err
}

func (s *clipSide) send(ctx context.Context, args api.ScreenClipOpenArgs, body io.Reader) error {
	id, _, err := s.open(args)
	if err != nil {
		return err
	}
	defer context.AfterFunc(ctx, func() { s.link.mux.Reset(id) })()
	if !wire.GiveAll(s.link.mux, id, body) {
		return wire.ErrBroken
	}
	return nil
}

// take puts what was copied on the host into the clipboard here. Text and pictures are fetched first, so that
// they stay when the connection ends. Files are only fetched once they are pasted.
func (s *clipSide) take(copied int, kinds []shared.ClipKind) {
	contents := map[shared.ClipKind][]byte{}
	give := func(_ context.Context, kind shared.ClipKind) ([]byte, error) { return contents[kind], nil }
	files := kinds[0] == shared.ClipFiles
	if files {
		give = s.filesOf(copied)
	} else {
		var failed error
		for _, kind := range kinds {
			data, err := s.fetch(copied, kind)
			if err != nil {
				failed = err
				continue
			}
			contents[kind] = data
		}
		kinds = slices.DeleteFunc(kinds, func(k shared.ClipKind) bool { return contents[k] == nil })
		if len(kinds) == 0 {
			s.failed(shared.ClipText, false, failed)
			return
		}
	}
	s.v.mu.Lock()
	last := s.v.clip == s && s.copied == copied
	if last {
		s.files = files
	}
	s.v.mu.Unlock()
	if last {
		if err := s.desk.offer(s, kinds, give); err != nil {
			s.failed(kinds[0], false, err)
		}
	}
}

func (s *clipSide) fetch(copied int, kind shared.ClipKind) ([]byte, error) {
	id, _, err := s.open(api.ScreenClipOpenArgs{Offer: copied, Kind: string(kind)})
	if err != nil {
		return nil, err
	}
	defer context.AfterFunc(s.ctx, func() { s.link.mux.Reset(id) })()
	data, err := wire.TakeAll(s.link.mux, id, kind.Max())
	return shared.CleanClip(kind, data), err
}

// filesOf returns what gives a program here the files that were copied on the host. All programs get the same
// ones. If it has failed, the next one tries again.
func (s *clipSide) filesOf(copied int) func(context.Context, shared.ClipKind) ([]byte, error) {
	type load struct {
		done chan struct{}
		data []byte
		err  error
	}
	var mu sync.Mutex
	var last *load
	return func(ctx context.Context, _ shared.ClipKind) ([]byte, error) {
		mu.Lock()
		one := last
		if one == nil {
			one = &load{done: make(chan struct{})}
			last = one
			go func() {
				one.data, one.err = s.fetchFiles(copied)
				if one.err != nil {
					mu.Lock()
					last = nil
					mu.Unlock()
					s.failed(shared.ClipFiles, false, one.err)
				}
				close(one.done)
			}()
		}
		mu.Unlock()
		select {
		case <-one.done:
			return one.data, one.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (s *clipSide) fetchFiles(copied int) ([]byte, error) {
	if s.ctx.Err() != nil {
		return nil, errClipGone
	}
	id, opened, err := s.open(api.ScreenClipOpenArgs{Offer: copied, Kind: string(shared.ClipFiles)})
	if err != nil {
		return nil, err
	}
	ctx, m := s.v.move(s.ctx, false, max(0, opened.Count), max(0, opened.Size))
	defer s.v.moved(m)
	defer context.AfterFunc(ctx, func() { s.link.mux.Reset(id) })()
	if err = s.desk.files.HasSpace(m.size); err == nil {
		err = m.wait(ctx)
	}
	if err != nil {
		s.link.mux.Reset(id)
		return nil, cmpErr(ctx, err)
	}
	data, err := wire.TakeStream(s.link.mux, id, func(r io.Reader) ([]byte, error) {
		return s.desk.files.Unpack(ctx, countingReader{r, &m.done}, m.size)
	})
	if err != nil {
		return nil, cmpErr(ctx, err)
	}
	s.v.mu.Lock()
	if s.copied == copied {
		s.files = false // they are here now, so they can be pasted after control has ended too
	}
	s.v.mu.Unlock()
	s.skipped(opened.Skipped)
	return data, nil
}

// failed tells the user why something could not be copied, unless they know already.
func (s *clipSide) failed(kind shared.ClipKind, toHost bool, err error) {
	var refused *api.Error
	switch {
	case s.ctx.Err() != nil, errors.Is(err, errNotWanted), errors.Is(err, errClipGone), errors.As(err, &refused) && refused.Code == api.ScreenClipGone:
		return
	}
	what, reason := "What was copied", err.Error()
	if kind == shared.ClipFiles {
		what = "The files"
	}
	where := "here"
	if toHost {
		where = "to " + s.v.name()
	}
	if errors.Is(err, shared.ErrClipTooLarge) || errors.Is(err, wire.ErrLoadTooLarge) || refused != nil && refused.Message == shared.ErrClipTooLarge.Error() {
		reason = fmt.Sprintf("Text can have up to %d MB, and a picture up to %d MB.", shared.ClipText.Max()>>20, shared.ClipImage.Max()>>20)
	}
	s.v.tell(screenNews{Type: "notice", Message: fmt.Sprintf("%s could not be copied %s. %s", what, where, reason)})
}

// move shows the user files that are about to be sent. ctx ends when they cancel it.
func (v *screenViewer) move(ctx context.Context, toHost bool, count int, size int64) (context.Context, *clipMove) {
	m := &clipMove{toHost: toHost, count: count, size: size, asks: size > askAbove, answer: make(chan struct{})}
	ctx, m.cancel = context.WithCancelCause(ctx)
	v.mu.Lock()
	defer v.mu.Unlock()
	v.lastMove++
	m.id = v.lastMove
	v.moves = append(v.moves, m)
	if m.asks {
		m.shown = true
		v.tellMovesLocked()
	}
	if len(v.moves) == 1 {
		go v.followMoves()
	}
	return ctx, m
}

// wait waits until the user agrees, if they have to.
func (m *clipMove) wait(ctx context.Context) error {
	if m.size > askAbove {
		select {
		case <-m.answer:
		case <-ctx.Done():
		}
	}
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	return nil
}

func (v *screenViewer) moved(m *clipMove) {
	m.cancel(nil)
	v.mu.Lock()
	defer v.mu.Unlock()
	v.moves = slices.DeleteFunc(v.moves, func(o *clipMove) bool { return o == m })
	if m.shown {
		v.tellMovesLocked()
	}
}

func (v *screenViewer) followMoves() {
	tick := time.NewTicker(movesEvery)
	defer tick.Stop()
	for range tick.C {
		v.mu.Lock()
		if len(v.moves) == 0 {
			v.mu.Unlock()
			return
		}
		for _, m := range v.moves {
			m.shown = true
		}
		v.tellMovesLocked()
		v.mu.Unlock()
	}
}

func (v *screenViewer) tellMovesLocked() {
	n := screenNews{Type: "moves", Moves: []clipMoveNews{}}
	for _, m := range v.moves {
		if m.shown {
			n.Moves = append(n.Moves, clipMoveNews{ID: m.id, ToHost: m.toHost, Count: m.count, Size: m.size, Done: min(m.done.Load(), m.size), Asks: m.asks})
		}
	}
	v.tellLocked(n)
}

// answerMoveLocked takes what the user says about files: that they may go on, or not.
func (v *screenViewer) answerMoveLocked(id int, yes bool) {
	for _, m := range v.moves {
		switch {
		case m.id != id:
		case !yes:
			m.cancel(errNotWanted)
		case m.asks:
			m.asks = false
			close(m.answer)
			v.tellMovesLocked()
		}
	}
}

// counting counts what is written.
type counting struct {
	io.Writer
	n *atomic.Int64
}

func (c counting) Write(b []byte) (int, error) {
	n, err := c.Writer.Write(b)
	c.n.Add(int64(n))
	return n, err
}

type countingReader struct {
	io.Reader
	n *atomic.Int64
}

func (c countingReader) Read(b []byte) (int, error) {
	n, err := c.Reader.Read(b)
	c.n.Add(int64(n))
	return n, err
}
