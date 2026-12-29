package h3

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/quic-go/quic-go"
	"github.com/quic-go/quic-go/http3"

	"foxterm/protocol/api"
)

// Two computers behind routers can often reach each other after both have sent something: a router lets answers in. Each asks
// the relay where its packets come from, they tell each other through the relay, and the host sends a few packets to where
// the client will come from. If a router does not work like that, the connection just stays on the relay.

const (
	directPath = "/v1/direct"
	// maxPlaces is one address of IPv4 and one of IPv6.
	maxPlaces  = 2
	knockEvery = 100 * time.Millisecond
	// maxKnocks is how many packets of one byte go to an address that the other computer has named. It could be anybody's.
	maxKnocks = 25
	// maxComing is how many can be connected to a hole before one of them is the right one.
	maxComing = 4
	// secondFamily is how long the answer over IPv6 or IPv4 may take after the other one.
	secondFamily = 300 * time.Millisecond
)

// public reports whether a hole can be made to an address. In the same network, computers find each other without one, see
// Elsewhere. It is another one in tests.
var public = func(a netip.AddrPort) bool {
	ip := a.Addr().Unmap()
	return a.Port() >= 1024 && ip.IsGlobalUnicast() && !ip.IsPrivate() && !slices.ContainsFunc(special, func(p netip.Prefix) bool { return p.Contains(ip) })
}

// special are addresses that are not on the internet, or that lead to one of IPv4, which could be in this network. The first
// one is between a provider and its customers, see RFC 6598, and VPNs use it too.
var special = func() (out []netip.Prefix) {
	for _, s := range []string{"100.64.0.0/10", "0.0.0.0/8", "192.0.0.0/24", "192.88.99.0/24", "198.18.0.0/15", "240.0.0.0/4",
		"::/96", "64:ff9b::/96", "64:ff9b:1::/48", "2001::/32", "2002::/16", "fec0::/10"} {
		out = append(out, netip.MustParsePrefix(s))
	}
	return out
}()

// near reports whether an address is in a network of this computer. With IPv6, those are usually public.
func near(ip netip.Addr) bool {
	list, err := net.InterfaceAddrs()
	if err != nil {
		return true
	}
	return slices.ContainsFunc(list, func(a net.Addr) bool {
		p, err := netip.ParsePrefix(a.String())
		return err == nil && alike(netip.PrefixFrom(p.Addr().Unmap(), p.Bits()), ip)
	})
}

// alike also counts the other networks of the same home or company, as far as one can tell.
func alike(p netip.Prefix, ip netip.Addr) bool {
	bits := p.Bits()
	if p.Addr().Is6() {
		bits = min(bits, 48)
	}
	q, err := p.Addr().Prefix(bits)
	return err == nil && p.Addr().Is4() == ip.Is4() && q.Contains(ip)
}

// Elsewhere returns the places that are not in the network of this computer, of which mine are the addresses on the internet.
// Nobody can have this computer send something to its neighbours.
func Elsewhere(places, mine []netip.AddrPort) []netip.AddrPort {
	return slices.DeleteFunc(slices.Clone(places), func(a netip.AddrPort) bool {
		return near(a.Addr()) || slices.ContainsFunc(mine, func(m netip.AddrPort) bool { return alike(netip.PrefixFrom(m.Addr(), m.Addr().BitLen()), a.Addr()) })
	})
}

// Places returns the addresses that a hole can be made to, of what another computer has said.
func Places(texts []string) []netip.AddrPort {
	var out []netip.AddrPort
	for _, text := range texts[:min(len(texts), 4*maxPlaces)] {
		a, err := netip.ParseAddrPort(text)
		if a = netip.AddrPortFrom(a.Addr().Unmap(), a.Port()); err != nil || a.Addr().Zone() != "" || !public(a) || len(out) == maxPlaces || slices.Contains(out, a) {
			continue
		}
		out = append(out, a)
	}
	return out
}

// Hole is a port of its own for one connection to one other computer.
type Hole struct {
	udp  *net.UDPConn
	quic *quic.Transport
	once sync.Once
}

func NewHole() (*Hole, error) {
	udp, err := net.ListenUDP("udp", nil)
	if err != nil {
		return nil, err
	}
	return &Hole{udp: udp, quic: &quic.Transport{Conn: udpConn{udp}, ConnectionIDLength: quicIDs}}, nil
}

func (h *Hole) Close() {
	h.once.Do(func() { _ = h.quic.Close(); _ = h.udp.Close() })
}

// Seen asks a relay for the addresses that this port has on the internet.
func (h *Hole) Seen(ctx context.Context, address string, header func(*http.Request)) ([]netip.AddrPort, error) {
	t, err := relayTarget(address, api.PathRelayAddress, header)
	if err != nil {
		return nil, err
	}
	if t.tls == nil {
		return nil, errors.New("this relay has no HTTP/3")
	}
	places, err := t.lookup(ctx)
	if err != nil {
		return nil, err
	}
	return seenBy(ctx, places, func(ctx context.Context, to *net.UDPAddr) (string, error) { return h.seen(ctx, t, to) })
}

func seenBy(ctx context.Context, places []*net.UDPAddr, ask func(context.Context, *net.UDPAddr) (string, error)) ([]netip.AddrPort, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type answer struct {
		at  string
		err error
	}
	answers := make(chan answer, len(places))
	for _, to := range places {
		go func() {
			at, err := ask(ctx, to)
			answers <- answer{at, err}
		}()
	}
	errs := []error{errors.New("this computer has no address on the internet")}
	var found []string
	var enough <-chan time.Time // a computer without IPv6 notices nothing but silence
	for range places {
		select {
		case a := <-answers:
			if a.err != nil {
				errs = append(errs, a.err)
			} else if found = append(found, a.at); enough == nil {
				enough = time.After(secondFamily)
			}
			continue
		case <-enough:
		}
		break
	}
	if out := Places(found); len(out) > 0 {
		return out, nil
	}
	return nil, errors.Join(errs...)
}

