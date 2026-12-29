package relay

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/quic-go/quic-go/http3"

	"foxterm/protocol/api"
	"foxterm/protocol/proof"
	"foxterm/server/internal/limit"
)

const (
	// writeTime is how long somebody may take to read what waits, and idleTime how long a connection may say nothing. The
	// computers send something every few seconds.
	writeTime = 30 * time.Second
	idleTime  = 2 * time.Minute
	askTime   = 5 * time.Second

	maxHosts   = 2  // connections of one host, which can come back before the relay knows that it was gone
	maxWaiting = 8  // clients that wait for one host
	maxAwaits  = 4  // of them, from one client
	maxOf      = 32 // connections to one host
	maxFrom    = 8  // of them, from one client, also those that wait: terminals, ports, an editor, and the screen each have one
	maxOrg     = 1000
	maxAll     = 5000
	piece      = 32 << 10
)

// These are shorter in tests.
var (
	checkEvery = 3 * time.Second
	joinTime   = 10 * time.Second // for the host to come for a client
	// blind is how long the relay goes on without an answer of the API.
	blind = 30 * time.Second
)

type Options struct {
	// URL is what the relay is called from outside. Proofs are checked against it.
	URL     string
	Secret  Secret
	Proxies []netip.Prefix
	// Ask is the API.
	Ask func(context.Context, Check) (Checked, error)
	// Rate is how many bytes an organization may send in a second, or 0.
	Rate int64
	Log  *slog.Logger
}

// Relay answers the paths of api.PathRelayHost and the others.
type Relay struct {
	o         Options
	strangers *limit.Limiter // by address
	devices   *limit.Limiter
	places    *limit.Limiter // the same for PathRelayAddress
	seen      *limit.Seen

	mu      sync.Mutex
	links   map[*link]bool
	hosts   map[Pair][]*host
	waiting map[string]*waiter
	orgs    map[string]*org
	checked time.Time // when the API has answered last
}

// link is anything that has to end when the API says so.
type link struct {
	Pair
	end func()
}

type host struct{ calls chan string }

type waiter struct {
	Pair
	joined chan stream
}

// org is what the connections of an organization share.
type org struct {
	users  int
	copied atomic.Int64
	pace   *pace
}

func New(o Options) *Relay {
	return &Relay{o: o, strangers: limit.New(120, 5), devices: limit.New(60, 5), places: limit.New(20, 1), seen: limit.NewSeen(2*proof.Age + time.Minute),
		links: map[*link]bool{}, hosts: map[Pair][]*host{}, waiting: map[string]*waiter{}, orgs: map[string]*org{}, checked: time.Now()}
}

func (r *Relay) ServeHTTP(w http.ResponseWriter, q *http.Request) {
	if q.URL.Path == "/health" {
		return
	}
	if !r.strangers.Allow(limit.From(q, r.o.Proxies), time.Now()) {
		http.Error(w, "Too many requests.", http.StatusTooManyRequests)
		return
	}
	serve := map[string]func(http.ResponseWriter, *http.Request, Pair){
		api.PathRelayHost: r.host, api.PathRelayJoin: r.join, api.PathRelayClient: r.client, api.PathRelayAddress: r.address,
	}[q.URL.Path]
	if serve == nil || q.Method != http.MethodPost {
		http.NotFound(w, q)
		return
	}
	p, err := r.who(q)
	if err != nil || q.URL.Path != api.PathRelayAddress && (p.Client != "") != (q.URL.Path == api.PathRelayClient) {
		http.Error(w, "Ask for another ticket.", http.StatusUnauthorized)
		return
	}
	allowed := r.devices
	if q.URL.Path == api.PathRelayAddress {
		allowed = r.places // others can have a host ask for it, which must not keep anybody from joining
	}
	if !allowed.Allow(p.device(), time.Now()) {
		http.Error(w, "Too many requests.", http.StatusTooManyRequests)
		return
	}
	if err := possible(w, q); err != nil {
		http.Error(w, err.Error(), http.StatusUpgradeRequired)
		return
	}
	// The ticket is good for a minute, and somebody can have been removed since. Without this, they could come back again and
	// again until it is over.
	ctx, cancel := context.WithTimeout(q.Context(), askTime)
	now, err := r.o.Ask(ctx, Check{Pairs: []Pair{p}})
	cancel()
	if err != nil {
		http.Error(w, "The server does not answer.", http.StatusBadGateway)
		return
	} else if len(now.End) > 0 {
		http.Error(w, "Ask for another ticket.", http.StatusUnauthorized)
		return
	}
	serve(w, q, p)
}

// address says where the packets of a computer come from. Over HTTPS, that would not help it.
func (r *Relay) address(w http.ResponseWriter, q *http.Request, _ Pair) {
	if _, ok := w.(http3.HTTPStreamer); !ok {
		http.Error(w, "This needs HTTP/3.", http.StatusUpgradeRequired)
		return
	}
	w.Header().Set(api.HeaderAddress, q.RemoteAddr)
}

