package scim

import (
	"context"
	"sync"
	"time"
)

const (
	// maxAtOnce is how many requests of directories the server works on together. Each holds a connection to the database, of
	// which there are at least four, and people have to be able to revoke a device meanwhile.
	maxAtOnce = 2
	// maxWait is how long one waits for its turn before the directory has to try again later.
	maxWait = 10 * time.Second
)

// turns lets each organization do one thing after the other, so that a busy directory only keeps itself waiting. Whoever
// waits here holds no connection to the database.
type turns struct {
	all chan struct{}
	mu  sync.Mutex
	of  map[string]*turn
}

type turn struct {
	free  chan struct{}
	users int // who has it or waits for it
}

// enter waits until the organization does nothing else, before its request is read.
func (t *turns) enter(ctx context.Context, org string) (done func(), ok bool) {
	t.mu.Lock()
	one := t.of[org]
	if one == nil {
		one = &turn{free: make(chan struct{}, 1)}
		t.of[org] = one
	}
	one.users++
	t.mu.Unlock()
	leave := func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		if one.users--; one.users == 0 {
			delete(t.of, org)
		}
	}
	if !wait(ctx, one.free) {
		leave()
		return nil, false
	}
	return func() { <-one.free; leave() }, true
}

// one waits until few enough organizations are busy.
func (t *turns) one(ctx context.Context) (done func(), ok bool) {
	if !wait(ctx, t.all) {
		return nil, false
	}
	return func() { <-t.all }, true
}

func wait(ctx context.Context, c chan struct{}) bool {
	ctx, cancel := context.WithTimeout(ctx, maxWait)
	defer cancel()
	select {
	case c <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}
