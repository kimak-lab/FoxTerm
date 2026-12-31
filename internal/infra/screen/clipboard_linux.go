package screen

import (
	"context"
	"errors"
	"io"
	"log"
	"maps"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"

	"foxterm/internal/domain/screen"
)

const clipboardInterface = "org.freedesktop.portal.Clipboard"

const (
	// clipSettle is how long the clipboard has to stay the same before it is looked at. One copy can change it
	// several times, with nothing in it in between.
	clipSettle = 40 * time.Millisecond
	// clipIO is how long a program may take to give or take what it has asked for.
	clipIO = 30 * time.Second
)

// clipboard is the clipboard of the desktop, in a session of the portal.
type clipboard struct {
	portal *portal
	ctx    context.Context // ends with the session
	cancel context.CancelFunc

	// offering is held while the owner of the clipboard is changed from here.
	offering sync.Mutex

	mu    sync.Mutex
	types []string // of another program, nil for none
	// change counts the changes, so that only the last one is told.
	change  int
	mine    bool // it has what Offer has put there
	give    func(context.Context, screen.ClipKind) ([]byte, error)
	watch   map[int]func([]screen.ClipKind)
	watched int // counts Watch
}

// askClipboard asks for the clipboard, which must be done before the session starts. It returns nil if this
// desktop has none for others. Whether the user has allowed it is known after the start.
func (p *portal) askClipboard(ctx context.Context) *clipboard {
	if err := p.conn.AddMatchSignalContext(ctx, dbus.WithMatchObjectPath(portalPath), dbus.WithMatchInterface(clipboardInterface)); err != nil {
		return nil
	}
	if err := p.conn.Object(portalName, portalPath).CallWithContext(ctx, clipboardInterface+".RequestClipboard", 0, p.handle, options{}).Err; err != nil {
		log.Printf("the screen is shared without its clipboard: %v", err)
		return nil
	}
	c := &clipboard{portal: p}
	c.ctx, c.cancel = context.WithCancel(context.Background())
	signals := make(chan *dbus.Signal, 64)
	p.conn.Signal(signals)
	go c.listen(signals)
	return c
}

// listen ends with the connection.
func (c *clipboard) listen(signals <-chan *dbus.Signal) {
	defer c.cancel()
	for sig := range signals {
		if len(sig.Body) < 2 || sig.Body[0] != c.portal.handle {
			continue
		}
		switch sig.Name {
		case clipboardInterface + ".SelectionOwnerChanged":
			if o, ok := sig.Body[1].(options); ok {
				c.changed(o)
			}
		case clipboardInterface + ".SelectionTransfer":
			var session dbus.ObjectPath
			var mime string
			var serial uint32
			if dbus.Store(sig.Body, &session, &mime, &serial) == nil {
				go c.transfer(mime, serial)
			}
		}
	}
}

func (c *clipboard) changed(o options) {
	mine, _ := o["session_is_owner"].Value().(bool)
	types := mimeTypes(o["mime_types"])
	c.mu.Lock()
	defer c.mu.Unlock()
	c.change++
	if c.mine = mine; mine {
		c.types = nil
		return
	}
	c.types = types
	if len(c.watch) > 0 {
		this := c.change
		time.AfterFunc(clipSettle, func() { c.settled(this, types) })
	}
}

// mimeTypes also takes a structure around the list, which some versions of the portal send. There is no list at all
// when the clipboard is empty, and Store panics without a value.
func mimeTypes(v dbus.Variant) []string {
	if v.Value() == nil {
		return nil
	}
	var list []string
	if v.Store(&list) == nil {
		return list
	}
	var in struct{ List []string }
	_ = v.Store(&in)
	return in.List
}

// settled tells what another program has copied, if nothing has changed since.
func (c *clipboard) settled(change int, types []string) {
	c.mu.Lock()
	current := c.change == change
	c.mu.Unlock()
	if !current || len(types) == 0 {
		return
	}
	kinds := screen.KindsOf(types, func() bool {
		list, err := c.Read(c.ctx, screen.ClipFiles)
		return err == nil && screen.HasFiles(list)
	})
	c.mu.Lock()
	current = c.change == change
	watch := slices.Collect(maps.Values(c.watch))
	c.mu.Unlock()
	if current {
		for _, fn := range watch {
			fn(kinds)
		}
	}
}

