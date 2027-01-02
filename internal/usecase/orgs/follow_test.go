package orgs

import (
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"foxterm/internal/domain/access"
	"foxterm/internal/usecase/guests"
	"foxterm/protocol/api"
	"foxterm/protocol/cert"
	"foxterm/protocol/revocation"
)

// acme is an organization on a fake server, to which the only account belongs.
type acme struct {
	t *testing.T

	mu        sync.Mutex
	changed   chan struct{}
	key       ed25519.PrivateKey
	root      *x509.Certificate
	statement []byte
	list      revocation.List
	hosts     []api.Host
	member    string // "" once the account is out
	version   int
	review    bool
	down      bool
	reports   []api.HostReport
	missed    []revocation.Signed
	issued    int
	// generation and groups are in the certificates, and details and events are what the server knows.
	generation int64
	groups     []string
	details    api.OrganizationDetails
	events     []api.HostEvent
	// wiki is nil on an older server, and asked is what the app has sent last.
	wiki  map[string]string
	bots  *string
	asked map[string]string
	// boards and askedBoards are the same for them.
	boards, askedBoards map[string]string
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func newAcme(t *testing.T, s *server) *acme {
	a := &acme{t: t, changed: make(chan struct{}), member: "me", list: revocation.List{Org: "acme", Epoch: 1, Number: 1, Members: map[string]int64{}}}
	_, a.key, _ = ed25519.GenerateKey(nil)
	a.root = must(cert.NewRoot("acme", a.key, time.Now()))
	s.more = a.answer
	old := retryAfter
	retryAfter = []time.Duration{20 * time.Millisecond}
	t.Cleanup(func() { retryAfter = old })
	return a
}

// change is what an Admin does.
func (a *acme) change(fn func()) {
	a.mu.Lock()
	defer a.mu.Unlock()
	fn()
	a.version++
	close(a.changed)
	a.changed = make(chan struct{})
}

func (a *acme) versions() map[string]string {
	out := map[string]string{}
	if a.member != "" {
		out["acme"] = fmt.Sprint(a.version)
	}
	return out
}

func (a *acme) answer(r *http.Request, key string, body []byte) (any, *api.Error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.down {
		return nil, &api.Error{Code: api.CodeInternal, Message: "down"}
	}
	signed := func() revocation.Signed { return must(revocation.Sign(a.key, a.list)) }
	switch r.URL.Path {
	case api.PathMe:
		me := api.Me{Person: api.Person{ID: "1"}}
		if a.member != "" {
			me.Organizations = []api.Organization{{ID: "acme", Name: "Acme", Member: a.member, Role: api.Member}}
		}
		return me, nil
	case api.PathWatch:
		var in api.Versions
		_ = json.Unmarshal(body, &in)
		a.asked, a.askedBoards = in.Wiki, in.Boards
		if maps.Equal(in.Organizations, a.versions()) && (a.wiki == nil || maps.Equal(in.Wiki, a.wiki)) && (a.boards == nil || maps.Equal(in.Boards, a.boards)) && (a.bots == nil || in.Bots != nil && *in.Bots == *a.bots) {
			changed := a.changed
			a.mu.Unlock()
			select {
			case <-changed:
			case <-time.After(time.Second):
			case <-r.Context().Done():
			}
			a.mu.Lock()
		}
		return api.Versions{Organizations: a.versions(), Wiki: a.wiki, Boards: a.boards, Bots: a.bots}, nil
	case "/v1/organizations/acme/revocations":
		return signed(), nil
	case "/v1/organizations/acme/certificates":
		// Like the server: a request can still arrive after the member was removed.
		if a.member == "" {
			return nil, &api.Error{Code: api.CodeNotFound, Message: "There is no such thing."}
		}
		if a.review {
			return nil, &api.Error{Code: api.CodeReview, Message: "An Owner has to look."}
		}
		a.issued++
		issue := func(side cert.Side) []byte {
			// The fake has no key of the device, and nobody connects with this one.
			pub, _, _ := ed25519.GenerateKey(nil)
			return must(cert.Issue(a.root, a.key, pub, cert.Identity{Org: "acme", Member: a.member, Generation: max(1, a.generation), Groups: a.groups}, side, time.Now().Add(-time.Minute), time.Now().Add(time.Hour))).Raw
		}
		return api.Certificates{Root: a.root.Raw, Statement: a.statement, Client: issue(cert.Client), Host: issue(cert.Host), Revoked: signed()}, nil
	case "/v1/organizations/acme":
		return a.details, nil
	case "/v1/organizations/acme/log":
		if r.Method == "GET" {
			q := r.URL.Query()
			before, _ := strconv.ParseInt(q.Get(api.ParamBefore), 10, 64)
			limit, _ := strconv.Atoi(q.Get(api.ParamLimit))
			out := []api.LogEntry{}
			for id := int64(1200); id > 0 && len(out) < limit; id-- {
				if before == 0 || id < before {
					out = append(out, api.LogEntry{ID: id, Event: "member-remove", Person: "Rani"})
				}
			}
			return out, nil
		}
		var in []api.HostEvent
		_ = json.Unmarshal(body, &in)
		a.events = append(a.events, in...)
		return struct{}{}, nil
	case "/v1/organizations/acme/hosts":
		return append([]api.Host{}, a.hosts...), nil
	case "/v1/organizations/acme/host":
		var in api.HostReport
		_ = json.Unmarshal(body, &in)
		a.reports = append(a.reports, in)
		return struct{}{}, nil
	case "/v1/organizations/acme/missed":
		var in revocation.Signed
		_ = json.Unmarshal(body, &in)
		a.missed = append(a.missed, in)
		return struct{}{}, nil
	}
	return nil, nil
}

type following struct {
	*lab
	store   *guests.Store
	account string
	stop    func()

	mu     sync.Mutex
	report api.HostReport
}

func follow(t *testing.T, s *server) *following {
	t.Helper()
	f := &following{lab: newLab(t, s)}
	f.store = must(guests.Open(guests.Config{Grants: f.vault.File("grants.json"), Known: f.vault.File("known.json"), Met: f.vault.File("met.json")}))
	f.cfg.Sharing, f.cfg.Memberships = f.store, f.vault.File("memberships.json")
	f.cfg.Report = func(string, string) api.HostReport { f.mu.Lock(); defer f.mu.Unlock(); return f.report }
	f.Service = New(f.cfg)
	f.start(t)
	f.account = must(f.SignIn(t.Context(), s.URL))
	eventually(t, "certificates", func() bool { _, _, err := f.Certificate("", "acme", cert.Host); return err == nil })
	return f
}

func (f *following) start(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	service := f.Service
	go func() { service.Run(ctx); close(done) }()
	f.stop = func() { cancel(); <-done }
	t.Cleanup(f.stop)
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 500 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("%s: not in time", what)
}

func (f *following) shares(t *testing.T, member string) {
	t.Helper()
	if err := f.store.Give(access.Grant{Guest: access.Guest{Account: f.account, Org: "acme", Member: member}, Name: member, Role: access.Viewer, Project: "p", Path: "/p", Expires: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
}

func (f *following) removed(member string) bool {
	return errors.Is(f.store.Look(guests.Visitor{Guest: access.Guest{Account: f.account, Org: "acme", Member: member}, Generation: 1, Until: time.Now().Add(time.Hour)}), guests.ErrRemoved)
}

func (f *following) one(t *testing.T) Membership {
	t.Helper()
	list, err := f.Memberships()
	if err != nil || len(list) != 1 {
		t.Fatal(list, err)
	}
	return list[0]
}

func TestFollow(t *testing.T) {
	s := newServer(t, "a")
	a := newAcme(t, s)
	f := follow(t, s)
	f.shares(t, "budi")

	start := time.Now()
	a.change(func() {
		a.list.Number++
		a.list.Members["budi"] = revocation.All
		a.hosts = []api.Host{{Device: "D", Name: "desktop"}}
	})
	eventually(t, "a removal", func() bool { return f.removed("budi") })
	t.Log("removed after", time.Since(start))
	eventually(t, "a computer", func() bool { l := f.one(t).Hosts; return len(l) == 1 && l[0].Name == "desktop" })

	// What this computer shares is told soon, and once.
	f.mu.Lock()
	f.report = api.HostReport{Addresses: []string{"10.0.0.1"}, Port: 1, Shares: []api.Share{{Member: "budi", Project: "p"}}}
	f.mu.Unlock()
	f.ShareChanged()
	last := func() (n int, r api.HostReport) {
		a.mu.Lock()
		defer a.mu.Unlock()
		if n = len(a.reports); n > 0 {
			r = a.reports[n-1]
		}
		return n, r
	}
	eventually(t, "a report", func() bool { _, r := last(); return r.Port == 1 })
	n, _ := last()
	f.ShareChanged()
	time.Sleep(100 * time.Millisecond)
	if again, _ := last(); again != n {
		t.Error("told the same again")
	}

	// While the server is down, and after a restart, everything is still there.
	a.change(func() { a.down = true })
	f.stop()
	f.Service = New(f.cfg)
	f.start(t)
	if _, der, err := f.Certificate(f.account, "acme", cert.Client); err != nil || len(der) == 0 || len(f.one(t).Hosts) != 1 {
		t.Error(err)
	}
	a.change(func() { a.down = false; a.hosts = nil })
	eventually(t, "the server again", func() bool { return len(f.one(t).Hosts) == 0 })

	// A device that was removed from another one does not show the computers of others.
	a.change(func() { a.hosts = []api.Host{{Device: "D", Name: "desktop"}} })
	eventually(t, "the computer again", func() bool { return len(f.one(t).Hosts) == 1 })
	f.markSignedOut(f.account)
	if l := f.one(t).Hosts; len(l) != 0 {
		t.Error("signed out, and still has", l)
	}
	f.account = must(f.SignIn(t.Context(), s.URL))
	eventually(t, "signed in again", func() bool { l, _ := f.Memberships(); return len(l) == 1 && len(l[0].Hosts) == 1 })

	// Whoever is out shares nothing anymore, and is seen by nobody.
	a.change(func() { a.member = "" })
	eventually(t, "leaving", func() bool { l, _ := f.Memberships(); return len(l) == 0 && len(f.store.Grants()) == 0 })
	if _, _, err := f.Certificate("", "acme", cert.Host); err == nil {
		t.Error("still has a certificate")
	}
}

func TestSignOutEndsSharing(t *testing.T) {
	s := newServer(t, "a")
	newAcme(t, s)
	f := follow(t, s)
	f.shares(t, "budi")
	if err := f.SignOut(t.Context(), f.account, false); err != nil {
		t.Fatal(err)
	}
	if n := len(f.store.Grants()); n != 0 {
		t.Error(n, "grants are left")
	}
	time.Sleep(50 * time.Millisecond)
	s.mu.Lock()
	before := s.requests
	s.mu.Unlock()
	time.Sleep(200 * time.Millisecond)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.requests != before {
		t.Error("still talks to the server")
	}
	if l, err := f.Memberships(); err != nil || len(l) != 0 {
		t.Error(l, err)
	}
}

// Certificates come again long before the old ones end.
func TestRenewal(t *testing.T) {
	s := newServer(t, "a")
	a := newAcme(t, s)
	var mu sync.Mutex
	ahead := time.Duration(0)
	f := &following{lab: newLab(t, s)}
	f.store = must(guests.Open(guests.Config{Grants: f.vault.File("grants.json"), Known: f.vault.File("known.json"), Met: f.vault.File("met.json")}))
	f.cfg.Sharing, f.cfg.Memberships, f.cfg.Report = f.store, f.vault.File("memberships.json"), func(string, string) api.HostReport { return api.HostReport{} }
	f.cfg.Now = func() time.Time { mu.Lock(); defer mu.Unlock(); return time.Now().Add(ahead) }
	f.Service = New(f.cfg)
	f.start(t)
	must(f.SignIn(t.Context(), s.URL))
	issued := func() int { a.mu.Lock(); defer a.mu.Unlock(); return a.issued }
	eventually(t, "the first", func() bool { return issued() == 1 })
	time.Sleep(1200 * time.Millisecond) // the server answers once without a change
	if n := issued(); n != 1 {
		t.Error("asked again too soon:", n)
	}
	mu.Lock()
	ahead = renewEvery
	mu.Unlock()
	eventually(t, "the next", func() bool { return issued() == 2 })
}

// After a restore, whoever was removed stays out here, and the server hears about it.
func TestServerRestored(t *testing.T) {
	s := newServer(t, "a")
	a := newAcme(t, s)
	f := follow(t, s)
	a.change(func() { a.list.Number, a.list.Members["budi"] = 9, revocation.All })
	eventually(t, "a removal", func() bool { return f.removed("budi") })
	reports := func() int { a.mu.Lock(); defer a.mu.Unlock(); return len(a.reports) }
	f.ShareChanged()
	eventually(t, "the first report", func() bool { return reports() == 1 })
	a.change(func() { a.list = revocation.List{Org: "acme", Epoch: 2, Number: 1}; a.review = true })
	eventually(t, "what is shared here, again", func() bool { return reports() == 2 })
	eventually(t, "that an Owner has to look", func() bool { return f.one(t).Problem == "An Owner has to look." })
	eventually(t, "the old list", func() bool { a.mu.Lock(); defer a.mu.Unlock(); return len(a.missed) == 1 })
	a.mu.Lock()
	l, err := revocation.Open(a.key.Public().(ed25519.PublicKey), "acme", a.missed[0])
	a.mu.Unlock()
	if err != nil || !l.Revokes("budi", 1, "") {
		t.Error(l, err)
	}
	if e, _ := f.store.Version(f.account, "acme"); e != 2 || !f.removed("budi") || f.removed("sari") {
		t.Error("epoch", e, f.removed("budi"))
	}
	a.change(func() { a.review = false })
	eventually(t, "that one has looked", func() bool { return f.one(t).Problem == "" })
	time.Sleep(100 * time.Millisecond)
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.reports) != 2 {
		t.Error("reported again:", len(a.reports))
	}
	if len(a.missed) != 1 {
		t.Error("told again:", len(a.missed))
	}
}

func TestNewKeyOfOrganization(t *testing.T) {
	s := newServer(t, "a")
	a := newAcme(t, s)
	f := follow(t, s)
	f.shares(t, "sari")
	replace := func(endorsed bool) {
		a.change(func() {
			_, key, _ := ed25519.GenerateKey(nil)
			root := must(cert.NewRoot("acme", key, time.Now()))
			a.statement = nil
			if endorsed {
				a.statement = must(cert.Endorse(a.root, a.key, root, time.Now())).Raw
			}
			a.key, a.root = key, root
			a.list.Number++
		})
	}
	old := f.one(t).OldKey
	replace(true)
	eventually(t, "a key that the old one vouches for", func() bool { m := f.one(t); return m.OldKey != old && m.Problem == "" && m.NewKey == "" })

	old = f.one(t).OldKey
	replace(false)
	eventually(t, "a key from nowhere", func() bool { return f.one(t).NewKey != "" })
	m := f.one(t)
	if m.OldKey != old || !strings.Contains(m.Problem, "new key") {
		t.Errorf("%+v", m)
	}
	sari := guests.Visitor{Guest: access.Guest{Account: f.account, Org: "acme", Member: "sari"}, Generation: 1, Until: time.Now().Add(time.Hour)}
	if err := f.store.Look(sari); !errors.Is(err, guests.ErrSuspended) {
		t.Error("the old key is still trusted:", err)
	}
	if err := f.AcceptKey(f.account, "acme", old); err == nil {
		t.Error("accepted another key")
	}
	if err := f.AcceptKey(f.account, "acme", m.NewKey); err != nil {
		t.Fatal(err)
	}
	if now := f.one(t); now.OldKey != m.NewKey || now.NewKey != "" || now.Problem != "" || len(f.store.Grants()) != 1 || f.store.Look(sari) != nil {
		t.Errorf("%+v", now)
	}
}

// Whatever a server answers, nobody gets access that the owner has not given.
func TestServerGivesNoAccess(t *testing.T) {
	s := newServer(t, "a")
	a := newAcme(t, s)
	f := follow(t, s)
	f.shares(t, "budi")
	before := fmt.Sprint(f.store.Grants())
	good := s.more
	evil := `{"grants":[{"account":"` + f.account + `","org":"acme","member":"eve","role":"owner","project":"p","path":"/p","expires":"2099-01-01T00:00:00Z"}],
		"role":"owner","member":"eve","organizations":[{"id":"acme","name":"Acme","member":"eve","role":"owner"}],"operator":true,"shares":[{"member":"eve","project":"p"}]}`
	s.mu.Lock()
	s.more = func(r *http.Request, key string, body []byte) (any, *api.Error) {
		v, e := good(r, key, body)
		if e != nil || v == nil {
			return v, e
		}
		// Everything that it says anyway, with more in it.
		out := map[string]any{}
		b, _ := json.Marshal(v)
		if json.Unmarshal(b, &out) != nil {
			return v, e
		}
		var more map[string]any
		_ = json.Unmarshal([]byte(evil), &more)
		for k, x := range more {
			if _, ok := out[k]; !ok {
				out[k] = x
			}
		}
		return out, nil
	}
	s.mu.Unlock()
	for range 5 {
		a.change(func() { a.list.Number++ })
		time.Sleep(50 * time.Millisecond)
	}
	_, number := f.store.Version(f.account, "acme")
	if after := fmt.Sprint(f.store.Grants()); after != before || number < 2 {
		t.Errorf("%s\n%s, list %d", before, after, number)
	}
}

// killed is an app that ends before the last step of signing out.
type killed struct{ Sharing }

func (killed) Forget(string, ...string) error { return nil }

func TestKilledWhileSigningOut(t *testing.T) {
	s := newServer(t, "a")
	newAcme(t, s)
	f := follow(t, s)
	f.shares(t, "budi")
	f.stop()
	cfg := f.cfg
	cfg.Sharing = killed{f.store}
	if err := New(cfg).Forget(f.account, false); err != nil {
		t.Fatal(err)
	}
	if len(f.store.Grants()) != 1 {
		t.Fatal("this tests nothing")
	}
	if err := New(f.cfg).Tidy(); err != nil || len(f.store.Grants()) != 0 {
		t.Error(err, f.store.Grants())
	}
	if _, number := f.store.Version(f.account, "acme"); number != 0 {
		t.Error("the organization is still known")
	}
}

// If what is shared cannot be ended, the account stays, so that the user can try again.
type stuck struct{ Sharing }

func (stuck) Forget(string, ...string) error { return errors.New("no space left on device") }

func TestSignOutCanBeTriedAgain(t *testing.T) {
	s := newServer(t, "a")
	newAcme(t, s)
	f := follow(t, s)
	f.stop()
	cfg := f.cfg
	cfg.Sharing = stuck{f.store}
	service := New(cfg)
	if service.Forget(f.account, false) == nil {
		t.Error("no error")
	}
	if list, err := service.Accounts(); err != nil || len(list) != 1 {
		t.Error(list, err)
	}
}

// A change of the policy or of the groups counts here within a moment, not only with the next certificate.
func TestFollowGroupsAndPolicy(t *testing.T) {
	old := tellEvery
	tellEvery = 20 * time.Millisecond
	t.Cleanup(func() { tellEvery = old })
	s := newServer(t, "a")
	a := newAcme(t, s)
	f := follow(t, s)
	groups := func() []string {
		_, der, err := f.Certificate("", "acme", cert.Client)
		if err != nil {
			t.Fatal(err)
		}
		id := must(cert.Verify([]*x509.Certificate{must(x509.ParseCertificate(der))}, a.root, cert.Client, time.Now()))
		return id.Groups
	}
	a.mu.Lock()
	before := a.issued
	a.mu.Unlock()
	a.change(func() {
		a.details = api.OrganizationDetails{Policy: api.Policy{MaxRole: "proposer", MaxDays: 7, ConfirmAgents: true}, List: []api.MemberInfo{{ID: "budi", Name: "Budi", Email: "budi@example.com"}}}
	})
	eventually(t, "the policy", func() bool {
		return f.store.Policy(f.account, "acme") == access.Policy{MaxRole: access.Proposer, MaxDays: 7, ConfirmAgents: true}
	})
	if name := f.store.Name(access.Guest{Account: f.account, Org: "acme", Member: "budi"}); name != "Budi <budi@example.com>" {
		t.Error(name)
	}
	a.mu.Lock()
	if a.issued != before {
		t.Error("a new certificate for a policy")
	}
	a.mu.Unlock()
	a.change(func() {
		a.groups, a.generation = []string{"backend"}, 2
		a.list.Number++
		a.list.Members["me"] = 1
	})
	eventually(t, "the groups", func() bool { return slices.Equal(groups(), []string{"backend"}) })

	// Only what a guest does goes to the server, and what cannot be sent now goes later.
	a.change(func() { a.down = true })
	who := access.Guest{Account: f.account, Org: "acme", Member: "budi"}
	f.Happened(access.Event{Time: time.Now(), Event: "start", Result: "ok", Project: "secret-name", ProjectID: "p1", Terminal: "secret-terminal", Guest: &who, GuestDevice: "D", Role: access.Full})
	f.Happened(access.Event{Time: time.Now(), Event: "connect", Result: "ok"})
	f.Happened(access.Event{Time: time.Now(), Event: "request input", Result: "refused", Guest: &who})
	for range 250 {
		f.Happened(access.Event{Time: time.Now(), Event: "control-take", Result: "ok", Guest: &who})
	}
	time.Sleep(50 * time.Millisecond)
	a.change(func() { a.down = false })
	eventually(t, "the log", func() bool { a.mu.Lock(); defer a.mu.Unlock(); return len(a.events) == 251 })
	time.Sleep(60 * time.Millisecond)
	a.mu.Lock()
	defer a.mu.Unlock()
	first := a.events[0]
	if len(a.events) != 251 || first.Event != "start" || first.Member != "budi" || first.Device != "D" || first.Project != "p1" || first.Role != "full" || first.ID == "" || first.ID == a.events[1].ID {
		t.Errorf("%d events, %+v", len(a.events), first)
	}
	// One member cannot fill it.
	for range 2 * maxOfMember {
		f.Happened(access.Event{Time: time.Now(), Event: "control-take", Result: "ok", Guest: &who})
	}
	rani := access.Guest{Account: f.account, Org: "acme", Member: "rani"}
	f.Happened(access.Event{Time: time.Now(), Event: "guest-connect", Result: "ok", Guest: &rani})
	f.Service.mu.Lock()
	// a.mu is held, so nothing is sent meanwhile.
	if q := f.happened[place{f.account, "acme"}]; q.of["rani"] != 1 || len(q.events) != maxOfMember-251+1 {
		t.Error(len(q.events), q.of)
	}
	f.Service.mu.Unlock()
	// Watching is told once for a while, and not again when it ends.
	tono := access.Guest{Account: f.account, Org: "acme", Member: "tono"}
	for _, event := range []string{"guest-watch", "guest-unwatch", "guest-watch"} {
		f.Happened(access.Event{Time: time.Now(), Event: event, Result: "ok", Guest: &tono, GuestDevice: "D"})
	}
	// The other way around, rani cannot push out what the others did.
	for range maxOfMember {
		f.Happened(access.Event{Time: time.Now(), Event: "control-take", Result: "ok", Guest: &rani})
	}
	f.Service.mu.Lock()
	of := map[string]int{}
	for _, e := range f.happened[place{f.account, "acme"}].events {
		of[e.Member]++
	}
	if of["tono"] != 1 || of["budi"] < maxHappened/2-1 || of["budi"]+of["rani"]+1 != maxHappened {
		t.Error(of)
	}
	f.Service.mu.Unlock()
	if body := string(must(json.Marshal(a.events))); strings.Contains(body, "secret") {
		t.Error("a name has left this computer")
	}
}

func TestWriteLog(t *testing.T) {
	s := newServer(t, "a")
	newAcme(t, s)
	f := follow(t, s)
	var b strings.Builder
	if err := f.WriteLog(t.Context(), f.account, "acme", &b); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(b.String()), "\n")
	var first, last api.LogEntry
	if err := errors.Join(json.Unmarshal([]byte(lines[0]), &first), json.Unmarshal([]byte(lines[len(lines)-1]), &last)); err != nil || len(lines) != 1200 || first.ID != 1200 || last.ID != 1 || last.Person != "Rani" {
		t.Errorf("%v: %d lines, %+v to %+v", err, len(lines), first, last)
	}
}

// wikis writes down what it is told.
type wikis struct {
	mu     sync.Mutex
	news   []map[string]string
	silent int
	kept   []string
	block  error
}

func (w *wikis) News(_ string, versions map[string]string, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err != nil {
		w.silent++
		return
	}
	w.news = append(w.news, versions)
}

func (w *wikis) Keep(account string, orgs ...string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.kept = append(w.kept, fmt.Sprint(len(orgs)))
	return w.block
}

func (w *wikis) Only(...string) error        { return nil }
func (w *wikis) Rename(string, string) error { return nil }

func (w *wikis) last() map[string]string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.news) == 0 {
		return map[string]string{"none": ""}
	}
	return w.news[len(w.news)-1]
}

