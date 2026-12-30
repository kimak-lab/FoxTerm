package client

import (
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/json"
	"net"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/host"
	"foxterm/internal/adapter/remote/wire"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/session"
	localfiles "foxterm/internal/infra/files"
	"foxterm/internal/infra/hostkeys"
	localaddr "foxterm/internal/infra/local"
	"foxterm/internal/usecase/devices"
	"foxterm/internal/usecase/guests"
	"foxterm/protocol/cert"
	"foxterm/protocol/proof"
	"foxterm/protocol/revocation"
)

// laptopOf returns the computers of a laptop that is signed in as a member, with account as its key there.
func (g *team) laptopOf(member string, account ed25519.PrivateKey) *Computers {
	g.t.Helper()
	v := hostkeys.Vault(filepath.Join(g.t.TempDir(), "laptop"))
	must(v.Open())
	c := NewComputers(ComputersConfig{Folder: v, App: "client", OnChange: func() {},
		Open: func(context.Context, string) (net.Conn, error) { return nil, ErrNoAnswer },
		Internet: &Internet{
			Hosts:    func() []OrgHost { return []OrgHost{g.desktop()} },
			Open:     func(ctx context.Context, h OrgHost) (net.Conn, error) { return g.open.cfg.OpenRelay(ctx, h) },
			Direct:   func(guests.Place) bool { return false },
			Identify: g.here.Identify,
			Cert: func(string, string) (ed25519.PrivateKey, []byte, error) {
				return account, g.issue(member, account, cert.Client), nil
			},
		}})
	g.t.Cleanup(c.Close)
	return c
}

func (g *team) join(c *Computers) (string, error) {
	h := g.desktop()
	return c.AddOwn(g.t.Context(), h.Account, h.Org, h.Device)
}

func thumb(key ed25519.PrivateKey) string { return proof.Thumbprint(key.Public().(ed25519.PublicKey)) }

func (g *team) revokeDevice(number int64, key ed25519.PrivateKey) {
	list := must(revocation.Sign(g.key, revocation.List{Org: "acme", Epoch: 1, Number: number, Devices: []string{thumb(key)}}))
	for account, s := range map[string]*guests.Store{"far": g.there, "near": g.here} {
		if err := s.Learn(account, "acme", g.root.Raw, nil, list); err != nil {
			g.t.Fatal(err)
		}
	}
}

func onlineIn(c *Computers, id string) func() bool {
	return func() bool { one, err := c.Get(id); return err == nil && one.State().Status == Online }
}

func TestAddOwnComputerWithoutACode(t *testing.T) {
	g, relay := overInternet(t)
	c := g.laptopOf("rani", newKey(t))
	if list := c.OwnComputers(); len(list) != 1 || list[0].Name != "desktop" || list[0].Organization != "Acme" {
		t.Fatalf("%+v", list)
	}
	id := must(g.join(c))
	eventually(t, "online", onlineIn(c, id))
	one := must(c.Get(id))
	must(one.CreateProject("work", t.TempDir()))
	if s := one.State(); s.Name != "desktop" || s.Address != "" || !s.Relayed {
		t.Errorf("%+v", s)
	}
	list := g.access.Devices()
	if len(list) != 1 || list[0].Via == nil || list[0].Via.Member != "rani" || list[0].Editors || list[0].Can("agent-list") == nil {
		t.Errorf("%+v", list)
	}
	if len(c.OwnComputers()) != 0 {
		t.Error("it can be added twice")
	}
	relay.mu.Lock()
	defer relay.mu.Unlock()
	if strings.Contains(relay.seen.String(), string(g.access.Key().Public().(ed25519.PublicKey))) {
		t.Error("the relay learns the key of the host")
	}
}

