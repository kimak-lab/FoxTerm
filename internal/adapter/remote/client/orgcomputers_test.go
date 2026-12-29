package client

import (
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/host"
	"foxterm/internal/domain/access"
	shared "foxterm/internal/domain/screen"
	"foxterm/internal/domain/session"
	localfiles "foxterm/internal/infra/files"
	"foxterm/internal/infra/hostkeys"
	"foxterm/internal/usecase/guests"
	"foxterm/protocol/cert"
	"foxterm/protocol/proof"
	"foxterm/protocol/revocation"
)

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// team is an organization in which rani shares with budi. Both have a list of who is out.
type team struct {
	*app
	key  ed25519.PrivateKey
	root *x509.Certificate

	rani, budi ed25519.PrivateKey
	there      *guests.Store // of rani
	here       *guests.Store // of budi
	open       *OrgComputers
	screen     *screen

	mu    sync.Mutex
	life  time.Duration // of new certificates
	dials int
}

func memberStore(t *testing.T, change func()) *guests.Store {
	v := hostkeys.Vault(filepath.Join(t.TempDir(), "org"))
	must(v.Open())
	return must(guests.Open(guests.Config{Grants: v.File("grants.json"), Known: v.File("known.json"), Met: v.File("met.json"), Internet: v.File("internet.json"), Screens: v.File("screens.json"), OnChange: change}))
}

// screens and noScreens are for the next team, see withScreen.
var (
	screens   shared.System
	noScreens func(guests.Place) bool
	onScreen  func(host.GuestConnection)
)

// hole is the one of the next team, see withHoles.
var hole func(context.Context, guests.Place, []string) ([]string, func(context.Context) (net.Conn, error), error)

func newTeam(t *testing.T) *team {
	t.Helper()
	g := &team{app: newApp(t), key: newKey(t), rani: newKey(t), budi: newKey(t), screen: newScreen(), life: time.Hour}
	g.root = must(cert.NewRoot("acme", g.key, time.Now()))
	g.there, g.here = memberStore(t, func() { g.server.GuestsChanged() }), memberStore(t, func() {})
	g.server.Close()
	g.server = host.New(host.Config{Manager: g.manager, Access: g.access, App: "host", Files: localfiles.System{}, Screen: screens, Sharing: &host.Sharing{Store: g.there, Hole: hole, NoScreens: noScreens, OnScreen: onScreen, Cert: func(string) (ed25519.PrivateKey, []byte, error) {
		return g.rani, g.issue("rani", g.rani, cert.Host), nil
	}}})
	gate := filepath.Join(filepath.Dir(g.socket), "g")
	l := must(listenAt(gate))
	go g.server.ServeGuests(l)
	t.Cleanup(func() { l.Close(); g.server.Close() })
	g.revoke(1, nil)
	v := hostkeys.Vault(filepath.Join(t.TempDir(), "pins"))
	must(v.Open())
	g.open = NewOrgComputers(OrgConfig{App: "client", Members: g.here, Pins: v.File("pins.json"),
		Open: func(context.Context, []netip.Addr, int) (net.Conn, error) {
			g.mu.Lock()
			g.dials++
			g.mu.Unlock()
			return dialAt(gate)
		},
		Cert: func(account, org string) (ed25519.PrivateKey, []byte, error) {
			return g.budi, g.issue("budi", g.budi, cert.Client), nil
		},
		OnOutput: g.screen.add, OnChange: func() {}, OnPresence: func() {}})
	t.Cleanup(g.open.Close)
	return g
}

func (g *team) issue(member string, key ed25519.PrivateKey, side cert.Side) []byte {
	g.mu.Lock()
	defer g.mu.Unlock()
	return must(cert.Issue(g.root, g.key, key.Public().(ed25519.PublicKey), cert.Identity{Org: "acme", Member: member, Generation: 1}, side, time.Now().Add(-10*time.Minute), time.Now().Add(g.life))).Raw
}

func (g *team) revoke(number int64, members map[string]int64) {
	list := must(revocation.Sign(g.key, revocation.List{Org: "acme", Epoch: 1, Number: number, Members: members}))
	for account, s := range map[string]*guests.Store{"far": g.there, "near": g.here} {
		if err := s.Learn(account, "acme", g.root.Raw, nil, list); err != nil {
			g.t.Fatal(err)
		}
	}
}

func (g *team) give(p session.Project) { g.giveAs(p, access.Viewer) }

