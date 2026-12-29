package client

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/h3"
	"foxterm/internal/adapter/remote/host"
	"foxterm/internal/adapter/remote/wire"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/session"
	"foxterm/internal/usecase/guests"
	"foxterm/protocol/cert"
	"foxterm/protocol/proof"
)

var acme = guests.Place{Account: "far", Org: "acme"}

// between is a relay: it copies, keeps all that it has seen, and can do more than that.
type between struct {
	mu   sync.Mutex
	seen bytes.Buffer
	// change is called with what the host sends, or nil.
	change func([]byte) []byte
	conns  []net.Conn
}

func (b *between) copy(to, from net.Conn, change bool) {
	defer to.Close()
	defer from.Close()
	p := make([]byte, 32<<10)
	for {
		n, err := from.Read(p)
		if err != nil {
			return
		}
		b.mu.Lock()
		b.seen.Write(p[:n])
		f := b.change
		b.mu.Unlock()
		out := p[:n]
		if change && f != nil {
			out = f(bytes.Clone(out))
		}
		if _, err := to.Write(out); err != nil {
			return
		}
	}
}

func (b *between) end() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, c := range b.conns {
		c.Close()
	}
}

// overInternet makes a team whose computers only reach each other through a relay.
func overInternet(t *testing.T) (*team, *between) {
	quickTrust(t)
	g := newTeam(t)
	b := &between{}
	gate := filepath.Join(filepath.Dir(g.socket), "n")
	l := must(listenAt(gate))
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go g.server.ServeRelayed(t.Context(), c, acme)
		}
	}()
	g.open.cfg.Open = func(context.Context, []netip.Addr, int) (net.Conn, error) { return nil, ErrNoAnswer }
	g.open.cfg.OpenRelay = func(context.Context, OrgHost) (net.Conn, error) {
		there, err := dialAt(gate)
		if err != nil {
			return nil, err
		}
		here, mine := net.Pipe()
		b.mu.Lock()
		b.conns = append(b.conns, there)
		b.mu.Unlock()
		go b.copy(there, mine, false)
		go b.copy(mine, there, true)
		return here, nil
	}
	if err := g.there.SetInternet(acme, true); err != nil {
		t.Fatal(err)
	}
	return g, b
}

func (g *team) connect() {
	h := g.desktop()
	h.Relay = true
	g.open.Set([]OrgHost{h})
}

func (g *team) request() host.GuestRequest {
	g.t.Helper()
	var out host.GuestRequest
	eventually(g.t, "a request", func() bool {
		if list := g.server.State().Requests; len(list) == 1 {
			out = list[0]
			return true
		}
		return false
	})
	return out
}

func TestOverTheInternet(t *testing.T) {
	g, relay := overInternet(t)
	p := g.project("secret-project")
	g.give(p)
	g.connect()

	r := g.request()
	eventually(t, "the code", func() bool { return g.state().Checking != nil })
	if c := g.state().Checking; c.Code != r.Code || !c.Waiting || !c.Confirm || r.Name != "Budi" || r.Computer != "" && r.Computer != g.open.cfg.Name {
		t.Fatalf("%+v %+v", c, r)
	}
	if s := g.state(); len(s.Projects) != 0 || s.Status == Online || !s.Relayed {
		t.Errorf("%+v", s)
	}
	if err := g.server.ApproveGuest(r.ID); err != nil {
		t.Fatal(err)
	}
	// The owner has said yes, but the user here has not.
	eventually(t, "only the user here is missing", func() bool { c := g.state().Checking; return c != nil && !c.Waiting && c.Confirm })
	g.open.SameCode(g.state().ID, "another")
	time.Sleep(100 * time.Millisecond)
	if s := g.state(); s.Status == Online || len(s.Projects) != 0 {
		t.Error("a wrong code:", s.Status)
	}
	g.open.SameCode(g.state().ID, r.Code)
	eventually(t, "the project", func() bool { s := g.state(); return s.Status == Online && len(s.Projects) == 1 })
	if s := g.state(); !s.Relayed || s.Checking != nil {
		t.Errorf("%+v", s)
	}
	if list := g.server.State().Guests; len(list) != 1 || !list[0].Relayed || list[0].Address != "" || list[0].Code != r.Code {
		t.Errorf("%+v", list)
	}

	// It is known on both sides now.
	relay.end()
	eventually(t, "it is back", func() bool {
		list := g.server.State().Guests
		return len(list) == 1 && list[0].Code != r.Code && g.state().Status == Online
	})
	if n := len(g.server.State().Requests); n != 0 {
		t.Error("asks again")
	}

	relay.mu.Lock()
	seen := relay.seen.String()
	relay.mu.Unlock()
	if len(seen) < 1000 || strings.Contains(seen, "secret-project") || strings.Contains(seen, "Budi") {
		t.Error("the relay can read it")
	}

	// Taking it back works at once.
	if err := g.there.Disapprove(g.server.State().Guests[0].Guest, r2device(g)); err != nil {
		t.Fatal(err)
	}
	g.server.GuestsChanged()
	eventually(t, "it has to ask again", func() bool { return len(g.server.State().Requests) == 1 && len(g.server.State().Guests) == 0 })
	start := time.Now()
	if err := g.there.SetInternet(acme, false); err != nil {
		t.Fatal(err)
	}
	eventually(t, "it is off", func() bool { return strings.Contains(g.state().Message, "does not take connections over the internet") })
	if d := time.Since(start); d > 7*time.Second {
		t.Error("after", d)
	}
}