func TestOnlyTheSameMemberJoins(t *testing.T) {
	g, _ := overInternet(t)
	g.giveAs(g.project("shared"), access.Full) // also not somebody who may type in a project
	if _, err := g.join(g.laptopOf("budi", newKey(t))); err == nil {
		t.Error("another member gets in")
	}
	// The computer there decides, not the one that asks.
	budi := newKey(t)
	raw := must(g.open.cfg.OpenRelay(t.Context(), g.desktop()))
	conn := must(wire.GuestClient(t.Context(), raw, budi, "acme", g.issue("budi", budi, cert.Client), func([]*x509.Certificate) error { return nil }))
	device := newKey(t)
	m := askJoin(t, conn, api.OwnJoinArgs{Key: device.Public().(ed25519.PublicKey), Proof: must(conn.Vouch(device, wire.ClientSide)), Name: "x"})
	if m.Error == nil || m.Error.Code != api.OwnRefused {
		t.Errorf("%+v", m)
	}
	// Its own certificate is not for another computer.
	if _, err := g.join(g.laptopOf("rani", g.rani)); err == nil {
		t.Error("the computer itself gets in")
	}
	if n := len(g.access.Devices()); n != 0 {
		t.Error(n, "devices")
	}
}

func askJoin(t *testing.T, conn *wire.Conn, a api.OwnJoinArgs) (m api.Message) {
	t.Helper()
	mine := api.Hello("client")
	mine.Features = append(mine.Features, api.FeatureOwnJoin)
	if _, _, err := wire.Greet(conn, mine); err != nil {
		t.Fatal(err)
	}
	if err := wire.NewWriter(conn, wire.MaxToHost).JSON(api.Request{ID: 1, Op: api.OwnJoin, Args: must(json.Marshal(a))}); err != nil {
		t.Fatal(err)
	}
	_, body, err := wire.NewReader(conn, wire.MaxToClient).Next()
	if err != nil || json.Unmarshal(body, &m) != nil {
		t.Fatal(err)
	}
	return m
}

// A computer in between that has a good certificate cannot put its own keys in, or use what another connection has shown.
func TestJoinNeedsTheKeyOnThisConnection(t *testing.T) {
	g, _ := overInternet(t)
	account, device := newKey(t), newKey(t)
	open := func() *wire.Conn {
		raw := must(g.open.cfg.OpenRelay(t.Context(), g.desktop()))
		t.Cleanup(func() { raw.Close() })
		return must(wire.GuestClient(t.Context(), raw, account, "acme", g.issue("rani", account, cert.Client), func([]*x509.Certificate) error { return nil }))
	}
	key := device.Public().(ed25519.PublicKey)
	a, b := open(), open()
	for name, proof := range map[string][]byte{"none": nil, "another connection": must(a.Vouch(device, wire.ClientSide)), "another key": must(b.Vouch(account, wire.ClientSide)), "the other side": must(b.Vouch(device, wire.HostSide))} {
		conn := b
		if name != "another connection" {
			conn = open()
			switch name {
			case "another key":
				proof = must(conn.Vouch(account, wire.ClientSide))
			case "the other side":
				proof = must(conn.Vouch(device, wire.HostSide))
			}
		}
		if m := askJoin(t, conn, api.OwnJoinArgs{Key: key, Proof: proof, Name: "x"}); m.Error == nil {
			t.Error(name, "is enough")
		}
	}
	if len(g.access.Devices()) != 0 {
		t.Error("it is in the list")
	}
}

// The relay or the server can lead to another computer, also to one of a member with a good certificate.
func TestJoinsOnlyTheChosenComputer(t *testing.T) {
	g, _ := overInternet(t)
	for name, h := range map[string]OrgHost{"another device": {Device: thumb(newKey(t))}} {
		c := g.laptopOf("rani", newKey(t))
		d := g.desktop()
		d.Device = h.Device
		c.cfg.Internet.Hosts = func() []OrgHost { return []OrgHost{d} }
		if _, err := c.AddOwn(t.Context(), d.Account, d.Org, d.Device); err != errOwnOther {
			t.Error(name, err)
		}
	}
	if len(g.access.Devices()) != 0 {
		t.Error("it is in the list")
	}
}