func (c *clipboard) Watch(fn func([]screen.ClipKind)) (stop func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.watch == nil {
		c.watch = map[int]func([]screen.ClipKind){}
	}
	id := c.watched
	c.watched++
	c.watch[id] = fn
	return func() { c.mu.Lock(); delete(c.watch, id); c.mu.Unlock() }
}

// file calls a method that is answered with a pipe. Closing it, or the end of ctx, ends what waits for it.
func (c *clipboard) file(ctx context.Context, method string, arg any) (f *os.File, stop func(), err error) {
	call, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	var fd dbus.UnixFD
	if err := c.portal.conn.Object(portalName, portalPath).CallWithContext(call, clipboardInterface+"."+method, 0, c.portal.handle, arg).Store(&fd); err != nil {
		return nil, nil, err
	}
	_ = unix.SetNonblock(int(fd), true) // so that closing it ends a read or write
	f = os.NewFile(uintptr(fd), "clipboard")
	unwatch := context.AfterFunc(ctx, func() { f.Close() })
	return f, func() { unwatch(); f.Close() }, nil
}

func (c *clipboard) Read(ctx context.Context, kind screen.ClipKind) ([]byte, error) {
	c.mu.Lock()
	mime := screen.TypeOf(kind, c.types)
	c.mu.Unlock()
	if mime == "" {
		return nil, screen.ErrClipGone
	}
	ctx, cancel := context.WithTimeout(ctx, clipIO)
	defer cancel()
	f, stop, err := c.file(ctx, "SelectionRead", mime)
	if err != nil {
		return nil, err
	}
	defer stop()
	data, err := io.ReadAll(io.LimitReader(f, int64(kind.Max())+1))
	switch {
	case err != nil:
		return nil, errors.Join(ctx.Err(), err)
	case len(data) > kind.Max():
		return nil, screen.ErrClipTooLarge
	}
	return data, nil
}

func (c *clipboard) Offer(kinds []screen.ClipKind, give func(context.Context, screen.ClipKind) ([]byte, error)) error {
	c.offering.Lock()
	defer c.offering.Unlock()
	types := screen.OfferTypes(kinds)
	c.mu.Lock()
	mine := c.mine
	c.give = give
	if len(types) == 0 {
		c.give = nil
	}
	c.mu.Unlock()
	if len(types) == 0 && !mine {
		return nil
	}
	ctx, cancel := context.WithTimeout(c.ctx, callTimeout)
	defer cancel()
	return c.portal.conn.Object(portalName, portalPath).CallWithContext(ctx, clipboardInterface+".SetSelection", 0, c.portal.handle, options{"mime_types": dbus.MakeVariant(slices.Clip(append([]string{}, types...)))}).Err
}

// transfer gives a program what it wants to paste. The portal waits less than 17 seconds until it is asked for
// the pipe, but much longer until something comes out of it. So the pipe is first.
func (c *clipboard) transfer(mime string, serial uint32) {
	f, stop, err := c.file(c.ctx, "SelectionWrite", serial)
	if err != nil {
		return
	}
	c.mu.Lock()
	give := c.give
	c.mu.Unlock()
	var data []byte
	err = screen.ErrClipGone
	if kind := screen.KindOf(mime); give != nil && kind != "" {
		data, err = give(c.ctx, kind)
	}
	if err == nil {
		_ = f.SetWriteDeadline(time.Now().Add(clipIO))
		_, err = f.Write(data)
	}
	stop() // without anything written, nothing is pasted
	ctx, cancel := context.WithTimeout(c.ctx, callTimeout)
	defer cancel()
	c.portal.conn.Object(portalName, portalPath).CallWithContext(ctx, clipboardInterface+".SelectionWriteDone", 0, c.portal.handle, serial, err == nil)
}