func (g *team) giveAs(p session.Project, role access.Role) {
	g.t.Helper()
	one := access.Grant{Guest: access.Guest{Account: "far", Org: "acme", Member: "budi"}, Name: "Budi", Role: role, Project: p.ID, Path: p.Path, Expires: time.Now().Add(time.Hour)}
	err := g.there.Give(one)
	if role == access.Full {
		err = g.there.GiveFull(one, "Budi")
	}
	if err != nil {
		g.t.Fatal(err)
	}
}

func (g *team) desktop() OrgHost {
	return OrgHost{Account: "near", Org: "acme", Organization: "Acme", Name: "desktop", Person: "Rani", Member: "rani",
		Device: proof.Thumbprint(g.rani.Public().(ed25519.PublicKey)), Addresses: []string{"8.8.8.8", "192.168.1.5"}, Port: 27443}
}

func (g *team) state() OrgState {
	g.t.Helper()
	list := g.open.List()
	if len(list) != 1 {
		g.t.Fatal(len(list), "computers")
	}
	return list[0]
}

func (g *team) dialed() int { g.mu.Lock(); defer g.mu.Unlock(); return g.dials }

func quickTrust(t *testing.T) {
	old := retryAfter
	retryAfter = []time.Duration{50 * time.Millisecond}
	t.Cleanup(func() { retryAfter = old })
}

func TestWatchSomebodyElse(t *testing.T) {
	quickTrust(t)
	g := newTeam(t)
	g.useFakeShell()
	p := must(g.manager.CreateProject("shop", t.TempDir()))
	other := must(g.manager.CreateProject("secret", t.TempDir()))
	info := must(g.manager.Start(session.StartOptions{ProjectID: p.ID, Kind: session.Shell, Name: "build"}))
	must(g.manager.Start(session.StartOptions{ProjectID: other.ID, Kind: session.Shell, Name: "hidden"}))

	// Without a grant, the reason is there, and nothing else.
	g.open.Set([]OrgHost{g.desktop()})
	eventually(t, "the reason", func() bool { return g.state().Message == access.ErrNotShared.Error() })
	if s := g.state(); s.Status == Online || len(s.Projects) != 0 {
		t.Errorf("%+v", s)
	}
	g.give(p)
	eventually(t, "the project", func() bool { return g.state().Status == Online && len(g.state().Projects) == 1 })
	s := g.state()
	far := s.Projects[0]
	if far.Name != "shop" || far.Path != "" || len(far.Terminals) != 1 || far.Terminals[0].Name != "build" || !strings.HasPrefix(far.ID, s.ID+":") || s.Person != "Rani" {
		t.Errorf("%+v", s)
	}
	terminals := NewTerminals(g.manager, nil, localfiles.System{}, NewComputers(ComputersConfig{}), g.open)
	back := must(terminals.Of(far.Terminals[0].ID))
	at := must(back.Attach(far.Terminals[0].ID))
	if err := g.manager.Input(info.ID, "echo watched-this\r", ""); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the output", func() bool { return g.screen.has(at.Viewer, "watched-this") })

	// Everything else is refused before it leaves this computer.
	v := reflect.ValueOf(back)
	for i := range v.NumMethod() {
		m := v.Type().Method(i)
		if m.Name == "Attach" || m.Name == "Detach" || m.Name == "Resize" || m.Name == "FilesExist" {
			continue
		}
		args := []reflect.Value{}
		for j := 1; j < m.Type.NumIn(); j++ {
			args = append(args, reflect.Zero(m.Type.In(j)))
		}
		out := v.Method(i).Call(args)
		if err, _ := out[len(out)-1].Interface().(error); !errors.Is(err, ErrViewOnly) && !errors.Is(err, errNotAllowed) {
			t.Errorf("%s: %v", m.Name, err)
		}
	}
	// Also if something here asked for it anyway, the other computer says no.
	c := g.open.all()[0].client
	if err := c.Input(far.Terminals[0].ID, at.Viewer, "rm", ""); err == nil {
		t.Error("typed into the terminal of somebody else")
	}

	start := time.Now()
	if err := g.there.Take(func(access.Grant) bool { return true }); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the end", func() bool { return g.state().Status != Online })
	if took := time.Since(start); took > time.Second {
		t.Error("it took", took)
	}
}