func (h *Hole) seen(ctx context.Context, t target, to *net.UDPAddr) (string, error) {
	q, s, err := t.ask(ctx, h.quic, to)
	if err != nil {
		return "", err
	}
	defer q.CloseWithError(0x100, "")
	defer context.AfterFunc(ctx, func() { _ = q.CloseWithError(0x100, "") })()
	res, err := s.ReadResponse()
	if err != nil {
		return "", err
	}
	return res.Header.Get(api.HeaderAddress), check(res, http.StatusOK)
}

// Dial connects to the hole of the other computer. The connection closes this one with it.
func (h *Hole) Dial(ctx context.Context, to []netip.AddrPort) (net.Conn, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type result struct {
		conn net.Conn
		err  error
	}
	results := make(chan result, len(to))
	for _, a := range to {
		go func() {
			t := target{url: "https://foxterm" + directPath, tls: clientTLS()}
			c, err := t.dialOn(ctx, h.quic, net.UDPAddrFromAddrPort(a), h.Close)
			results <- result{c, err}
		}()
	}
	errs := []error{errors.New("there is no way to the other computer")}
	for i := range to {
		r := <-results
		if r.err == nil {
			cancel()
			go func() {
				for range len(to) - i - 1 {
					if o := <-results; o.conn != nil {
						o.conn.Close()
					}
				}
			}()
			return r.conn, nil
		}
		errs = append(errs, r.err)
	}
	return nil, errors.Join(errs...)
}

// Accept waits for the one connection of the other computer, from one of its addresses. The connection closes the hole.
func (h *Hole) Accept(ctx context.Context, from []netip.AddrPort) (_ net.Conn, err error) {
	defer func() {
		if err != nil {
			h.Close()
		}
	}()
	cert, err := certificate()
	if err != nil {
		return nil, err
	}
	conf := &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}, SessionTicketsDisabled: true}
	qc := quicConfig()
	qc.GetConfigForClient = func(i *quic.ClientInfo) (*quic.Config, error) {
		// A router can use another port for each computer that it sends to.
		if !slices.ContainsFunc(from, func(a netip.AddrPort) bool { return a.Addr() == addr(i.RemoteAddr) }) {
			return nil, errors.New("not from here")
		}
		return qc, nil
	}
	incoming, err := h.quic.ListenEarly(http3.ConfigureTLSConfig(conf), qc)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go h.knock(ctx, from)
	var in guestsOfHole
	conns := make(chan net.Conn, 1)
	server := &http3.Server{MaxHeaderBytes: maxHeader, ReadHeaderTimeout: headerTimeout, IdleTimeout: headerTimeout,
		ConnContext: func(ctx context.Context, q *quic.Conn) context.Context {
			if !in.enter(q) {
				_ = q.CloseWithError(0x100, "")
			}
			return context.WithValue(ctx, quicConn{}, q)
		},
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			q := r.Context().Value(quicConn{}).(*quic.Conn)
			// Only the first one gets an answer, so that both ends have the same one.
			if r.URL.Path != directPath || r.Method != http.MethodPost || ctx.Err() != nil || !in.choose(q) {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusOK)
			_ = http.NewResponseController(w).Flush() // if that fails, the first read does too
			c := newConn(w.(http3.HTTPStreamer).HTTPStream(), q.LocalAddr(), q.RemoteAddr(), func() {
				select {
				case <-q.Context().Done():
				case <-time.After(linger):
				}
				h.Close()
			})
			conns <- c
			select {
			case <-c.closed:
			case <-q.Context().Done():
			}
		})}
	go func() { _ = server.ServeListener(incoming) }()
	select {
	case c := <-conns:
		_ = incoming.Close() // nobody else
		return c, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// guestsOfHole are the connections to a hole. Whoever finds it could be behind the same address as the right one.
type guestsOfHole struct {
	mu     sync.Mutex
	list   []*quic.Conn
	chosen bool
}

func (in *guestsOfHole) enter(q *quic.Conn) bool {
	in.mu.Lock()
	defer in.mu.Unlock()
	in.list = slices.DeleteFunc(in.list, func(o *quic.Conn) bool { return o.Context().Err() != nil })
	if in.chosen || len(in.list) >= maxComing {
		return false
	}
	in.list = append(in.list, q)
	return true
}

// choose ends all others.
func (in *guestsOfHole) choose(q *quic.Conn) bool {
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.chosen || !slices.Contains(in.list, q) {
		return false
	}
	in.chosen = true
	for _, o := range in.list {
		if o != q {
			_ = o.CloseWithError(0x100, "")
		}
	}
	in.list = nil
	return true
}

// knock opens the router of this computer for the other one.
func (h *Hole) knock(ctx context.Context, to []netip.AddrPort) {
	t := time.NewTicker(knockEvery)
	defer t.Stop()
	for range maxKnocks {
		for _, a := range to {
			_, _ = h.quic.WriteTo([]byte{0}, net.UDPAddrFromAddrPort(a)) // no packet of QUIC starts like this
		}
		select {
		case <-t.C:
		case <-ctx.Done():
			return
		}
	}
}

// Port is the one on this computer. Behind a router, it is another one on the internet.
func (h *Hole) Port() int { return h.udp.LocalAddr().(*net.UDPAddr).Port }
