package host

import (
	"context"
	"net"
	"slices"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/domain/access"
	"foxterm/internal/usecase/guests"
)

// digTime is for all of it: to ask the relay for the address, and to wait for the guest.
const digTime = 5 * time.Second

func place(g access.Guest) guests.Place { return guests.Place{Account: g.Account, Org: g.Org} }

var (
	errNotDirect = &api.Error{Code: api.NoRight, Message: "The other computer only takes connections through the relay."}
	errReplaced  = &api.Error{Code: api.NoRight, Message: "There is another connection for this now."}
)

const (
	// A member who comes back again and again stays on the relay. Each time costs this computer a port, some packets to an
	// address that the member has named, and requests to the relay.
	maxDigsOf = 5
	maxDigs   = 20
	digsIn    = time.Minute
)

// digging is about the way without the relay. A connection either is used, or has one of these. So nobody can use both, and be
// seen in only one of them.
type digging struct {
	stage  int
	cancel context.CancelFunc
}

const (
	unused = iota
	dug    // a guest may come to the port
	replaced
	used
)

// use says that something is asked for on this connection, which ends an attempt. It returns false if there is another one.
func (g *guestConn) use() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	switch g.digging.stage {
	case replaced:
		return false
	case dug:
		g.digging.cancel()
	}
	g.digging.stage = used
	return true
}

// replace says that the guest has come.
func (g *guestConn) replace() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.digging.stage != dug || g.over() {
		return false
	}
	g.digging.stage = replaced
	return true
}

func (g *guestConn) isReplaced() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.digging.stage == replaced
}

// mayDig counts the attempts of a member.
func (s *Server) mayDig(g access.Guest) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now, of := time.Now(), 0
	s.digs = slices.DeleteFunc(s.digs, func(d dig) bool { return now.Sub(d.at) > digsIn })
	for _, d := range s.digs {
		if d.of == g {
			of++
		}
	}
	if of >= maxDigsOf || len(s.digs) >= maxDigs {
		return false
	}
	s.digs = append(s.digs, dig{g, now})
	return true
}

type dig struct {
	of access.Guest
	at time.Time
}

// startDirect opens a port for one more connection of a guest who has come through a relay and was let in, if they have asked
// for nothing else yet. That connection has to prove again who it is, and ends with this one.
func (g *guestConn) startDirect(req api.Request) (any, error) {
	if g.server.cfg.Sharing.Hole == nil || !g.relayed || g.from != nil || !g.server.cfg.Sharing.Store.Direct(place(g.guest)) || !g.server.mayDig(g.guest) {
		return nil, errNotDirect
	}
	ctx, cancel := context.WithTimeout(context.Background(), digTime)
	g.mu.Lock()
	first := g.digging.stage == unused
	if first {
		g.digging = digging{dug, cancel}
	}
	g.mu.Unlock()
	if !first {
		cancel()
		return nil, errNotDirect
	}
	return later(withGuest(func(g *guestConn, a api.Places) (any, error) { return g.direct(ctx, cancel, a) }))(g, req)
}

func (g *guestConn) direct(ctx context.Context, cancel context.CancelFunc, a api.Places) (any, error) {
	stop := g.whenOver(cancel)
	mine, accept, err := g.server.cfg.Sharing.Hole(ctx, place(g.guest), a.Addresses)
	if err != nil {
		stop()
		cancel()
		return nil, errNotDirect // the text could say something about this network
	}
	g.server.work.Go(func() {
		defer cancel()
		raw, err := accept(ctx)
		stop()
		if err == nil {
			g.serveDirect(raw)
		}
	})
	return api.Places{Addresses: mine}, nil
}

func (g *guestConn) serveDirect(raw net.Conn) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer g.whenOver(func() { cancel(); raw.Close() })()
	g.server.waitIn(&g.server.guestsWaiting, raw)
	g.server.handleGuest(ctx, raw, true, g)
}

// whenOver calls fn once the connection has ended, unless stop was called before.
func (g *guestConn) whenOver(fn func()) (stop func()) {
	quit := make(chan struct{})
	go func() {
		select {
		case <-g.done:
			fn()
		case <-quit:
		}
	}()
	return func() { close(quit) }
}

func (g *guestConn) over() bool {
	select {
	case <-g.done:
		return true
	default:
		return false
	}
}