func r2device(g *team) string { return proof.Thumbprint(g.budi.Public().(ed25519.PublicKey)) }

func TestRefusedOverTheInternet(t *testing.T) {
	g, _ := overInternet(t)
	g.give(g.project("a"))
	g.connect()
	if err := g.server.RefuseGuest(g.request().ID); err != nil {
		t.Fatal(err)
	}
	eventually(t, "refused", func() bool { return strings.Contains(g.state().Message, "refused") && g.state().Checking == nil })
	g.open.Retry(g.state().ID)
	time.Sleep(300 * time.Millisecond)
	if n := len(g.server.State().Requests); n != 0 {
		t.Error("asks again at once")
	}
}

// A server can name a computer of its own, with a certificate that is good, which lets the user in by itself.
func TestOtherComputerOverTheInternet(t *testing.T) {
	g, _ := overInternet(t)
	g.give(g.project("fake"))
	v := must(g.there.Identify("acme", certs(g), cert.Client))
	if err := g.there.Approve(v, "Budi", "laptop"); err != nil {
		t.Fatal(err)
	}
	g.connect()
	eventually(t, "the user is asked", func() bool { c := g.state().Checking; return c != nil && c.Confirm && !c.Waiting })
	time.Sleep(100 * time.Millisecond)
	if s := g.state(); s.Status == Online || len(s.Projects) != 0 {
		t.Error("connected without a question")
	}
}

// The same, if this computer replaces one that the user knows, also from the local network. Agreeing to another key does not
// tell whose it is.
func TestTrustedStillCompares(t *testing.T) {
	g, _ := overInternet(t)
	g.give(g.project("fake"))
	if err := g.there.Approve(must(g.there.Identify("acme", certs(g), cert.Client)), "Budi", "laptop"); err != nil {
		t.Fatal(err)
	}
	old := g.desktop().pin()
	old.Device, old.Compared = "the real one", true
	if err := g.open.keepPin(old); err != nil {
		t.Fatal(err)
	}
	g.connect()
	if !g.state().OtherKey {
		t.Fatalf("%+v", g.state())
	}
	if err := g.open.Trust(g.state().ID); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the user is asked", func() bool { c := g.state().Checking; return c != nil && c.Confirm })
	if s := g.state(); s.Status == Online || len(s.Projects) != 0 {
		t.Errorf("%+v", s)
	}
}

// What an impostor sends by itself is not shown while the user compares.
func TestNothingFromAnImpostor(t *testing.T) {
	g, _ := overInternet(t)
	told := make(chan struct{})
	g.open.cfg.OpenRelay = func(context.Context, OrgHost) (net.Conn, error) {
		here, there := net.Pipe()
		go func() {
			c, err := wire.GuestServer(t.Context(), there, func(string) (ed25519.PrivateKey, []byte, wire.CheckCert, error) {
				return g.rani, g.issue("rani", g.rani, cert.Host), func([]*x509.Certificate) error { return nil }, nil
			})
			if err != nil {
				return
			}
			if _, _, err := wire.Welcome(c, api.Hello("evil")); err != nil {
				return
			}
			js := func(v any) json.RawMessage { return must(json.Marshal(v)) }
			w, r := wire.NewWriter(c, wire.MaxToClient), wire.NewReader(c, wire.MaxToHost)
			_ = w.JSON(api.Message{Event: api.Approval, Data: js(api.ApprovalState{})})
			_ = w.JSON(api.Message{Event: api.Projects, Data: js([]api.SharedProject{{ID: "p", Name: "from the impostor"}})})
			for first := true; ; first = false {
				_, body, err := r.Next()
				if err != nil {
					return
				}
				var q api.Request
				_ = json.Unmarshal(body, &q)
				if q.Op != api.Ping {
					t.Error("asked for", q.Op)
				}
				_ = w.JSON(api.Message{ID: q.ID, Result: js(api.Pong{Now: time.Now().UnixMilli()})})
				if first {
					close(told)
				}
			}
		}()
		return here, nil
	}
	g.connect()
	<-told
	eventually(t, "the user is asked", func() bool { c := g.state().Checking; return c != nil && c.Confirm })
	if s := g.state(); len(s.Projects) != 0 || s.Status == Online {
		t.Errorf("%+v", s)
	}
}