func TestWorkWithSomebodyElse(t *testing.T) {
	quickTrust(t)
	g := newTeam(t)
	g.useFakeShell()
	p, watched := must(g.manager.CreateProject("shop", t.TempDir())), must(g.manager.CreateProject("blog", t.TempDir()))
	must(g.manager.Start(session.StartOptions{ProjectID: p.ID, Kind: session.Claude, Name: "cli"}))
	must(g.manager.Start(session.StartOptions{ProjectID: watched.ID, Kind: session.Claude, Name: "other"}))
	g.give(watched)
	g.giveAs(p, access.Proposer)
	g.open.Set([]OrgHost{g.desktop()})
	eventually(t, "the projects", func() bool { return g.state().Status == Online && len(g.state().Projects) == 2 })
	s := g.state()
	at := func(name string) (session.Project, session.Info) {
		for _, one := range g.state().Projects {
			if one.Name == name && len(one.Terminals) > 0 {
				return one, one.Terminals[0]
			}
		}
		t.Fatal(name, "is not there")
		return session.Project{}, session.Info{}
	}
	shop, cli := at("shop")
	_, other := at("blog")
	if s.Roles[shop.ID] != access.Proposer || len(s.Roles) != 2 || s.Checking != nil {
		t.Errorf("%+v", s)
	}
	drafts := must(g.open.Drafts(s.ID))
	if _, err := drafts.OpenDraft(api.DraftOpenArgs{Terminal: other.ID}); !errors.Is(err, errNoProposals) {
		t.Error("a draft where the user may only watch:", err)
	}
	d := must(drafts.OpenDraft(api.DraftOpenArgs{Terminal: cli.ID}))
	if err := drafts.PushDraft(api.DraftPushArgs{Terminal: cli.ID, Draft: d.Draft, Client: d.Client, Changes: []json.RawMessage{[]byte(`[[0,"fix it"]]`)}}); err != nil {
		t.Fatal(err)
	}
	if err := drafts.AskDraft(api.DraftAskArgs{Terminal: cli.ID, Draft: d.Draft}); err != nil {
		t.Error(err)
	}
	if err := drafts.SendDraft(api.DraftSendArgs{Terminal: cli.ID, Draft: d.Draft, Version: 1, Text: "fix it"}); !errors.Is(err, errNotAllowed) {
		t.Error("a proposer sends:", err)
	}

	// Full access only comes once both have compared the code, also in the same network.
	g.giveAs(p, access.Full)
	r := g.request()
	if !r.Full || r.Relayed {
		t.Errorf("%+v", r)
	}
	eventually(t, "the code", func() bool { c := g.state().Checking; return c != nil && c.Code == r.Code && c.Waiting && c.Confirm })
	if err := g.server.ApproveGuest(r.ID); err != nil {
		t.Fatal(err)
	}
	g.open.SameCode(s.ID, r.Code)
	eventually(t, "full access", func() bool { s := g.state(); return s.Status == Online && s.Roles[shop.ID] == access.Full })
	back := must(g.open.Get(s.ID))
	started := must(back.Start(session.StartOptions{ProjectID: shop.ID, Kind: session.Shell, Name: "build"}))
	eventually(t, "the new terminal", func() bool {
		return slices.ContainsFunc(at0(g, "shop").Terminals, func(i session.Info) bool { return i.ID == started.ID })
	})
	seen := must(back.Attach(started.ID))
	if err := back.Input(started.ID, seen.Viewer, "echo typed''there\r", ""); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the output", func() bool { return g.screen.has(seen.Viewer, "typedthere") })
	if err := back.Remove(other.ID); !errors.Is(err, errNotAllowed) {
		t.Error("closes a terminal where the user may only watch:", err)
	}
	// The next connection does not ask again.
	g.server.GuestsChanged()
	for _, one := range g.open.all() {
		one.client.mu.Lock()
		l := one.client.link
		one.client.mu.Unlock()
		l.close(errLost)
	}
	eventually(t, "it is back", func() bool { return g.state().Status == Online })
	if n := len(g.server.State().Requests); n != 0 {
		t.Error("asks again")
	}
}

func at0(g *team, name string) session.Project {
	list := g.state().Projects
	if i := slices.IndexFunc(list, func(p session.Project) bool { return p.Name == name }); i >= 0 {
		return list[i]
	}
	return session.Project{}
}