// who returns what the ticket of a request is for. Only the computer with the key in it can use it, and each proof once.
func (r *Relay) who(q *http.Request) (Pair, error) {
	now := time.Now()
	text, ok := strings.CutPrefix(q.Header.Get("Authorization"), proof.Scheme+" ")
	if !ok || len(q.Header.Values(proof.Header)) != 1 {
		return Pair{}, errTicket
	}
	p, err := r.o.Secret.open(text, now)
	if err != nil {
		return Pair{}, err
	}
	shown, err := proof.Check(q.Header.Get(proof.Header), q.Method, r.o.URL+q.URL.Path, text, now)
	if err != nil || proof.Thumbprint(shown.Key) != p.device() || !r.seen.First(p.device()+shown.ID, now) {
		return Pair{}, errTicket
	}
	return p, nil
}

// begin counts a connection. leave must be called once it is over, and returns nil if there are too many.
func (r *Relay) begin(p Pair, end func()) (o *org, leave func()) {
	l := &link{p, end}
	r.mu.Lock()
	defer r.mu.Unlock()
	of, from, all := 0, 0, 0
	for x := range r.links {
		if x.Org == p.Org {
			all++
		}
		if x.Pair == p {
			from++
		}
		if x.Org == p.Org && x.Host == p.Host && (x.Client == "") == (p.Client == "") {
			of++
		}
	}
	if len(r.links) >= maxAll || all >= maxOrg || p.Client == "" && of >= maxHosts || p.Client != "" && from >= maxFrom || of >= maxOf {
		return nil, nil
	}
	r.links[l] = true
	if o = r.orgs[p.Org]; o == nil {
		o = &org{pace: newPace(r.o.Rate)}
		r.orgs[p.Org] = o
	}
	o.users++
	return o, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		delete(r.links, l)
		o.users-- // check forgets the organization, once it has told how much was copied
	}
}

// host keeps the connection that a host is told on about clients.
func (r *Relay) host(w http.ResponseWriter, q *http.Request, p Pair) {
	s, err := accept(w, q)
	if err != nil {
		return
	}
	defer s.end()
	_, leave := r.begin(p, s.end)
	if leave == nil {
		return
	}
	defer leave()
	me := &host{calls: make(chan string, maxWaiting)}
	r.mu.Lock()
	r.hosts[p] = append(r.hosts[p], me)
	r.mu.Unlock()
	defer func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		var rest []*host
		for _, h := range r.hosts[p] {
			if h != me {
				rest = append(rest, h)
			}
		}
		if r.hosts[p] = rest; len(rest) == 0 {
			delete(r.hosts, p)
		}
	}()
	gone := make(chan struct{})
	go func() {
		defer close(gone)
		b := make([]byte, 64)
		for {
			_ = s.SetReadDeadline(time.Now().Add(api.RelayDead))
			if _, err := s.Read(b); err != nil {
				return
			}
		}
	}()
	t := time.NewTicker(api.RelayBeat)
	defer t.Stop()
	line := ""
	for {
		_ = s.SetWriteDeadline(time.Now().Add(api.RelayDead))
		if _, err := io.WriteString(s, line+"\n"); err != nil {
			break
		}
		select {
		case line = <-me.calls:
			continue
		case <-t.C:
			line = ""
			continue
		case <-gone:
		}
		break
	}
	s.end()
	<-gone
}

// client waits for the host, and copies until one of them ends.
func (r *Relay) client(w http.ResponseWriter, q *http.Request, p Pair) {
	code := rand.Text()
	me := &waiter{p, make(chan stream, 1)}
	to := Pair{Org: p.Org, Host: p.Host}
	r.mu.Lock()
	n, mine := 0, 0
	for _, x := range r.waiting {
		if x.Org == p.Org && x.Host == p.Host {
			n++
		}
		if x.Pair == p {
			mine++
		}
	}
	awaits := mine
	for l := range r.links {
		if l.Pair == p {
			mine++
		}
	}
	if mine >= maxFrom || awaits >= maxAwaits { // or one client could keep all others away
		r.mu.Unlock()
		http.Error(w, "Too many connections.", http.StatusTooManyRequests)
		return
	}
	list := r.hosts[to]
	if len(list) == 0 || n >= maxWaiting {
		r.mu.Unlock()
		http.Error(w, "The other computer is not connected to the relay.", http.StatusServiceUnavailable)
		return
	}
	r.waiting[code] = me
	for _, h := range list { // one of them can be gone already
		select {
		case h.calls <- code:
		default:
		}
	}
	r.mu.Unlock()
	var there stream
	t := time.NewTimer(joinTime)
	defer t.Stop()
	select {
	case there = <-me.joined:
	case <-t.C:
	case <-q.Context().Done():
	}
	r.mu.Lock()
	delete(r.waiting, code)
	r.mu.Unlock()
	if there == nil {
		select { // at the last moment
		case there = <-me.joined:
		default:
			http.Error(w, "The other computer does not answer.", http.StatusGatewayTimeout)
			return
		}
	}
	defer there.end()
	here, err := accept(w, q)
	if err != nil {
		return
	}
	defer here.end()
	o, leave := r.begin(p, func() { here.end(); there.end() })
	if leave == nil {
		return
	}
	defer leave()
	var both sync.WaitGroup
	both.Go(func() { carry(there, here, o) })
	both.Go(func() { carry(here, there, o) })
	both.Wait()
}

