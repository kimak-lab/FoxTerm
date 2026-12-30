package bootstrap

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"foxterm/internal/adapter/remote/client"
	"foxterm/internal/adapter/remote/h3"
	"foxterm/internal/adapter/remote/host"
	"foxterm/internal/usecase/guests"
	"foxterm/internal/usecase/orgs"
	"foxterm/protocol/api"
	"foxterm/protocol/proof"
)

// ticketFor is how long a ticket is used again. The relay takes it for a minute.
const ticketFor = 40 * time.Second

// tickets are the ways to the relays of servers.
type tickets struct {
	orgs *orgs.Service

	mu  sync.Mutex
	had map[ticketKey]ticket
	off map[guests.Place]bool // see noScreens
}

type ticketKey struct {
	guests.Place
	host string
}

type ticket struct {
	api.Ticket
	until time.Time
}

// with calls fn with a ticket, and with a new one if the server does not take the old one anymore.
func with[T any](ctx context.Context, t *tickets, p guests.Place, host string, fn func(api.Ticket) (T, error)) (none T, err error) {
	key := ticketKey{p, host}
	t.mu.Lock()
	had, ok := t.had[key]
	t.mu.Unlock()
	if ok && time.Now().Before(had.until) {
		out, err := fn(had.Ticket)
		if s, odd := errors.AsType[*h3.Status](err); !odd || s.Code != http.StatusUnauthorized {
			return out, err
		}
	}
	until := time.Now().Add(ticketFor)
	next, err := t.orgs.Ticket(ctx, p.Account, p.Org, host)
	if err != nil {
		return none, err
	}
	t.mu.Lock()
	for k, o := range t.had {
		if time.Now().After(o.until) {
			delete(t.had, k)
		}
	}
	t.had[key] = ticket{next, until}
	t.off[p] = next.NoScreens
	t.mu.Unlock()
	return fn(next)
}

func (t *tickets) dial(ctx context.Context, p guests.Place, host, path, join string) (net.Conn, error) {
	return with(ctx, t, p, host, func(to api.Ticket) (net.Conn, error) {
		header, err := t.header(p, to, path, join)
		if err != nil {
			return nil, err
		}
		return h3.DialRelay(ctx, to.URL, path, header)
	})
}

func (t *tickets) header(p guests.Place, with api.Ticket, path, join string) (func(*http.Request), error) {
	key, err := t.orgs.Key(p.Account)
	if err != nil {
		return nil, err
	}
	return func(r *http.Request) {
		r.Header.Set("User-Agent", "FoxTerm")
		r.Header.Set("Authorization", proof.Scheme+" "+with.Ticket)
		r.Header.Set(proof.Header, proof.New(key, r.Method, with.URL+path, with.Ticket, time.Now()))
		if join != "" {
			r.Header.Set(api.HeaderJoin, join)
		}
	}, nil
}

// dig opens a port, and returns the addresses that it has on the internet.
func (t *tickets) dig(ctx context.Context, p guests.Place, host string) (*h3.Hole, []netip.AddrPort, error) {
	hole, err := h3.NewHole()
	if err != nil {
		return nil, nil, err
	}
	seen, err := with(ctx, t, p, host, func(to api.Ticket) ([]netip.AddrPort, error) {
		header, err := t.header(p, to, api.PathRelayAddress, "")
		if err != nil {
			return nil, err
		}
		return hole.Seen(ctx, to.URL, header)
	})
	if err != nil {
		hole.Close()
		return nil, nil, err
	}
	return hole, seen, nil
}

func texts(places []netip.AddrPort) (out []string) {
	for _, a := range places {
		out = append(out, a.String())
	}
	return out
}

var errNoWay = errors.New("There is no way to the other computer without the relay.")

func (t *tickets) digToHost(ctx context.Context, h client.OrgHost) ([]string, func(context.Context, []string) (net.Conn, error), func(), error) {
	hole, mine, err := t.dig(ctx, guests.Place{Account: h.Account, Org: h.Org}, h.Device)
	if err != nil {
		return nil, nil, nil, err
	}
	return texts(mine), func(ctx context.Context, to []string) (net.Conn, error) {
		return hole.Dial(ctx, h3.Elsewhere(h3.Places(to), mine))
	}, hole.Close, nil
}

func (t *tickets) digForGuest(ctx context.Context, p guests.Place, from []string) ([]string, func(context.Context) (net.Conn, error), error) {
	places := h3.Places(from)
	if len(places) == 0 {
		return nil, nil, errNoWay
	}
	hole, mine, err := t.dig(ctx, p, "")
	if err != nil {
		return nil, nil, err
	}
	if places = h3.Elsewhere(places, mine); len(places) == 0 {
		hole.Close()
		return nil, nil, errNoWay
	}
	return texts(mine), func(ctx context.Context) (net.Conn, error) { return hole.Accept(ctx, places) }, nil
}

// toHost is how this computer reaches one that shares something with it.
func (t *tickets) toHost(ctx context.Context, h client.OrgHost) (net.Conn, error) {
	return t.dial(ctx, guests.Place{Account: h.Account, Org: h.Org}, h.Device, api.PathRelayClient, "")
}

// noScreens reports whether the relay of an organization does not carry screens, as its server has said with the last ticket of
// this computer. The relay cannot tell what it carries.
func (t *tickets) noScreens(p guests.Place) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.off[p]
}

// asHost is how this computer waits for others.
func (t *tickets) asHost(ctx context.Context, p guests.Place, path, join string) (net.Conn, error) {
	c, err := t.dial(ctx, p, "", path, join)
	if err != nil && orgs.IsNotFound(err) {
		// The server says this also while it does not know yet what this computer shares.
		if about, e := t.orgs.About(ctx, p.Account); e == nil && !about.Relay {
			return nil, host.ErrNoRelay
		}
	}
	return c, err
}