func TestRemovedOwnComputerStaysOut(t *testing.T) {
	g, _ := overInternet(t)
	c := g.laptopOf("rani", newKey(t))
	id := must(g.join(c))
	eventually(t, "online", onlineIn(c, id))
	device := g.access.Devices()[0].ID
	if err := g.server.Remove(device); err != nil {
		t.Fatal(err)
	}
	eventually(t, "it is out", func() bool { return len(g.server.State().Connections) == 0 && !onlineIn(c, id)() })
	if _, err := g.join(c); err == nil || !strings.Contains(err.Error(), "was removed") {
		t.Error("it is back:", err)
	}
	// With another account, it is still the same computer.
	other := g.laptopOf("rani", newKey(t))
	other.cfg.Folder = c.cfg.Folder
	if _, err := g.join(other); err == nil {
		t.Error("it is back with another sign-in")
	}
	if err := g.access.Unblock(device); err != nil {
		t.Fatal(err)
	}
	id = must(g.join(c))
	eventually(t, "online again", onlineIn(c, id))

	if err := g.server.ReplaceKey(); err != nil {
		t.Fatal(err)
	}
	if _, err := g.join(c); err == nil {
		t.Error("it is back after the key was replaced")
	}
}

func TestRevokedOwnComputerIsRemoved(t *testing.T) {
	g, _ := overInternet(t)
	paired := g.laptop() // it was approved with a code, so the organization has no say
	account := newKey(t)
	c := g.laptopOf("rani", account)
	id := must(g.join(c))
	eventually(t, "online", onlineIn(c, id))
	g.revokeDevice(2, account)
	eventually(t, "it is out", func() bool { return len(g.server.State().Connections) == 0 })
	list := g.access.Devices()
	if len(list) != 1 || !list[0].Key.Equal(paired.Public()) {
		t.Errorf("%+v", list)
	}
	if _, err := g.join(c); err == nil {
		t.Error("it is back")
	}
}

func TestOwnComputersLeaveWithTheOrganization(t *testing.T) {
	g, _ := overInternet(t)
	must(g.join(g.laptopOf("rani", newKey(t))))
	if err := g.there.Forget("far"); err != nil {
		t.Fatal(err)
	}
	if n := len(g.access.Devices()); n != 0 {
		t.Error(n, "devices")
	}
}

func TestOwnComputersCanBeTurnedOff(t *testing.T) {
	g, _ := overInternet(t)
	c := g.laptopOf("rani", newKey(t))
	if err := g.there.SetOwn(acme, false); err != nil {
		t.Fatal(err)
	}
	if _, err := g.join(c); err == nil {
		t.Error("it gets in")
	}
}

// One that was added with a code keeps what the user has decided about it.
func TestJoinKeepsWhatWasAdded(t *testing.T) {
	g, _ := overInternet(t)
	c := g.laptopOf("rani", newKey(t))
	key := must(c.cfg.Folder.DeviceKey())
	must(g.access.Add(key.Public().(ed25519.PublicKey), "My laptop"))
	hosts := must(c.open())
	if err := hosts.Put(Host{ID: "h1", Name: "Office", Address: "desktop", Key: g.access.Key().Public().(ed25519.PublicKey)}); err != nil {
		t.Fatal(err)
	}
	if id := must(g.join(c)); id != "h1" {
		t.Error(id)
	}
	if list := hosts.List(); len(list) != 1 || list[0].Name != "Office" || list[0].Address != "desktop" || list[0].Device == "" {
		t.Errorf("%+v", list)
	}
	if list := g.access.Devices(); len(list) != 1 || list[0].Name != "My laptop" || list[0].Via != nil {
		t.Errorf("%+v", list)
	}
}

// inNetwork returns what connects to the host without the relay.
func (g *team) inNetwork() func() (net.Conn, error) {
	path := filepath.Join(filepath.Dir(g.socket), "w")
	l := must(listenAt(path))
	g.t.Cleanup(func() { l.Close() })
	go g.server.Serve(l)
	return func() (net.Conn, error) { return dialAt(path) }
}

