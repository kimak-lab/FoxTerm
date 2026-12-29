package guests

import (
	"bufio"
	"crypto/ed25519"
	"crypto/x509"
	"errors"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"foxterm/internal/domain/access"
	"foxterm/internal/domain/session"
	"foxterm/internal/domain/store"
	"foxterm/internal/infra/hostkeys"
	"foxterm/protocol/api"
	"foxterm/protocol/cert"
	"foxterm/protocol/proof"
	"foxterm/protocol/revocation"
)

// The test of a crash runs this program again, and kills it right after it has taken a grant.
func TestMain(m *testing.M) {
	if folder := os.Getenv("TEST_TAKE_IN"); folder != "" {
		s, err := Open(files(folder, time.Now))
		if err == nil {
			err = s.Take(func(access.Grant) bool { return true })
		}
		if err != nil {
			panic(err)
		}
		os.Stdout.WriteString("taken\n")
		select {}
	}
	os.Exit(m.Run())
}

func files(folder string, now func() time.Time) Config {
	v := hostkeys.Vault(folder)
	return Config{Grants: v.File("grants.json"), Known: v.File("known.json"), Met: v.File("met.json"), Internet: v.File("internet.json"), Screens: v.File("screens.json"), Homes: v.File("homes.json"), Now: now}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

type team struct {
	id   string
	key  ed25519.PrivateKey
	root *x509.Certificate
}

func newTeam(id string) team {
	_, key, err := ed25519.GenerateKey(nil)
	return team{id, must(key, err), must(cert.NewRoot(id, key, time.Now().AddDate(0, 0, -1)))}
}

func (o team) list(epoch, number int64, members map[string]int64, devices ...string) revocation.Signed {
	return must(revocation.Sign(o.key, revocation.List{Org: o.id, Epoch: epoch, Number: number, Members: members, Devices: devices}))
}

func (o team) cert(member string, generation int64, device ed25519.PublicKey, side cert.Side, until time.Time) []*x509.Certificate {
	return []*x509.Certificate{must(cert.Issue(o.root, o.key, device, cert.Identity{Org: o.id, Member: member, Generation: generation}, side, until.Add(-24*time.Hour), until))}
}

func device() ed25519.PublicKey { k, _, err := ed25519.GenerateKey(nil); return must(k, err) }

func shop(account, org, member string) access.Grant {
	return access.Grant{Guest: access.Guest{Account: account, Org: org, Member: member}, Name: "Rani", Role: access.Viewer,
		Project: "shop", Path: "/src/shop", Expires: time.Now().Add(time.Hour)}
}

func open(t *testing.T, folder string) *Store {
	t.Helper()
	s, err := Open(files(folder, time.Now))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestAccess(t *testing.T) {
	folder, acme, key := t.TempDir(), newTeam("acme"), device()
	s := open(t, folder)
	in24 := time.Now().Add(24 * time.Hour)
	shown := acme.cert("rani", 2, key, cert.Client, in24)
	if _, err := s.Identify("acme", shown, cert.Client); !errors.Is(err, ErrUnknown) {
		t.Error("before anything is known:", err)
	}
	if err := s.Give(shop("work", "acme", "rani")); err == nil {
		t.Error("shared with an organization that nobody knows")
	}
	check(t, s.Learn("work", "acme", acme.root.Raw, nil, acme.list(1, 1, nil)))
	v, err := s.Identify("acme", shown, cert.Client)
	check(t, err)
	// A certificate alone gives nothing.
	if err := s.Can(v, "projects"); !errors.Is(err, access.ErrNotShared) {
		t.Error(err)
	}
	check(t, s.Give(shop("work", "acme", "rani")))
	if s.Can(v, "projects") != nil || !s.Allows(v, "watch", "shop", "/src/shop") || s.Allows(v, "watch", "shop", "/etc") || s.Can(v, "input") == nil {
		t.Error("the grant is not what was given")
	}
	if !s.Shares() || s.Name(v.Guest) != "Rani" {
		t.Error(s.Shares(), s.Name(v.Guest))
	}
	if !s.Meet(v) || s.Meet(v) || open(t, folder).Meet(v) {
		t.Error("the first time is not told apart")
	}
	if _, err := s.Identify("acme", acme.cert("rani", 2, key, cert.Host, in24), cert.Client); !errors.Is(err, cert.ErrInvalid) {
		t.Error("the certificate of a host as a client:", err)
	}
	if _, err := s.Identify("acme", acme.cert("rani", 2, key, cert.Client, time.Now().Add(-10*time.Minute)), cert.Client); !errors.Is(err, cert.ErrClock) {
		t.Error("a certificate that is over:", err)
	}

	// Each kind of revocation, also after a restart, and an older list changes nothing.
	for name, list := range map[string]revocation.Signed{
		"member":     acme.list(1, 2, map[string]int64{"rani": revocation.All}),
		"generation": acme.list(1, 2, map[string]int64{"rani": 2}),
		"device":     acme.list(1, 2, nil, proof.Thumbprint(key)),
		"restored":   acme.list(2, 1, map[string]int64{"rani": 2}),
	} {
		folder := t.TempDir()
		s := open(t, folder)
		check(t, s.Learn("work", "acme", acme.root.Raw, nil, acme.list(1, 1, nil)))
		check(t, s.Give(shop("work", "acme", "rani")))
		check(t, s.Learn("work", "acme", acme.root.Raw, nil, list))
		check(t, s.Learn("work", "acme", acme.root.Raw, nil, acme.list(1, 1, nil)))
		for range 2 {
			if err := s.Can(v, "projects"); !errors.Is(err, ErrRemoved) || s.Allows(v, "watch", "shop", "/src/shop") {
				t.Errorf("%s: %v", name, err)
			}
			if _, err := s.Identify("acme", shown, cert.Client); !errors.Is(err, ErrRemoved) {
				t.Errorf("%s, again: %v", name, err)
			}
			s = open(t, folder)
		}
	}
}

func TestExpires(t *testing.T) {
	acme, at := newTeam("acme"), time.Now()
	s, err := Open(files(t.TempDir(), func() time.Time { return at }))
	check(t, err)
	check(t, s.Learn("work", "acme", acme.root.Raw, nil, acme.list(1, 1, nil)))
	check(t, s.Give(shop("work", "acme", "rani")))
	long, err := s.Identify("acme", acme.cert("rani", 1, device(), cert.Client, at.Add(24*time.Hour)), cert.Client)
	check(t, err)
	short, err := s.Identify("acme", acme.cert("rani", 1, device(), cert.Client, at.Add(10*time.Minute)), cert.Client)
	check(t, err)
	at = at.Add(16 * time.Minute)
	if s.Can(long, "watch") != nil || !errors.Is(s.Can(short, "watch"), cert.ErrClock) {
		t.Error("the certificate does not end, or ends the other one")
	}
	at = at.Add(time.Hour)
	if err := s.Can(long, "watch"); !errors.Is(err, access.ErrNotShared) {
		t.Error("the grant does not end:", err)
	}
}

// Whatever a server sends, nobody gets more than the owner has given.
func TestServerCannotGive(t *testing.T) {
	folder := t.TempDir()
	acme, evil, key := newTeam("acme"), newTeam("acme"), device()
	s := open(t, folder)
	check(t, s.Learn("work", "acme", acme.root.Raw, nil, acme.list(3, 5, map[string]int64{"budi": revocation.All})))
	check(t, s.Give(shop("work", "acme", "rani")))
	before := must(os.ReadFile(filepath.Join(folder, "grants.json")))
	next := newTeam("acme")
	statement := must(cert.Endorse(acme.root, acme.key, next.root, time.Now())).Raw
	for name, err := range map[string]error{
		"another key":                   s.Learn("work", "acme", evil.root.Raw, nil, evil.list(9, 9, nil)),
		"another key with a false word": s.Learn("work", "acme", evil.root.Raw, statement, evil.list(9, 9, nil)),
		"list of another key":           s.Learn("work", "acme", acme.root.Raw, nil, evil.list(9, 9, nil)),
		"no list":                       s.Learn("work", "acme", acme.root.Raw, nil, revocation.Signed{}),
		"another organization":          s.Learn("work", "other", acme.root.Raw, nil, acme.list(9, 9, nil)),
		"new key with an older list":    s.Learn("work", "acme", next.root.Raw, statement, next.list(3, 4, nil)),
		"a certificate that is no root": s.Learn("work", "acme", acme.cert("rani", 1, key, cert.Host, time.Now().Add(time.Hour))[0].Raw, nil, acme.list(9, 9, nil)),
		"nothing":                       s.Learn("", "", nil, nil, revocation.Signed{}),
	} {
		if err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// An older list is no error, but changes nothing.
	check(t, s.Learn("work", "acme", acme.root.Raw, nil, acme.list(2, 99, nil)))
	if e, n := s.Version("work", "acme"); e != 3 || n != 5 {
		t.Error(e, n)
	}
	// Another server with the same IDs knows its own members, and they get nothing.
	check(t, s.Learn("home", "acme", evil.root.Raw, nil, evil.list(1, 1, nil)))
	v, err := s.Identify("acme", evil.cert("rani", 1, key, cert.Client, time.Now().Add(time.Hour)), cert.Client)
	check(t, err)
	if v.Account != "home" || !errors.Is(s.Can(v, "projects"), access.ErrNotShared) {
		t.Errorf("%+v may use what is shared with another organization", v)
	}
	// The right way to change the key.
	check(t, s.Learn("work", "acme", next.root.Raw, statement, next.list(3, 5, map[string]int64{"budi": revocation.All})))
	if _, err := s.Identify("acme", acme.cert("rani", 1, key, cert.Client, time.Now().Add(time.Hour)), cert.Client); err == nil {
		t.Error("the old key still counts")
	}
	if after := must(os.ReadFile(filepath.Join(folder, "grants.json"))); string(after) != string(before) {
		t.Errorf("a server has changed the grants:\n%s", after)
	}
}

func TestForget(t *testing.T) {
	a, b := newTeam("a"), newTeam("b")
	s := open(t, t.TempDir())
	for _, o := range []team{a, b} {
		check(t, s.Learn("work", o.id, o.root.Raw, nil, o.list(1, 1, nil)))
		g := shop("work", o.id, "rani")
		g.Project = "project of " + o.id // each belongs to one organization
		check(t, s.Give(g))
	}
	check(t, s.Forget("other"))
	check(t, s.Forget("work", "b"))
	if l := s.Grants(); len(l) != 1 || l[0].Org != "b" {
		t.Error(l)
	}
	if _, err := s.Identify("a", a.cert("rani", 1, device(), cert.Client, time.Now().Add(time.Hour)), cert.Client); !errors.Is(err, ErrUnknown) {
		t.Error(err)
	}
}

// A grant that was taken does not come back if the app is killed right after that.
func TestKilledAfterTake(t *testing.T) {
	folder, acme := t.TempDir(), newTeam("acme")
	s := open(t, folder)
	check(t, s.Learn("work", "acme", acme.root.Raw, nil, acme.list(1, 1, nil)))
	check(t, s.Give(shop("work", "acme", "rani")))
	c := exec.Command(os.Args[0])
	c.Env = append(os.Environ(), "TEST_TAKE_IN="+folder)
	out := must(c.StdoutPipe())
	check(t, c.Start())
	_, err := bufio.NewReader(out).ReadString('\n')
	_ = c.Process.Kill()
	_ = c.Wait()
	check(t, err)
	if l := open(t, folder).Grants(); len(l) != 0 {
		t.Error(l)
	}
}

func TestCorrupt(t *testing.T) {
	for _, name := range []string{"grants.json", "known.json"} {
		folder := t.TempDir()
		check(t, os.WriteFile(filepath.Join(folder, name), []byte(`[{"root":"x"`), 0o600))
		if _, err := Open(files(folder, time.Now)); err == nil {
			t.Error(name, "was read")
		}
	}
}

// A key that the old one does not vouch for may mean that somebody else has the old one.
func TestSuspended(t *testing.T) {
	folder := t.TempDir()
	s := open(t, folder)
	old, next := newTeam("acme"), newTeam("acme")
	learn := func(o team, number int64) error {
		return s.Learn("a", "acme", o.root.Raw, nil, o.list(1, number, map[string]int64{}))
	}
	if err := errors.Join(learn(old, 5), s.Give(shop("a", "acme", "rani"))); err != nil {
		t.Fatal(err)
	}
	pc := device()
	visit := func(o team) (Visitor, error) {
		return s.Identify("acme", o.cert("rani", 1, pc, cert.Client, time.Now().Add(time.Hour)), cert.Client)
	}
	v, err := visit(old)
	if err != nil {
		t.Fatal(err)
	}
	changes := 0
	s.cfg.OnChange = func() { changes++ }
	for range 2 {
		if err := learn(next, 6); !errors.Is(err, cert.ErrNewKey) {
			t.Fatal(err)
		}
	}
	if changes != 1 {
		t.Error("told", changes, "times")
	}
	s = open(t, folder) // also after a restart
	if err := s.Can(v, "watch"); !errors.Is(err, ErrSuspended) {
		t.Error("a connection that was open:", err)
	}
	if _, err := visit(old); !errors.Is(err, ErrSuspended) {
		t.Error("with the old key:", err)
	}
	if _, err := visit(next); err == nil {
		t.Error("the new key counts before anybody has accepted it")
	}
	// The server can have its old key back, but not with an older list.
	if err := learn(old, 4); err != nil || !errors.Is(s.Look(v), ErrSuspended) {
		t.Error("an older list:", err, s.Look(v))
	}
	if err := learn(old, 5); err != nil || s.Look(v) != nil {
		t.Error("the old key again:", err, s.Look(v))
	}
	if err := learn(next, 6); !errors.Is(err, cert.ErrNewKey) {
		t.Fatal(err)
	}
	if err := s.Trust("a", "acme", next.root.Raw, next.list(1, 6, map[string]int64{})); err != nil {
		t.Fatal(err)
	}
	if v, err := visit(next); err != nil || s.Can(v, "watch") != nil {
		t.Error("after it was accepted:", err)
	}
	if _, err := visit(old); err == nil {
		t.Error("the old key still counts")
	}
}

func TestReport(t *testing.T) {
	s := open(t, t.TempDir())
	acme := newTeam("acme")
	if err := s.Learn("a", "acme", acme.root.Raw, nil, acme.list(1, 1, map[string]int64{})); err != nil {
		t.Fatal(err)
	}
	moved := shop("a", "acme", "budi")
	moved.Project, moved.Path = "docs", "/old/docs"
	gone := shop("a", "acme", "budi")
	gone.Project = "gone"
	if err := errors.Join(s.Give(shop("a", "acme", "rani")), s.Give(moved), s.Give(gone)); err != nil {
		t.Fatal(err)
	}
	projects := []session.Project{{ID: "shop", Name: "Shop", Path: "/src/shop"}, {ID: "docs", Name: "Docs", Path: "/new/docs"}, {ID: "secret", Name: "Secret", Path: "/secret"}}
	var addrs []netip.Addr
	for _, a := range []string{"127.0.0.1", "192.168.1.4", "::ffff:10.0.0.3", "8.8.8.8", "fe80::1%eth0", "100.64.0.9"} {
		addrs = append(addrs, netip.MustParseAddr(a))
	}
	r := s.Report("a", "acme", projects, addrs, 27443)
	if want := []api.Share{{Member: "rani", Project: "shop"}}; !slices.Equal(r.Shares, want) {
		t.Errorf("%+v", r.Shares)
	}
	if want := []string{"10.0.0.3", "100.64.0.9", "192.168.1.4"}; !slices.Equal(r.Addresses, want) || r.Port != 27443 {
		t.Errorf("%+v", r)
	}
	for name, r := range map[string]api.HostReport{
		"remote access is off": s.Report("a", "acme", projects, addrs, 0),
		"another organization": s.Report("a", "other", projects, addrs, 27443),
		"another server":       s.Report("b", "acme", projects, addrs, 27443),
		"nothing shared":       s.Report("a", "acme", projects[1:], addrs, 27443),
	} {
		if len(r.Shares) != 0 || len(r.Addresses) != 0 || r.Port != 0 {
			t.Errorf("%s: %+v", name, r)
		}
	}
	if list := s.Shared("docs", "/new/docs"); len(list) != 1 || !list[0].Moved || list[0].Over {
		t.Errorf("%+v", list)
	}
}

func setup(t *testing.T, cfg Config) (*Store, team, Visitor) {
	t.Helper()
	acme := newTeam("acme")
	s := must(Open(cfg))
	check(t, s.Learn("work", "acme", acme.root.Raw, nil, acme.list(1, 5, nil)))
	check(t, s.Give(shop("work", "acme", "rani")))
	v, err := s.Identify("acme", acme.cert("rani", 1, device(), cert.Client, time.Now().Add(20*time.Hour)), cert.Client)
	check(t, err)
	check(t, s.Can(v, "watch"))
	return s, acme, v
}

// Once somebody was removed, no list lets them in again, whoever has signed it.
func TestRemovedStaysOut(t *testing.T) {
	out := map[string]int64{"rani": revocation.All}
	for name, number := range map[string]int64{"in a newer list": 6, "in a list that counts from an older number": 4} {
		folder := t.TempDir()
		s, acme, v := setup(t, files(folder, time.Now))
		check(t, s.Learn("work", "acme", acme.root.Raw, nil, acme.list(1, number, out)))
		if err := s.Can(v, "watch"); !errors.Is(err, ErrRemoved) {
			t.Errorf("%s: %v", name, err)
		}
		check(t, s.Learn("work", "acme", acme.root.Raw, nil, acme.list(1, 7, nil)))
		for _, s := range []*Store{s, open(t, folder)} {
			if err := s.Can(v, "watch"); !errors.Is(err, ErrRemoved) {
				t.Errorf("%s, and then one without her: %v", name, err)
			}
		}
	}
}

type disk struct {
	store.File
	full bool
}

func (d *disk) Write(b []byte) error {
	if d.full {
		return errors.New("no space left on device")
	}
	return d.File.Write(b)
}

func TestDiskFull(t *testing.T) {
	folder := t.TempDir()
	cfg := files(folder, time.Now)
	known, grants := &disk{File: cfg.Known}, &disk{File: cfg.Grants}
	cfg.Known, cfg.Grants = known, grants
	changes := 0
	cfg.OnChange = func() { changes++ }
	s, acme, v := setup(t, cfg)
	known.full, grants.full, changes = true, true, 0
	learn := func() error {
		return s.Learn("work", "acme", acme.root.Raw, nil, acme.list(1, 6, map[string]int64{"rani": revocation.All}))
	}
	if learn() == nil || !errors.Is(s.Can(v, "watch"), ErrRemoved) || changes == 0 {
		t.Error("a removed member stays:", s.Can(v, "watch"), changes)
	}
	if s.Take(func(access.Grant) bool { return true }) == nil || len(s.Grants()) != 0 {
		t.Error("what was taken still counts, or nobody hears that it can come back")
	}
	if s.Give(shop("work", "acme", "budi")) == nil || len(s.Grants()) != 0 {
		t.Error("something is shared that is not on the disk")
	}
	// The same again, once there is space.
	known.full, grants.full = false, false
	check(t, learn())
	check(t, s.Take(func(access.Grant) bool { return true }))
	if s = open(t, folder); len(s.Grants()) != 0 || !errors.Is(s.Look(v), ErrRemoved) {
		t.Error("lost after a restart:", s.Grants(), s.Look(v))
	}
}

func TestOnly(t *testing.T) {
	folder := t.TempDir()
	s, _, v := setup(t, files(folder, time.Now))
	check(t, s.Only("work", "other"))
	check(t, s.Can(v, "watch"))
	check(t, s.Only("other"))
	if s = open(t, folder); len(s.Grants()) != 0 || s.Look(v) == nil {
		t.Error("something is left of an account that is gone")
	}
}

func TestGroupsAndPolicy(t *testing.T) {
	o := newTeam("acme")
	folder := t.TempDir()
	s := open(t, folder)
	check(t, s.Learn("work", "acme", o.root.Raw, nil, o.list(1, 1, nil)))
	changes := 0
	s.cfg.OnChange = func() { changes++ }
	_, key, _ := ed25519.GenerateKey(nil)
	visit := func(groups ...string) Visitor {
		x := must(cert.Issue(o.root, o.key, key.Public().(ed25519.PublicKey), cert.Identity{Org: "acme", Member: "rani", Generation: 2, Groups: groups}, cert.Client, time.Now(), time.Now().Add(time.Hour)))
		return must(s.Identify("acme", []*x509.Certificate{x}, cert.Client))
	}
	g := shop("work", "acme", "")
	g.Group, g.Name = "backend", "Backend"
	check(t, s.Give(g))
	in, out := visit("backend"), visit("design")
	if s.Can(in, "watch") != nil || s.Can(out, "watch") == nil || s.RoleIn(in, "shop", "/src/shop") != access.Viewer {
		t.Error("the group is not looked at")
	}
	check(t, s.Tell("work", "acme", access.Policy{MaxRole: access.Proposer, MaxDays: 1, ConfirmAgents: true}, map[string]string{"rani": "Rani <rani@example.com>"}))
	if s.Name(in.Guest) != "Rani <rani@example.com>" || changes < 2 || !s.AgentsConfirm("shop") || s.AgentsConfirm("blog") {
		t.Errorf("%q, %d changes", s.Name(in.Guest), changes)
	}
	if got := s.Shared("shop", "/src/shop"); len(got) != 1 || got[0].Until.After(got[0].Created.AddDate(0, 0, 1)) {
		t.Errorf("%+v", got)
	}
	full := shop("work", "acme", "rani")
	if s.GiveFull(full, "Rani") == nil {
		t.Error("the policy is not kept")
	}
	// It stays after a restart, and when the list or the key changes.
	check(t, s.Learn("work", "acme", o.root.Raw, nil, o.list(1, 2, nil)))
	if p := open(t, folder).Policy("work", "acme"); p.MaxRole != access.Proposer || p.MaxDays != 1 {
		t.Errorf("%+v", p)
	}
	check(t, s.Tell("work", "acme", access.Policy{}, nil))
	full.Role = access.Full
	if s.Give(full) == nil || s.GiveFull(full, "") == nil || s.GiveFull(full, "Budi") == nil {
		t.Error("full access without the name")
	}
	check(t, s.GiveFull(full, "  rani "))
	if s.RoleIn(in, "shop", "/src/shop") != access.Viewer || !s.NeedsApproval(in) {
		t.Error("a device that nobody has approved has full access")
	}
	check(t, s.Approve(in, "Rani", "laptop"))
	if s.RoleIn(in, "shop", "/src/shop") != access.Full || s.NeedsApproval(in) {
		t.Error("an approved one has not")
	}
	// Another key of the same member.
	_, key, _ = ed25519.GenerateKey(nil)
	if v := visit("backend"); s.Can(v, "input") == nil || !s.NeedsApproval(v) {
		t.Error("another key of the member has full access")
	}
	check(t, s.Disapprove(in.Guest, in.Device))
	if s.Can(in, "input") == nil {
		t.Error("it is still there after it was taken")
	}
}