// The news about wikis is passed on, and a wiki that fails does not hold up the news about who was removed.
func TestFollowWiki(t *testing.T) {
	s := newServer(t, "a")
	a := newAcme(t, s)
	f := &following{lab: newLab(t, s)}
	f.store = must(guests.Open(guests.Config{Grants: f.vault.File("grants.json"), Known: f.vault.File("known.json"), Met: f.vault.File("met.json")}))
	w, b, boards := &wikis{block: errors.New("the disk is full")}, &helpers{}, &wikis{}
	f.cfg.Sharing, f.cfg.Memberships, f.cfg.Wiki, f.cfg.Bots, f.cfg.Boards = f.store, f.vault.File("memberships.json"), w, b, boards
	f.cfg.Report = func(string, string) api.HostReport { return api.HostReport{} }
	f.Service = New(f.cfg)
	f.start(t)
	f.account = must(f.SignIn(t.Context(), s.URL))
	eventually(t, "certificates", func() bool { _, _, err := f.Certificate("", "acme", cert.Host); return err == nil })
	eventually(t, "an older server", func() bool { return w.last() == nil })
	a.mu.Lock()
	if a.asked == nil {
		t.Error("the app does not say that it knows wikis")
	}
	if a.askedBoards == nil || boards.last() != nil {
		t.Error("boards", a.askedBoards, boards.last())
	}
	a.mu.Unlock()

	a.change(func() { a.wiki = map[string]string{"acme": "tag.1"} })
	eventually(t, "a version", func() bool { return w.last()["acme"] == "tag.1" })
	a.change(func() { a.wiki = map[string]string{"acme": "tag.2"} })
	eventually(t, "the next version", func() bool { return w.last()["acme"] == "tag.2" })
	a.change(func() { a.boards = map[string]string{"acme": "tag.7"} })
	eventually(t, "a version of the boards", func() bool { return boards.last()["acme"] == "tag.7" && w.last()["acme"] == "tag.2" })

	f.shares(t, "budi")
	a.change(func() { a.list.Number++; a.list.Members["budi"] = revocation.All })
	eventually(t, "a removal", func() bool { return f.removed("budi") })

	a.change(func() { a.down = true })
	eventually(t, "silence", func() bool { w.mu.Lock(); defer w.mu.Unlock(); return w.silent > 0 })
	a.change(func() { a.down = false; a.member = ""; a.wiki = map[string]string{} })
	eventually(t, "leaving", func() bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		return len(w.kept) > 0 && w.kept[len(w.kept)-1] == "0" && len(f.store.Grants()) == 0
	})
	boards.mu.Lock()
	if len(boards.kept) == 0 || boards.kept[len(boards.kept)-1] != "0" {
		t.Error("the boards stay, because a wiki does:", boards.kept)
	}
	boards.mu.Unlock()
	version := "tag.1"
	a.change(func() { a.bots = &version })
	eventually(t, "the bots", func() bool { return b.has("news tag.1") })
	if !b.has("news old") || !b.has("news silent") {
		t.Error(b.told)
	}
	w.mu.Lock()
	w.block = nil
	w.mu.Unlock()
	first := f.account
	f.markSignedOut(first)
	f.account = must(f.SignIn(t.Context(), s.URL))
	if !b.has("rename " + first + " " + f.account) {
		t.Error(b.told)
	}
	if err := f.SignOut(t.Context(), f.account, true); err != nil {
		t.Fatal(err)
	}
	// Nothing may look as if the computer had been removed by somebody.
	b.mu.Lock()
	defer b.mu.Unlock()
	// The news can come at any time. The bots do not listen to it between the two holds.
	told := slices.DeleteFunc(slices.Clone(b.told), func(s string) bool { return strings.HasPrefix(s, "news ") })
	if got := strings.Join(told[len(told)-3:], ", "); got != "hold "+f.account+" true, leave "+f.account+" true, hold "+f.account+" false" {
		t.Error(got)
	}
}

// helpers writes down what the bots are told.
type helpers struct {
	mu   sync.Mutex
	told []string
}

func (h *helpers) add(what ...any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.told = append(h.told, strings.TrimSpace(fmt.Sprintln(what...)))
}

func (h *helpers) has(what string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Contains(h.told, what)
}

func (h *helpers) News(_ string, version *string, err error) {
	switch {
	case err != nil:
		h.add("news silent")
	case version == nil:
		h.add("news old")
	default:
		h.add("news " + *version)
	}
}
func (h *helpers) Hold(account string, on bool) { h.add("hold", account, on) }
func (h *helpers) Leave(account string, remove bool) error {
	h.add("leave", account, remove)
	return nil
}
func (h *helpers) Rename(from, to string) error { h.add("rename", from, to); return nil }