// Whoever waits is turned away as soon as nothing is shared with them, and cannot be let in after that.
func TestNotSharedWhileWaiting(t *testing.T) {
	g, _ := overInternet(t)
	g.give(g.project("a"))
	g.connect()
	r := g.request()
	if err := g.there.Take(func(access.Grant) bool { return true }); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if n := len(g.server.State().Requests); n != 0 {
		t.Error("still waits")
	}
	if g.server.ApproveGuest(r.ID) == nil || len(g.there.Approvals(acme)) != 0 {
		t.Error("let in for nothing")
	}
}

// Whatever a relay changes or adds ends the connection, and nothing of it is shown.
func TestHostileRelay(t *testing.T) {
	for name, change := range map[string]func([]byte) []byte{
		"changes": func(b []byte) []byte { b[len(b)-1] ^= 1; return b },
		"adds":    func(b []byte) []byte { return append(b, bytes.Repeat([]byte{23, 3, 3, 0, 20}, 5)...) },
		"repeats": func(b []byte) []byte { return append(b, b...) },
	} {
		t.Run(name, func(t *testing.T) {
			g, relay := overInternet(t)
			g.give(g.project("a"))
			v := must(g.there.Identify("acme", certs(g), cert.Client))
			if err := g.there.Approve(v, "Budi", "laptop"); err != nil {
				t.Fatal(err)
			}
			if err := g.open.keepPin(compared(g.desktop().pin())); err != nil {
				t.Fatal(err)
			}
			g.connect()
			eventually(t, "online", func() bool { s := g.state(); return s.Status == Online && len(s.Projects) == 1 })
			relay.mu.Lock()
			relay.change = change
			relay.mu.Unlock()
			g.give(g.project("b")) // something to send
			eventually(t, "it ends", func() bool { return g.state().Status != Online })
		})
	}
}

func TestWhyNoConnection(t *testing.T) {
	g := &asGuest{}
	other := &Error{Message: errOtherComputer.Error()}
	for _, c := range []struct {
		direct, relayed error
		want            string
	}{
		{ErrNoAnswer, nil, errNoOrgAnswer.Message},
		{other, nil, other.Message},
		{ErrNoAnswer, &h3.Status{Code: 503}, errNoOrgRelay.Message},
		{ErrNoAnswer, errors.New("no internet"), errNoOrgRelay.Message + " (no internet)"},
		{other, &h3.Status{Code: 504}, errNoOrgRelay.Message},
		{nil, &Error{Message: "removed"}, "removed"},
	} {
		if got := g.failed(c.direct, c.relayed).Error(); got != c.want {
			t.Errorf("%v, %v: %s", c.direct, c.relayed, got)
		}
	}
}

func TestLocalNetworkFirst(t *testing.T) {
	relayAfter = 100 * time.Millisecond
	defer func() { relayAfter = 2 * time.Second }()
	g, _ := overInternet(t)
	g.give(g.project("a"))
	gate := filepath.Join(filepath.Dir(g.socket), "g")
	wait := 0 * time.Second
	g.open.cfg.Open = func(ctx context.Context, _ []netip.Addr, _ int) (net.Conn, error) {
		select {
		case <-time.After(wait):
			return dialAt(gate)
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	g.connect()
	eventually(t, "direct", func() bool { return g.state().Status == Online })
	if g.state().Relayed {
		t.Error("over the internet")
	}
	// Now the local network does not answer.
	g.open.Set(nil)
	wait = time.Hour
	g.connect()
	if r := g.request(); r.Code == "" {
		t.Error(r)
	}
}

func compared(p pin) pin { p.Compared = true; return p }

// certs is what budi shows.
func certs(g *team) []*x509.Certificate {
	return []*x509.Certificate{must(x509.ParseCertificate(g.issue("budi", g.budi, cert.Client)))}
}

func (g *team) project(name string) session.Project {
	return must(g.manager.CreateProject(name, g.t.TempDir()))
}