// config is for a computer that the relay leads to, and that was added over it. relayed gets something when that is asked.
func (g *team) config(key ed25519.PrivateKey, relayed chan<- struct{}) Config {
	internet := &Internet{Hosts: func() []OrgHost { return []OrgHost{g.desktop()} }, Direct: func(guests.Place) bool { return false },
		Open: func(ctx context.Context, h OrgHost) (net.Conn, error) {
			select {
			case relayed <- struct{}{}:
			default:
			}
			return g.open.cfg.OpenRelay(ctx, h)
		}}
	return Config{Host: Host{ID: "h1", Name: "Desktop", Device: g.desktop().Device, Key: g.access.Key().Public().(ed25519.PublicKey)}, Key: key, App: "client",
		Open: func(context.Context, string) (net.Conn, error) { return nil, ErrNoAnswer }, OnChange: func() {}, own: &ownWay{internet: internet, last: g.desktop().Device}}
}

func TestNetworkBeforeRelay(t *testing.T) {
	g, _ := overInternet(t)
	relayed, open := make(chan struct{}, 1), g.inNetwork()
	cfg := g.config(g.laptop(), relayed)
	cfg.Host.Nearby = []string{"8.8.8.8:27443", "not an address", "192.168.1.5:27443", "100.64.0.7:27443"}
	var asked []netip.AddrPort
	gone := make(chan netip.AddrPort, 10)
	cfg.OpenNear = func(ctx context.Context, a netip.AddrPort) (net.Conn, error) {
		gone <- a
		if a.Addr().String() != "192.168.1.5" {
			return nil, ErrNoAnswer
		}
		return open()
	}
	c := Start(cfg)
	t.Cleanup(c.Close)
	eventually(t, "online", isOnline(c))
	if s := c.State(); s.Relayed {
		t.Errorf("%+v", s)
	}
	select {
	case <-relayed:
		t.Error("the relay is asked too")
	default:
	}
	for len(gone) > 0 {
		asked = append(asked, <-gone)
	}
	if len(asked) != 2 || slices.ContainsFunc(asked, func(a netip.AddrPort) bool { return a.Addr().String() == "8.8.8.8" }) {
		t.Error("asked", asked)
	}
}

// Elsewhere, another computer can have the address. That is no reason to stop.
func TestAnotherComputerNearby(t *testing.T) {
	g, _ := overInternet(t)
	other := newApp(t)
	cfg := g.config(g.laptop(), nil)
	cfg.Host.Nearby = []string{"192.168.1.5:27443"}
	cfg.OpenNear = func(context.Context, netip.AddrPort) (net.Conn, error) { return dialAt(other.socket) }
	c := Start(cfg)
	t.Cleanup(c.Close)
	eventually(t, "online", isOnline(c))
	if s := c.State(); !s.Relayed {
		t.Errorf("%+v", s)
	}
}

func TestWorksWithoutTheRelay(t *testing.T) {
	g, _ := overInternet(t)
	if err := g.there.SetOwn(acme, false); err != nil {
		t.Fatal(err)
	}
	open := g.inNetwork()
	cfg := g.config(g.laptop(), nil)
	cfg.own.internet.Hosts = func() []OrgHost { return nil }
	cfg.Host.Address = "desktop"
	cfg.Open = func(context.Context, string) (net.Conn, error) { return open() }
	c := Start(cfg)
	t.Cleanup(c.Close)
	eventually(t, "online", isOnline(c))
}

func TestLearnsWhereAHostIs(t *testing.T) {
	v := hostkeys.Vault(filepath.Join(t.TempDir(), "c"))
	must(v.Open())
	hosts := must(OpenHosts(v))
	key := newKey(t).Public().(ed25519.PublicKey)
	for _, h := range []Host{{ID: "a", Name: "A", Device: "d", Key: key}, {ID: "b", Name: "B", Address: "b", Key: key}} {
		if err := hosts.Put(h); err != nil {
			t.Fatal(err)
		}
	}
	if err := hosts.where("a", "d", []string{"10.0.0.2:27443"}); err != nil {
		t.Fatal(err)
	}
	if err := hosts.where("gone", "d", nil); err != nil {
		t.Fatal(err)
	}
	list := must(OpenHosts(v)).List()
	if len(list) != 2 || list[0].Address != "" || !slices.Equal(list[0].Nearby, []string{"10.0.0.2:27443"}) {
		t.Errorf("%+v", list)
	}
}