// join is the host, which comes for a client.
func (r *Relay) join(w http.ResponseWriter, q *http.Request, p Pair) {
	code := q.Header.Get(api.HeaderJoin)
	r.mu.Lock()
	x := r.waiting[code]
	if x != nil && (x.Org != p.Org || x.Host != p.Host) {
		x = nil // a code of somebody else
	}
	if x != nil {
		delete(r.waiting, code)
	}
	r.mu.Unlock()
	if x == nil {
		http.Error(w, "Nobody waits for this anymore.", http.StatusNotFound)
		return
	}
	s, err := accept(w, q)
	if err != nil {
		return
	}
	over := make(chan struct{})
	x.joined <- &joined{stream: s, over: over}
	select {
	case <-over:
	case <-time.After(joinTime + time.Second):
		// The client may have left before it took this. If it is there, it goes on.
		select {
		case y := <-x.joined:
			y.end()
		default:
			<-over
		}
	}
}

type joined struct {
	stream
	once sync.Once
	over chan struct{}
}

func (j *joined) end() { j.stream.end(); j.once.Do(func() { close(j.over) }) }

var pieces = sync.Pool{New: func() any { b := make([]byte, piece); return &b }}

func carry(to, from stream, o *org) {
	defer to.end()
	defer from.end()
	b := pieces.Get().(*[]byte)
	defer pieces.Put(b)
	for {
		_ = from.SetReadDeadline(time.Now().Add(idleTime))
		n, err := from.Read(*b)
		if n > 0 {
			o.copied.Add(int64(n))
			o.pace.wait(n)
			_ = to.SetWriteDeadline(time.Now().Add(writeTime))
			if _, err := to.Write((*b)[:n]); err != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

// Run asks the API again and again which connections have to end, until ctx does. Then all of them end.
func (r *Relay) Run(ctx context.Context) {
	defer r.endAll()
	t := time.NewTicker(checkEvery)
	defer t.Stop()
	quiet := false
	for {
		select {
		case <-t.C:
		case <-ctx.Done():
			return
		}
		err := r.check(ctx)
		if err != nil && !quiet && ctx.Err() == nil {
			r.o.Log.Error("the API does not answer", "error", err)
		} else if err == nil && quiet {
			r.o.Log.Info("the API answers again")
		}
		quiet = err != nil
		if time.Since(r.checked) > blind {
			r.endAll() // somebody can have been removed meanwhile
		}
	}
}

func (r *Relay) endAll() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for l := range r.links {
		go l.end()
	}
}

func (r *Relay) check(ctx context.Context) error {
	ask := Check{Bytes: map[string]int64{}}
	var links []*link
	r.mu.Lock()
	for l := range r.links {
		links = append(links, l)
		ask.Pairs = append(ask.Pairs, l.Pair)
	}
	for id, o := range r.orgs {
		if n := o.copied.Load(); n > 0 {
			ask.Bytes[id] = n
		} else if o.users == 0 {
			delete(r.orgs, id)
		}
	}
	r.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 2*checkEvery)
	defer cancel()
	began := time.Now()
	got, err := r.o.Ask(ctx, ask)
	if err != nil {
		return err
	}
	for _, i := range got.End {
		if i < 0 || i >= len(links) {
			return errors.New("the API has answered something else")
		}
		go links[i].end()
	}
	r.mu.Lock()
	for id, n := range ask.Bytes {
		if o := r.orgs[id]; o != nil {
			o.copied.Add(-n)
		}
	}
	r.mu.Unlock()
	r.checked = began
	return nil
}

// pace makes everybody in an organization wait for their turn, once they send more than it may.
type pace struct {
	rate float64 // bytes in a second, or 0
	mu   sync.Mutex
	free time.Time // when all that was sent until now would have been sent at this rate
}

func newPace(rate int64) *pace { return &pace{rate: float64(rate)} }

// burst is how far ahead somebody may be, so that short things do not wait.
const burst = time.Second

func (p *pace) wait(n int) {
	if p.rate == 0 {
		return
	}
	p.mu.Lock()
	now := time.Now()
	if p.free.Before(now) {
		p.free = now
	}
	p.free = p.free.Add(time.Duration(float64(n) / p.rate * float64(time.Second)))
	d := p.free.Sub(now) - burst
	p.mu.Unlock()
	if d > 0 {
		time.Sleep(d)
	}
}
