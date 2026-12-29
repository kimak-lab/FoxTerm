// Package limit keeps anybody from using up the server.
package limit

import (
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
)

// Limiter lets each address or device do so much at once, and then so much per second.
type Limiter struct {
	burst, rate float64
	max         int // of addresses to remember

	mu   sync.Mutex
	left map[string]bucket
}

type bucket struct {
	tokens float64
	at     time.Time
}

func New(burst, perSecond float64) *Limiter {
	return &Limiter{burst: burst, rate: perSecond, max: 100_000, left: map[string]bucket{}}
}

func (l *Limiter) Allow(who string, now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	b, ok := l.left[who]
	if !ok {
		if len(l.left) >= l.max {
			l.sweep(now)
		}
		b = bucket{l.burst, now}
	}
	b.tokens = min(l.burst, b.tokens+now.Sub(b.at).Seconds()*l.rate)
	b.at = now
	ok = b.tokens >= 1
	if ok {
		b.tokens--
	}
	l.left[who] = b
	return ok
}

// sweep forgets who has waited long enough. If those are none, it forgets everybody: a flood from so many addresses is
// not stopped by this anyway, and must not fill the memory.
func (l *Limiter) sweep(now time.Time) {
	for k, b := range l.left {
		if b.tokens+now.Sub(b.at).Seconds()*l.rate >= l.burst {
			delete(l.left, k)
		}
	}
	if len(l.left) >= l.max {
		clear(l.left)
	}
}

// From returns who sends a request. Only a proxy of ours may say that it is somebody else.
func From(r *http.Request, proxies []netip.Prefix) string {
	at, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return ""
	}
	ip := at.Addr().Unmap().WithZone("")
	ours := func(ip netip.Addr) bool {
		for _, p := range proxies {
			if p.Contains(ip) {
				return true
			}
		}
		return false
	}
	// The last entry is from the proxy next to us, and the ones before can be made up.
	chain := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(chain) - 1; i >= 0 && ours(ip); i-- {
		next, err := netip.ParseAddr(strings.TrimSpace(chain[i]))
		if err != nil {
			break
		}
		ip = next.Unmap().WithZone("")
	}
	if ip.Is6() { // one customer has at least this many addresses
		p, _ := ip.Prefix(64)
		return p.String()
	}
	return ip.String()
}

// Seen remembers proofs, so that each is good only once.
type Seen struct {
	mu      sync.Mutex
	now     map[string]bool
	before  map[string]bool
	turn    time.Time
	between time.Duration
}

func NewSeen(between time.Duration) *Seen { return &Seen{now: map[string]bool{}, between: between} }

// First says whether this is the first time. It remembers an ID for at least the time between two turns, without looking
// at all of them each time.
func (s *Seen) First(id string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d := now.Sub(s.turn); d >= s.between {
		s.before = s.now
		if d >= 2*s.between {
			s.before = nil
		}
		s.now, s.turn = map[string]bool{}, now
	}
	if s.now[id] || s.before[id] {
		return false
	}
	s.now[id] = true
	return true
}