// during runs while the host decides about a computer that joins.
func (g *team) joinWhile(during func(s *host.Server)) error {
	var n atomic.Int32
	var s *host.Server
	s = host.New(host.Config{Manager: g.manager, Access: g.access, App: "host", Files: localfiles.System{}, Sharing: &host.Sharing{Store: g.there, Cert: func(string) (ed25519.PrivateKey, []byte, error) {
		if n.Add(1) == 2 { // the first one is for the handshake
			during(s)
		}
		return g.rani, g.issue("rani", g.rani, cert.Host), nil
	}}})
	g.t.Cleanup(s.Close)
	l := must(listenAt(filepath.Join(filepath.Dir(g.socket), "j")))
	g.t.Cleanup(func() { l.Close() })
	go func() {
		for c, err := l.Accept(); err == nil; c, err = l.Accept() {
			go s.ServeRelayed(g.t.Context(), c, acme)
		}
	}()
	g.open.cfg.OpenRelay = func(context.Context, OrgHost) (net.Conn, error) { return dialAt(l.Addr().String()) }
	_, err := g.join(g.laptopOf("rani", newKey(g.t)))
	return err
}

func TestAccessEndsWhileJoining(t *testing.T) {
	for name, during := range map[string]func(g *team, s *host.Server){
		"turned off": func(g *team, _ *host.Server) { must(0, g.there.SetOwn(acme, false)) },
		"closed":     func(_ *team, s *host.Server) { go s.Close(); time.Sleep(50 * time.Millisecond) },
		"removed":    func(g *team, _ *host.Server) { g.revoke(2, map[string]int64{"rani": revocation.All}) },
	} {
		t.Run(name, func(t *testing.T) {
			g, _ := overInternet(t)
			if err := g.joinWhile(func(s *host.Server) { during(g, s) }); err == nil {
				t.Error("it gets in")
			}
			eventually(t, "it is not in the list", func() bool { return len(g.access.Devices()) == 0 })
		})
	}
}

// Whoever has a computer can make new keys for it. It is in the list once, and all of it goes at once.
func TestOwnComputerWithManyKeys(t *testing.T) {
	g, _ := overInternet(t)
	account := newKey(t)
	a, b := g.laptopOf("rani", account), g.laptopOf("rani", account)
	first := must(g.join(a))
	eventually(t, "online", onlineIn(a, first))
	second := must(g.join(b))
	eventually(t, "the new one is online", onlineIn(b, second))
	eventually(t, "the old one is out", func() bool { return !onlineIn(a, first)() })
	list := g.access.Devices()
	if len(list) != 1 {
		t.Fatalf("%+v", list)
	}
	if err := g.server.Remove(list[0].ID); err != nil {
		t.Fatal(err)
	}
	eventually(t, "it is out", func() bool { return !onlineIn(b, second)() })
	for range 3 {
		if _, err := g.join(g.laptopOf("rani", account)); err == nil {
			t.Error("it is back with a new key")
		}
	}
}

func TestOwnComputersHaveABudget(t *testing.T) {
	g, _ := overInternet(t)
	account := newKey(t)
	raw := func() error {
		conn := must(wire.GuestClient(t.Context(), must(g.open.cfg.OpenRelay(t.Context(), g.desktop())), account, "acme", g.issue("rani", account, cert.Client), func([]*x509.Certificate) error { return nil }))
		defer conn.NetConn().Close()
		device := newKey(t)
		if m := askJoin(t, conn, api.OwnJoinArgs{Key: device.Public().(ed25519.PublicKey), Proof: must(conn.Vouch(device, wire.ClientSide)), Name: "x"}); m.Error != nil {
			return m.Error
		}
		return nil
	}
	for n := range 200 {
		if raw() != nil {
			if n < 10 {
				t.Error("refused after", n)
			}
			return
		}
	}
	t.Error("no end")
}

