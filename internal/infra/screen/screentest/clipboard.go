package screentest

import (
	"context"
	"maps"
	"slices"
	"sync"

	"foxterm/internal/domain/screen"
)

// Clipboard is the clipboard of a desktop for tests, on either side of a connection.
type Clipboard struct {
	mu       sync.Mutex
	contents map[screen.ClipKind][]byte // what a program here has copied
	kinds    []screen.ClipKind          // what Offer has put there
	give     func(context.Context, screen.ClipKind) ([]byte, error)
	watch    map[int]func([]screen.ClipKind)
	watched  int
	asked    int
	offers   int
	onPaste  func(kinds []screen.ClipKind)
}

// Copy puts something there, as a program does.
func (c *Clipboard) Copy(contents map[screen.ClipKind][]byte) {
	c.mu.Lock()
	c.contents, c.kinds, c.give = contents, nil, nil
	kinds := c.kindsLocked()
	watch := slices.Collect(maps.Values(c.watch))
	c.mu.Unlock()
	for _, fn := range watch {
		fn(kinds)
	}
}

func (c *Clipboard) CopyText(s string) {
	c.Copy(map[screen.ClipKind][]byte{screen.ClipText: []byte(s)})
}

func (c *Clipboard) kindsLocked() []screen.ClipKind {
	list := []screen.ClipKind{}
	for k := range c.contents {
		list = append(list, k)
	}
	return screen.CleanKinds(list)
}

// Paste returns what a program here gets.
func (c *Clipboard) Paste(ctx context.Context, kind screen.ClipKind) ([]byte, error) {
	c.mu.Lock()
	give, kinds, data := c.give, c.kinds, c.contents[kind]
	c.mu.Unlock()
	if give == nil {
		return data, nil
	}
	if !slices.Contains(kinds, kind) {
		return nil, screen.ErrClipGone
	}
	return give(ctx, kind)
}

// Has returns the kinds that are there now, from here or from Offer.
func (c *Clipboard) Has() []screen.ClipKind {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.give != nil {
		return slices.Clone(c.kinds)
	}
	return c.kindsLocked()
}

// Offered reports whether it has what Offer has put there.
func (c *Clipboard) Offered() bool { c.mu.Lock(); defer c.mu.Unlock(); return c.give != nil }

// Reads returns how often Read was called, and Offers how often something was offered.
func (c *Clipboard) Reads() int  { c.mu.Lock(); defer c.mu.Unlock(); return c.asked }
func (c *Clipboard) Offers() int { c.mu.Lock(); defer c.mu.Unlock(); return c.offers }

// OnPaste calls fn with what is there when the key V is pressed on a Capture.
func (c *Clipboard) OnPaste(fn func([]screen.ClipKind)) { c.mu.Lock(); c.onPaste = fn; c.mu.Unlock() }

func (c *Clipboard) pressed(code string) {
	c.mu.Lock()
	fn := c.onPaste
	c.mu.Unlock()
	if fn != nil && code == "KeyV" {
		fn(c.Has())
	}
}

func (c *Clipboard) Watch(fn func([]screen.ClipKind)) (stop func()) {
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

// Now calls fn with what a program has copied, or with nothing.
func (c *Clipboard) Now(fn func([]screen.ClipKind)) {
	c.mu.Lock()
	kinds := c.kindsLocked()
	c.mu.Unlock()
	fn(kinds)
}

func (c *Clipboard) Read(_ context.Context, kind screen.ClipKind) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.asked++
	data, ok := c.contents[kind]
	switch {
	case !ok:
		return nil, screen.ErrClipGone
	case len(data) > kind.Max():
		return nil, screen.ErrClipTooLarge
	}
	return data, nil
}

func (c *Clipboard) Offer(kinds []screen.ClipKind, give func(context.Context, screen.ClipKind) ([]byte, error)) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(kinds) == 0 {
		if c.give != nil {
			c.contents, c.kinds, c.give = nil, nil, nil
		}
		return nil
	}
	c.offers++
	c.contents, c.kinds, c.give = nil, slices.Clone(kinds), give
	return nil
}
