package client

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"slices"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/h3"
	"foxterm/internal/adapter/remote/wire"
	"foxterm/internal/usecase/guests"
)

// relayAfter is how long the local network and a VPN have before the relay is tried too. It is shorter in tests.
var relayAfter = 2 * time.Second

// stillTime is how long a host may say nothing while its owner has not answered yet. It says something every few seconds.
const stillTime = 30 * time.Second

// Checking is the time in which the two users compare a code, before anything is shown.
type Checking struct {
	Code string `json:"code"`
	// Waiting means that the owner has to let this computer in, and Confirm that the user here has to say that the codes
	// are the same. That is until they have said so once: otherwise, the server could send the user to another one, which
	// would let them in by itself.
	Waiting bool `json:"waiting"`
	Confirm bool `json:"confirm"`
}

var errNoOrgRelay = &Error{Message: "The computer does not answer, neither in this network nor over the internet. It may be off, or nothing on it is shared with you anymore."}

type opened struct {
	conn    *wire.Conn
	who     guests.Visitor
	relayed bool
}

// connect tries the addresses of the computer first, and then the relay. The first that has proved to be the right computer
// wins. A host does nothing with the other one: it waits for the greeting.
func (g *asGuest) connect(ctx context.Context) (opened, error) {
	var to []netip.Addr
	if g.host.Port >= 1 && g.host.Port <= 65535 {
		to = g.addresses()
	}
	relay := g.host.Relay && g.of.cfg.OpenRelay != nil
	if len(to) == 0 && !relay {
		return opened{}, errNoOrgAnswer
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type result struct {
		opened
		err error
	}
	results := make(chan result, 2)
	running := 0
	try := func(relayed bool, open func(context.Context) (net.Conn, error)) {
		running++
		go func() {
			o, err := g.prove(ctx, open)
			o.relayed = relayed
			results <- result{o, err}
		}()
	}
	var later <-chan time.Time
	byRelay := func() {
		relay, later = false, nil
		try(true, func(ctx context.Context) (net.Conn, error) { return g.of.cfg.OpenRelay(ctx, g.host) })
	}
	if len(to) > 0 {
		try(false, func(ctx context.Context) (net.Conn, error) { return g.of.cfg.Open(ctx, to, g.host.Port) })
		if relay {
			later = time.After(relayAfter)
		}
	} else {
		byRelay()
	}
	var direct, relayed error
	for {
		select {
		case <-later:
			byRelay()
		case r := <-results:
			running--
			if r.err == nil {
				if running > 0 {
					go func() {
						if o := <-results; o.err == nil {
							o.conn.NetConn().Close()
						}
					}()
				}
				return r.opened, nil
			}
			if r.relayed {
				relayed = r.err
			} else {
				direct = r.err
			}
			if relay {
				byRelay()
			}
			if running == 0 {
				return opened{}, g.failed(direct, relayed)
			}
		}
	}
}

// failed says what the user can do something about.
func (g *asGuest) failed(direct, relayed error) error {
	if relayed == nil {
		if errors.Is(direct, ErrNoAnswer) {
			return errNoOrgAnswer
		}
		return direct
	}
	for _, err := range []error{relayed, direct} {
		if e, ok := errors.AsType[*Error](err); ok && e != ErrNoAnswer && e.Message != errOtherComputer.Error() {
			return e
		}
	}
	s, answered := errors.AsType[*h3.Status](relayed)
	if answered && (s.Code == 503 || s.Code == 504) || direct != nil && !errors.Is(direct, ErrNoAnswer) {
		return errNoOrgRelay
	}
	return &Error{Message: errNoOrgRelay.Message + " (" + relayed.Error() + ")"}
}

// approval waits until the owner has let this computer in, and says whether that was necessary. Nothing else may come before.
func (g *asGuest) approval(ctx context.Context, conn *wire.Conn, compared bool, show func(*Checking)) (waited bool, err error) {
	defer context.AfterFunc(ctx, func() { conn.NetConn().Close() })()
	r := wire.NewReader(conn, wire.MaxToClient)
	for {
		_ = conn.SetDeadline(time.Now().Add(stillTime))
		kind, body, err := r.Next()
		if err != nil {
			return waited, errLost
		}
		var m api.Message
		if kind != wire.JSON || json.Unmarshal(body, &m) != nil {
			return waited, errLost
		}
		switch m.Event {
		case api.Refused:
			var l link
			l.refuse(m.Data)
			return waited, l.reason(errLost)
		case api.Approval:
		default:
			return waited, errLost
		}
		var s api.ApprovalState
		if json.Unmarshal(m.Data, &s) != nil {
			return waited, errLost
		}
		if !s.Waiting {
			return waited, conn.SetDeadline(time.Time{})
		}
		waited = true
		show(&Checking{Code: conn.Code, Waiting: true, Confirm: !compared})
	}
}

// compared reports whether the user has compared the code of a computer before.
func (c *OrgComputers) compared(p pin) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.loadLocked() == nil && slices.ContainsFunc(c.pins, func(o pin) bool { return o.Compared && p.same(o) })
}

// confirmed waits until the user has said that the code is the same on the other computer.
func (c *Client) confirmed(ctx context.Context, l *link, code string) error {
	for {
		c.mu.Lock()
		ok, said := c.confirm == code, c.said
		c.mu.Unlock()
		if ok {
			return nil
		}
		select {
		case <-said:
		case <-l.done:
			return l.reason(errLost)
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (c *Client) showChecking(next *Checking) {
	c.mu.Lock()
	if next != nil && next.Confirm && c.confirm == next.Code {
		next.Confirm = false
	}
	same := c.checking == next || c.checking != nil && next != nil && *c.checking == *next
	c.mu.Unlock()
	if !same {
		c.set(func() { c.checking = next })
	}
}

// Confirm says that the user has seen the same code on the other computer. It is only for the connection with that code.
func (c *Client) Confirm(code string) {
	c.set(func() {
		c.confirm = code
		close(c.said)
		c.said = make(chan struct{})
		if c.checking != nil && c.checking.Code == code {
			next := *c.checking
			next.Confirm = false
			c.checking = &next
		}
	})
}

// offered returns what the user may do with the screen, and what they have to compare now, or nil.
func (c *Client) offered() (api.ScreenOffer, *Checking) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.screenOffer, c.checking
}

// SameCode is Confirm of Client.
func (c *OrgComputers) SameCode(id, code string) {
	for _, o := range c.all() {
		if o.host.id() == id && o.client != nil && code != "" {
			o.client.Confirm(code)
		}
	}
}