// The organization can take the computer away before the host is told about its changes.
func TestRevokedWhileTurningOn(t *testing.T) {
	g := newTeam(t)
	folder := filepath.Join(t.TempDir(), "remote")
	via := access.Via{Guest: access.Guest{Account: "far", Org: "acme", Member: "rani"}, Device: "D1"}
	if _, _, err := must(devices.Open(hostkeys.Vault(folder))).AddOwn(newKey(t).Public().(ed25519.PublicKey), "laptop", via); err != nil {
		t.Fatal(err)
	}
	var w *host.Switch
	org := memberStore(t, func() { w.GuestsChanged() })
	learn := func(n int64, m map[string]int64) {
		if err := org.Learn("far", "acme", g.root.Raw, nil, must(revocation.Sign(g.key, revocation.List{Org: "acme", Epoch: 1, Number: n, Members: m}))); err != nil {
			t.Error(err)
		}
	}
	w = host.NewSwitch(host.SwitchConfig{Vault: hostkeys.Vault(folder), Manager: g.manager, App: "host", OnChange: func() {}, Files: localfiles.System{}, Addrs: localaddr.Addrs,
		Sharing: &host.Sharing{Store: org, Cert: func(string) (ed25519.PrivateKey, []byte, error) {
			return g.rani, g.issue("rani", g.rani, cert.Host), nil
		}},
		Listen: func(int, func(from, to netip.Addr) error) (net.Listener, error) {
			learn(2, map[string]int64{"rani": revocation.All})
			return listenAt(filepath.Join(filepath.Dir(g.socket), "z"))
		}})
	learn(1, nil)
	if err := w.Set(true, 1); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Close)
	if s := must(w.State()); len(s.Devices) != 0 {
		t.Errorf("%+v", s.Devices)
	}
}

func TestRevokedComputerLeavesNoQuestion(t *testing.T) {
	g, _ := overInternet(t)
	g.useFakeShell()
	p := must(g.manager.CreateProject("shop", t.TempDir()))
	account := newKey(t)
	must(g.join(g.laptopOf("rani", account)))
	d := g.access.Devices()[0]
	if err := g.server.SetAgents(d.ID, access.Agents{Mode: access.AgentsAll}, false); err != nil {
		t.Fatal(err)
	}
	must(g.manager.StartDelegated(session.Origin{Device: d.ID, Name: d.Name}, session.StartOptions{ProjectID: p.ID, Cwd: p.Path, Kind: "claude", Name: "api"}))
	s := must(g.manager.DelegatedAt(d.ID, "shop/api"))
	eventually(t, "written", func() bool { _, err := s.Write("hello", true); return err == nil })
	eventually(t, "asked", func() bool { _, _ = s.Ask(); return s.Info().Question != nil })
	g.revokeDevice(2, account)
	if s.Draft() != "" || s.Info().Question != nil {
		t.Error("its agent still asks")
	}
}

func TestSkipsItsOwnAddresses(t *testing.T) {
	own := netip.MustParseAddr("172.17.0.1")
	asked := make(chan netip.AddrPort, 4)
	cfg := Config{Key: newKey(t), Host: Host{ID: "a", Key: newKey(t).Public().(ed25519.PublicKey), Nearby: []string{"172.17.0.1:1", "10.0.0.2:1"}},
		own:      &ownWay{internet: &Internet{Addrs: func() ([]netip.Addr, error) { return []netip.Addr{own}, nil }}},
		OpenNear: func(_ context.Context, a netip.AddrPort) (net.Conn, error) { asked <- a; return nil, ErrNoAnswer }}
	if _, err := dialNear(t.Context(), cfg); err == nil || len(asked) != 1 || (<-asked).Addr() == own {
		t.Error("it asks itself", err)
	}
}
