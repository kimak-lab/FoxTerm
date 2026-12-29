package client

import (
	"context"
	"net"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/wire"
)

const (
	// directTime is how long the user waits at most for a way without the relay, and directAgain how long it is not tried
	// again if there was none. It is longer than that for most connections.
	directTime  = 3 * time.Second
	directAgain = 10 * time.Minute
)

type directly struct {
	opened
	hello wire.Hello
}

// withoutRelay makes a second connection to a host that this computer is connected with through the relay and that has let it
// in. Both prove again who they are.
func (c *Client) withoutRelay(ctx context.Context, cfg Config, relay *link, hello wire.Hello) (d directly, err error) {
	g := cfg.guest
	c.mu.Lock()
	later := time.Now().Before(c.noDirect)
	c.mu.Unlock()
	if later || g.of.cfg.Hole == nil || !g.of.cfg.Members.Direct(g.host.place()) {
		return d, errLost
	}
	ctx, cancel := context.WithTimeout(ctx, directTime)
	defer cancel()
	defer func() {
		c.mu.Lock()
		if c.noDirect = (time.Time{}); err != nil {
			c.noDirect = time.Now().Add(directAgain)
		}
		c.mu.Unlock()
	}()
	mine, dial, end, err := g.of.cfg.Hole(ctx, g.host)
	if err != nil {
		return d, err
	}
	var theirs api.Places
	if err := relay.call(ctx, api.Direct, api.Places{Addresses: mine}, &theirs); err != nil {
		end()
		return d, err
	}
	d.opened, err = g.prove(ctx, func(ctx context.Context) (net.Conn, error) { return dial(ctx, theirs.Addresses) })
	if err != nil {
		end()
		return d, err
	}
	defer context.AfterFunc(ctx, func() { d.conn.NetConn().Close() })()
	hello.Name = g.of.cfg.Name
	if d.hello, err = greet(withHello(ctx, hello), d.conn, cfg.App); err != nil {
		return d, err
	}
	if _, err = g.approval(ctx, d.conn, true, func(*Checking) { cancel() }); err != nil { // there is nothing to wait for
		d.conn.NetConn().Close()
	}
	return d, err
}

func (c *Client) stayOnRelay() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.noDirect = time.Now().Add(directAgain)
}