func TestOnlyTheRightComputer(t *testing.T) {
	quickTrust(t)
	g := newTeam(t)
	p := must(g.manager.CreateProject("shop", t.TempDir()))
	g.give(p)
	// A computer of the same organization answers, whose certificate is good, but it is another one.
	h := g.desktop()
	h.Device = proof.Thumbprint(newKey(t).Public().(ed25519.PublicKey))
	g.open.Set([]OrgHost{h})
	eventually(t, "another key", func() bool { return g.state().Message == errOtherComputer.Error() })
	h = g.desktop()
	h.Member = "sari"
	g.open.Set([]OrgHost{h})
	eventually(t, "another person", func() bool { return g.state().Message == errOtherComputer.Error() })

	g.open.Set([]OrgHost{g.desktop()})
	eventually(t, "the right one", func() bool { return g.state().Status == Online })
	// Later, the server names a computer with the same name and another key. Nothing connects before the user has agreed.
	before := g.dialed()
	h = g.desktop()
	h.Device = proof.Thumbprint(newKey(t).Public().(ed25519.PublicKey))
	g.open.Set([]OrgHost{h})
	if s := g.state(); !s.OtherKey || s.Status != Stopped || !strings.Contains(s.Message, "different key") {
		t.Errorf("%+v", s)
	}
	if _, err := g.open.Get(g.state().ID); err == nil {
		t.Error("it can be used")
	}
	time.Sleep(200 * time.Millisecond)
	if g.dialed() != before {
		t.Error("connected to a computer with another key")
	}
	if err := g.open.Trust(g.state().ID); err != nil {
		t.Fatal(err)
	}
	if g.state().OtherKey {
		t.Error("still asks")
	}
	// Both are known now.
	g.open.Set([]OrgHost{g.desktop()})
	eventually(t, "the first again", func() bool { return g.state().Status == Online })
}

// The server can say any address, and this computer only goes where it goes anyway.
func TestAddressesOfOrgHost(t *testing.T) {
	var got []netip.Addr
	o := NewOrgComputers(OrgConfig{Cert: func(string, string) (ed25519.PrivateKey, []byte, error) { return nil, nil, nil },
		Open: func(_ context.Context, to []netip.Addr, _ int) (net.Conn, error) { got = to; return nil, ErrNoAnswer }})
	h := OrgHost{Port: 1, Addresses: []string{"8.8.8.8", "127.0.0.1", "::1", "example.com", "::ffff:127.0.0.1", "2001:4860:4860::8888"}}
	if _, err := (&asGuest{o, h}).connect(t.Context()); !errors.Is(err, errNoOrgAnswer) || got != nil {
		t.Error(got, err)
	}
	h.Addresses = append(h.Addresses, "192.168.1.5", "100.64.0.9", "::ffff:10.0.0.1")
	if _, err := (&asGuest{o, h}).connect(t.Context()); !errors.Is(err, errNoOrgAnswer) || len(got) != 3 {
		t.Error(got, err)
	}
}

func TestHostileProjects(t *testing.T) {
	g := &asGuest{}
	list, roles, ok := g.shared([]byte(`[{"id":"p","role":"viewer","name":"a\u001b[31m\u202e","path":"/etc","terminals":[{"id":"t","kind":"claude","name":"","origin":{"x":1},"message":"m","controller":"c"},{"id":"u","kind":"evil"},{"kind":"shell"}]},{"name":"no id"}]`))
	if !ok || len(list) != 1 || list[0].Path != "" || strings.ContainsAny(list[0].Name, "\x1b\u202e") || len(list[0].Terminals) != 1 {
		t.Fatalf("%+v", list)
	}
	if i := list[0].Terminals[0]; i.Name != "Unnamed" || i.Origin != nil || i.Controller != "" {
		t.Errorf("%+v", i)
	}
	if roles["p"] != access.Viewer {
		t.Error(roles)
	}
	if _, _, ok := g.shared([]byte(`{"a":1}`)); ok {
		t.Error("took something else")
	}
}

// A connection goes on with new certificates, and ends once the other computer is out.
func TestLongConnection(t *testing.T) {
	quickTrust(t)
	g := newTeam(t)
	g.give(must(g.manager.CreateProject("shop", t.TempDir())))
	g.open.Set([]OrgHost{g.desktop()})
	eventually(t, "online", func() bool { return g.state().Status == Online })
	if g.dialed() != 1 {
		t.Fatal(g.dialed())
	}
	// Every certificate of the fake is another one, so each look exchanges them.
	time.Sleep(trustEvery + 500*time.Millisecond)
	if g.dialed() != 1 || g.state().Status != Online {
		t.Error("the connection did not stay", g.dialed(), g.state().Message)
	}
	g.revoke(2, map[string]int64{"rani": revocation.All})
	eventually(t, "the end", func() bool { return g.state().Message == "The other computer is not in the organization anymore." })
}
