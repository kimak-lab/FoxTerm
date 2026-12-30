package client

import (
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"slices"
	"sync"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/wire"
	"foxterm/internal/usecase/guests"
	"foxterm/protocol/cert"
)

// Internet is how this computer reaches the other ones of its user over the internet: through the relay of an organization that
// the user has joined on both. The relay only carries the connection. That it is the right computer shows its key, which this one
// knows since it was added, see Add and AddOwn.
type Internet struct {
	// Addrs returns the addresses of this computer, which are not those of another one. It can be nil.
	Addrs func() ([]netip.Addr, error)
	// Hosts returns the user's computers that allow this, as the servers say. None of it is trusted, and which one is which only
	// shows once one has answered.
	Hosts func() []OrgHost
	Open  func(ctx context.Context, h OrgHost) (net.Conn, error)
	// Hole is OrgConfig.Hole, or nil.
	Hole func(ctx context.Context, h OrgHost) (mine []string, dial func(ctx context.Context, to []string) (net.Conn, error), close func(), err error)
	// Cert returns the key and the certificate of this computer in an organization, and Identify says whom one belongs to. They
	// are only for adding a computer, see AddOwn.
	Cert     func(account, org string) (ed25519.PrivateKey, []byte, error)
	Identify func(org string, shown []*x509.Certificate, side cert.Side) (guests.Visitor, error)
	// Direct reports whether the user lets connections leave the relay.
	Direct func(guests.Place) bool
}

const (
	// maxOwnTried limits how many of the user's computers are asked whether they are the right one.
	maxOwnTried = 8
	// ownTime is for one of them, and ownTimeAll for all: meanwhile, the address in the same network is not tried again.
	ownTime, ownTimeAll = 5 * time.Second, 12 * time.Second
	// shortDirect is how long a connection without the relay lasts at least if the network is good for it.
	shortDirect = time.Minute
)

var errNoOwnAnswer = &Error{Message: "The computer does not answer, neither in this network nor over the internet. It may be off or not connected, or FoxTerm is not open there with remote access turned on."}

// ownWay is what is known about the way to one computer over the internet. Its connections share it.
type ownWay struct {
	internet *Internet

	mu       sync.Mutex
	last     string // the device that was the right one
	noDirect time.Time
}

// way says how a connection goes.
type way struct{ relayed, direct bool }

// hosts returns whom to ask, the most likely first.
func (w *ownWay) hosts() (list []OrgHost) {
	if w == nil || w.internet == nil {
		return nil
	}
	w.mu.Lock()
	last := w.last
	w.mu.Unlock()
	list = slices.Clone(w.internet.Hosts())
	if i := slices.IndexFunc(list, func(h OrgHost) bool { return last != "" && h.Device == last }); i >= 0 {
		list[0], list[i] = list[i], list[0]
	}
	return list[:min(len(list), maxOwnTried)]
}

type ownResult struct {
	conn *wire.Conn
	host *OrgHost // with the relay
	err  error
}

// dialOwn is dial for a computer of the user: at its address, and through a relay if that does not answer soon.
func dialOwn(ctx context.Context, cfg Config, accept wire.Accept) (conn *wire.Conn, hello wire.Hello, how way, err error) {
	r := raceOwn(ctx, cfg, accept, cfg.own.hosts())
	if r.err != nil {
		return nil, hello, how, r.err
	}
	if hello, err = greet(ctx, r.conn, cfg.App); err != nil || r.host == nil {
		return r.conn, hello, how, err
	}
	how.relayed = true
	if !slices.Contains(hello.Features, api.FeatureDirect) || !cfg.own.mayDig(*r.host) {
		return r.conn, hello, how, nil
	}
	dug, theirs, broken := cfg.own.dig(ctx, cfg, r.conn, *r.host)
	if broken != nil {
		r.conn.NetConn().Close()
		return nil, hello, how, broken
	}
	if dug != nil {
		r.conn.NetConn().Close() // the other one stands by itself: only the list of devices there decides about it
		return dug, theirs, way{relayed: true, direct: true}, nil
	}
	return r.conn, hello, how, nil
}

// raceOwn returns the first connection that has proved to be with the right computer. The host does nothing with another one,
// because that does not greet. The local network and a VPN have a moment before the relay: they are faster.
func raceOwn(ctx context.Context, cfg Config, accept wire.Accept, hosts []OrgHost) ownResult {
	if len(hosts) == 0 {
		return byAddress(ctx, cfg, accept)
	}
	ctx, cancel := context.WithCancel(ctx)
	results := make(chan ownResult, 2)
	go func() { results <- byAddress(ctx, cfg, accept) }()
	started := make(chan struct{})
	var once sync.Once
	start := func() { once.Do(func() { close(started) }) }
	if cfg.Host.Address == "" && len(cfg.Host.Nearby) == 0 {
		start()
	}
	later := time.AfterFunc(relayAfter, start)
	go func() {
		select {
		case <-started:
			results <- cfg.own.byRelay(ctx, cfg, hosts)
		case <-ctx.Done():
			results <- ownResult{err: ctx.Err()}
		}
	}()
	first := <-results
	if first.err != nil {
		start()
		second := <-results
		cancel()
		later.Stop()
		if second.err == nil {
			return second
		}
		return ownResult{err: whyNoOwn(first.err, second.err)}
	}
	// Not cancelled before the winner is through: it does not depend on the context anymore.
	cancel()
	later.Stop()
	go func() {
		if o := <-results; o.err == nil {
			o.conn.NetConn().Close()
		}
	}()
	return first
}

