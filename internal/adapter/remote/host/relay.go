package host

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"foxterm/internal/usecase/guests"
	"foxterm/protocol/api"
)

// Relays keeps a connection to the relay of each organization whose members may connect over the internet. This computer
// calls out, so it needs no open port for that. What comes back goes through the gate for guests.
type Relays struct {
	cfg RelaysConfig

	mu     sync.Mutex
	list   map[guests.Place]*relayLink
	closed bool
	work   sync.WaitGroup
}

type RelaysConfig struct {
	// Dial opens a connection at one of the paths of the relay, as this computer. join is the code of a client, or empty.
	Dial func(ctx context.Context, p guests.Place, path, join string) (net.Conn, error)
	// Serve takes a connection that came through the relay of an organization, and returns once it or the context has ended.
	Serve    func(context.Context, net.Conn, guests.Place)
	OnChange func()
}

type relayLink struct {
	stop    context.CancelFunc
	online  bool
	problem string
	none    bool // the server has no relay
}

// RelayState is what the window shows about one organization.
type RelayState struct {
	guests.Place
	Online  bool   `json:"online"`
	Problem string `json:"problem"`
	// NoRelay means that the server has none.
	NoRelay bool `json:"noRelay"`
}

const (
	// maxJoining is how many clients can come at the same time. The relay lets fewer of them wait.
	maxJoining = 40
	joinTime   = 10 * time.Second
	maxCode    = 100
)

// relayRetry is the time between attempts. The last one repeats. It is shorter in tests.
var relayRetry = []time.Duration{time.Second, 2 * time.Second, 5 * time.Second, 15 * time.Second}

// ErrNoRelay is what Dial returns if the server of an organization has no relay. That is no problem: the computers in the same
// network and in a VPN do not need it.
var ErrNoRelay = errors.New("the server has no relay")

// noRelayRetry is for a server that gets one.
const noRelayRetry = 10 * time.Minute

func NewRelays(cfg RelaysConfig) *Relays {
	return &Relays{cfg: cfg, list: map[guests.Place]*relayLink{}}
}

// Set says for which organizations. The connections of the others end at once, with everybody who came through them.
func (r *Relays) Set(places []guests.Place) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	want := map[guests.Place]bool{}
	for _, p := range places {
		want[p] = true
		if r.list[p] == nil {
			ctx, stop := context.WithCancel(context.Background())
			l := &relayLink{stop: stop}
			r.list[p] = l
			r.work.Go(func() { r.keep(ctx, p, l) })
		}
	}
	for p, l := range r.list {
		if !want[p] {
			l.stop()
			delete(r.list, p)
		}
	}
}

// Close ends all of them, and waits until they have.
func (r *Relays) Close() {
	r.Set(nil)
	r.mu.Lock()
	r.closed = true
	r.mu.Unlock()
	r.work.Wait()
}

func (r *Relays) State() []RelayState {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []RelayState{}
	for p, l := range r.list {
		out = append(out, RelayState{Place: p, Online: l.online, Problem: l.problem, NoRelay: l.none})
	}
	return out
}

func (r *Relays) set(l *relayLink, online bool, problem string, none bool) {
	r.mu.Lock()
	changed := l.online != online || l.problem != problem || l.none != none
	l.online, l.problem, l.none = online, problem, none
	r.mu.Unlock()
	if changed {
		r.cfg.OnChange()
	}
}

func (r *Relays) keep(ctx context.Context, p guests.Place, l *relayLink) {
	defer l.stop()
	var joined sync.WaitGroup
	defer joined.Wait()
	for attempt := 0; ctx.Err() == nil; attempt++ {
		online, err := r.wait(ctx, p, l, &joined)
		if ctx.Err() != nil {
			return
		}
		if online {
			attempt = 0
		}
		problem := "The connection was lost."
		if err != nil {
			problem = err.Error()
		}
		again := relayRetry[min(attempt, len(relayRetry)-1)]
		none := errors.Is(err, ErrNoRelay)
		if none {
			problem, again = "", noRelayRetry
		}
		r.set(l, false, problem, none)
		select {
		case <-time.After(again):
		case <-ctx.Done():
		}
	}
}

// wait is connected to the relay until something ends that, and gets every client that waits there.
func (r *Relays) wait(ctx context.Context, p guests.Place, l *relayLink, joined *sync.WaitGroup) (online bool, err error) {
	open, cancel := context.WithTimeout(ctx, joinTime)
	c, err := r.cfg.Dial(open, p, api.PathRelayHost, "")
	cancel()
	if err != nil {
		return false, err
	}
	defer c.Close()
	defer context.AfterFunc(ctx, func() { c.Close() })()
	over := make(chan struct{})
	defer close(over)
	go func() {
		t := time.NewTicker(api.RelayBeat)
		defer t.Stop()
		for {
			_ = c.SetWriteDeadline(time.Now().Add(api.RelayDead))
			if _, err := io.WriteString(c, "\n"); err != nil {
				c.Close()
				return
			}
			select {
			case <-t.C:
			case <-over:
				return
			}
		}
	}()
	// The relay is not trusted with more than this either: it can neither fill the memory nor make this computer open
	// connections without end.
	lines := bufio.NewReaderSize(c, 2*maxCode)
	free := make(chan struct{}, maxJoining)
	for {
		_ = c.SetReadDeadline(time.Now().Add(api.RelayDead))
		line, err := lines.ReadSlice('\n')
		if err != nil {
			return online, nil
		}
		if !online {
			online = true
			r.set(l, true, "", false)
		}
		code := strings.TrimSpace(string(line))
		if code == "" || len(code) > maxCode {
			continue
		}
		select {
		case free <- struct{}{}:
		default:
			continue
		}
		joined.Go(func() {
			defer func() { <-free }()
			r.join(ctx, p, code)
		})
	}
}

func (r *Relays) join(ctx context.Context, p guests.Place, code string) {
	open, cancel := context.WithTimeout(ctx, joinTime)
	c, err := r.cfg.Dial(open, p, api.PathRelayJoin, code)
	cancel()
	if err != nil {
		return // the client has left, or tries again
	}
	defer c.Close()
	defer context.AfterFunc(ctx, func() { c.Close() })()
	r.cfg.Serve(ctx, c, p)
}