// whyNoOwn says what the user can do something about.
func whyNoOwn(a, b error) error {
	for _, err := range []error{a, b} {
		if e, ok := errors.AsType[*Error](err); ok && e != ErrNoAnswer && e != errNoOwnAnswer {
			return e
		}
	}
	for _, err := range []error{a, b} {
		if !errors.Is(err, ErrNoAnswer) && !errors.Is(err, errNoOwnAnswer) {
			return err
		}
	}
	return errNoOwnAnswer
}

// byAddress tries the address that the user has entered, and the ones that the computer had before.
func byAddress(ctx context.Context, cfg Config, accept wire.Accept) ownResult {
	if cfg.Host.Address == "" {
		conn, err := dialNear(ctx, cfg)
		return ownResult{conn: conn, err: err}
	} else if len(cfg.Host.Nearby) == 0 {
		return byEntered(ctx, cfg, accept)
	}
	ctx, cancel := context.WithCancel(ctx)
	entered, nearby := make(chan ownResult, 1), make(chan ownResult, 1)
	go func() { entered <- byEntered(ctx, cfg, accept) }()
	go func() {
		conn, err := dialNear(ctx, cfg)
		nearby <- ownResult{conn: conn, err: err}
	}()
	late := func(other <-chan ownResult) {
		cancel()
		if o := <-other; o.err == nil {
			o.conn.NetConn().Close()
		}
	}
	select {
	case r := <-entered:
		if r.err == nil {
			go late(nearby)
			return r
		}
		defer cancel()
		if n := <-nearby; n.err == nil {
			return n
		}
		return r // only this one says what the user can do something about
	case n := <-nearby:
		if n.err == nil {
			go late(entered)
			return n
		}
		defer cancel()
		return <-entered
	}
}

func byEntered(ctx context.Context, cfg Config, accept wire.Accept) ownResult {
	raw, err := cfg.Open(ctx, cfg.Host.Address)
	if err != nil {
		return ownResult{err: err}
	}
	conn, err := wire.Client(ctx, raw, cfg.Key, accept)
	if err != nil {
		raw.Close()
	}
	return ownResult{conn: conn, err: err}
}

func (w *ownWay) byRelay(ctx context.Context, cfg Config, hosts []OrgHost) ownResult {
	ctx, cancel := context.WithTimeout(ctx, ownTimeAll)
	defer cancel()
	for _, h := range hosts {
		conn, err := w.try(ctx, cfg, h)
		if err == nil {
			w.mu.Lock()
			w.last = h.Device
			w.mu.Unlock()
			return ownResult{conn: conn, host: &h}
		}
		if ctx.Err() != nil {
			break
		}
	}
	return ownResult{err: errNoOwnAnswer}
}

func (w *ownWay) try(ctx context.Context, cfg Config, h OrgHost) (*wire.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, ownTime)
	defer cancel()
	raw, err := w.internet.Open(ctx, h)
	if err != nil {
		return nil, err
	}
	conn, err := wire.Client(ctx, raw, cfg.Key, wire.Pin(cfg.Host.Key))
	if err != nil {
		raw.Close() // another computer of the user, or somebody who only says so
		return nil, err
	}
	return conn, nil
}

func (w *ownWay) mayDig(h OrgHost) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.internet.Hole != nil && w.internet.Direct(h.place()) && time.Now().After(w.noDirect)
}

func (w *ownWay) stayOnRelay() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.noDirect = time.Now().Add(directAgain)
}

// dig makes a connection without the relay. Without one, the first is still good, unless broken says why not.
func (w *ownWay) dig(ctx context.Context, cfg Config, relay *wire.Conn, h OrgHost) (conn *wire.Conn, hello wire.Hello, broken error) {
	ctx, cancel := context.WithTimeout(ctx, directTime)
	defer cancel()
	mine, dial, end, err := w.internet.Hole(ctx, h)
	if err != nil {
		w.stayOnRelay()
		return nil, hello, nil
	}
	theirs, refused, err := askDirect(ctx, relay, mine)
	if err != nil || refused {
		end()
		w.stayOnRelay()
		return nil, hello, err
	}
	raw, err := dial(ctx, theirs)
	if err != nil {
		end()
		w.stayOnRelay()
		return nil, hello, nil
	}
	conn, err = wire.Client(ctx, raw, cfg.Key, wire.Pin(cfg.Host.Key))
	if err != nil {
		raw.Close()
		w.stayOnRelay()
		return nil, hello, nil
	}
	if hello, err = greet(ctx, conn, cfg.App); err != nil {
		w.stayOnRelay()
		return nil, hello, nil
	}
	return conn, hello, nil
}

// askDirect is the first request of a connection, so that nothing but its answer comes. With an error, the connection is not good
// for anything else.
func askDirect(ctx context.Context, conn *wire.Conn, mine []string) (theirs []string, refused bool, err error) {
	defer context.AfterFunc(ctx, func() { conn.NetConn().Close() })()
	body, err := json.Marshal(api.Places{Addresses: mine})
	if err != nil {
		return nil, false, err
	}
	const id = 1
	if err := wire.NewWriter(conn, wire.MaxToHost).JSON(api.Request{ID: id, Op: api.Direct, Args: body}); err != nil {
		return nil, false, errLost
	}
	kind, body, err := wire.NewReader(conn, wire.MaxToClient).Next()
	var m api.Message
	if err != nil || kind != wire.JSON || json.Unmarshal(body, &m) != nil || m.ID != id {
		return nil, false, errLost
	}
	if m.Error != nil {
		return nil, true, nil
	}
	var p api.Places
	if json.Unmarshal(m.Result, &p) != nil {
		return nil, false, errLost
	}
	return p.Addresses, false, nil
}
