package httpapi_test

import (
	"crypto/ed25519"
	"crypto/x509"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"foxterm/protocol/api"
	"foxterm/protocol/cert"
	"foxterm/protocol/revocation"
	"foxterm/server/internal/orgs"
	"foxterm/server/internal/testkit"
)

func who(t *testing.T, a *testkit.App) orgs.Who {
	return orgs.Who{Person: me(t, a).Person.ID, Device: a.Device(), Key: string(a.Key.Public().(ed25519.PublicKey))}
}

// read returns what the certificate for connecting to others says, and the list of who is out.
func read(t *testing.T, org string, c api.Certificates) (cert.Identity, revocation.List) {
	t.Helper()
	root := parse(t, c.Root)
	id, err := cert.Verify([]*x509.Certificate{parse(t, c.Client)}, root, cert.Client, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	host, err := cert.Verify([]*x509.Certificate{parse(t, c.Host)}, root, cert.Host, time.Now())
	if err != nil || host.Generation != id.Generation || !slices.Equal(host.Groups, id.Groups) {
		t.Errorf("the two certificates differ: %+v, %+v, %v", id, host, err)
	}
	l, err := revocation.Open(root.PublicKey.(ed25519.PublicKey), org, c.Revoked)
	if err != nil {
		t.Fatal(err)
	}
	return id, l
}

func TestGroups(t *testing.T) {
	t.Parallel()
	s := testkit.NewServer(t)
	org, rani := s.Org(t, s.Operator(t), "A", "rani")
	budiID, budi := s.Join(t, rani, org, "budi", api.Member)
	sariID, sari := s.Join(t, rani, org, "sari", api.Admin)
	certify := func(a *testkit.App) (cert.Identity, revocation.List) {
		t.Helper()
		return read(t, org, do[api.Certificates](t, a, "POST", path(api.PathCertificates, org), nil))
	}
	save := func(a *testkit.App, id, name string, members ...string) (g api.Group, err error) {
		if id == "" {
			return g, a.Do(t.Context(), "POST", path(api.PathGroups, org), api.GroupRequest{Name: name, Members: members}, &g)
		}
		return g, a.Do(t.Context(), "PUT", path(api.PathGroup, org, id), api.GroupRequest{Name: name, Members: members}, &g)
	}
	if d := details(t, budi, org); d.Groups == nil || len(d.Groups) != 0 {
		t.Errorf("%+v", d.Groups)
	}
	first, _ := certify(budi)
	ops, err := save(sari, "", " Ops\n", sariID, budiID, budiID)
	both := slices.Sorted(slices.Values([]string{sariID, budiID}))
	if err != nil || ops.ID == "" || ops.Name != "Ops" || !slices.Equal(ops.Members, both) {
		t.Fatalf("%+v, %v", ops, err)
	}
	design, err := save(rani, "", "design")
	if err != nil || design.Members == nil {
		t.Fatalf("%+v, %v", design, err)
	}
	if d := details(t, budi, org); len(d.Groups) != 2 || d.Groups[0].Name != "design" || d.Groups[1].Name != "Ops" || !slices.Equal(d.Groups[1].Members, both) {
		t.Errorf("%+v", d.Groups)
	}
	for name, c := range map[string]struct {
		by       *testkit.App
		id, call string
		members  []string
		code     api.Code
	}{
		"member makes one":      {budi, "", "x", nil, api.CodeForbidden},
		"member joins one":      {budi, design.ID, "design", []string{budiID}, api.CodeForbidden},
		"the same name":         {rani, "", "OPS", nil, api.CodeConflict},
		"renamed to another":    {rani, design.ID, "ops", nil, api.CodeConflict},
		"no name":               {rani, "", " \n", nil, api.CodeInvalid},
		"long name":             {rani, "", strings.Repeat("é", 65), nil, api.CodeInvalid},
		"somebody else":         {rani, "", "x", []string{budiID, "NOBODY"}, api.CodeInvalid},
		"somebody else, later":  {rani, design.ID, "design", []string{"NOBODY"}, api.CodeInvalid},
		"a group that is not":   {rani, "NOGROUP", "x", nil, api.CodeNotFound},
		"the longest name":      {rani, design.ID, strings.Repeat("é", 64), nil, ""},
		"another case, itself":  {rani, ops.ID, "OPS", both, ""},
		"member deletes (id x)": {budi, "x", "x", nil, api.CodeForbidden},
	} {
		_, err := save(c.by, c.id, c.call, c.members...)
		want(t, name, err, c.code)
	}
	want(t, "member deletes", budi.Do(t.Context(), "DELETE", path(api.PathGroup, org, ops.ID), nil, nil), api.CodeForbidden)

	// ORG-35: a certificate from before is refused, and the new one has the new groups. Changing the name ends nothing.
	id, l := certify(budi)
	if !l.Revokes(budiID, first.Generation, "") || len(first.Groups) != 0 || l.Revokes(budiID, id.Generation, "") || !slices.Equal(id.Groups, []string{ops.ID}) || id.Generation != 2 {
		t.Errorf("%+v, %+v", id, l)
	}
	if id, l := certify(rani); id.Generation != 1 || l.Revokes(id.Member, 1, "") {
		t.Errorf("somebody whose groups are the same: %+v, %+v", id, l)
	}
	if _, err := save(rani, ops.ID, "Ops", sariID); err != nil {
		t.Fatal(err)
	}
	out, l := certify(budi)
	if !l.Revokes(budiID, id.Generation, "") || l.Revokes(budiID, out.Generation, "") || len(out.Groups) != 0 {
		t.Errorf("%+v, %+v", out, l)
	}
	if id, l := certify(sari); id.Generation != 2 || l.Revokes(sariID, 2, "") {
		t.Errorf("who has stayed: %+v, %+v", id, l)
	}
	want(t, "delete", sari.Do(t.Context(), "DELETE", path(api.PathGroup, org, ops.ID), nil, nil), "")
	want(t, "delete again", sari.Do(t.Context(), "DELETE", path(api.PathGroup, org, ops.ID), nil, nil), api.CodeNotFound)
	if id, l := certify(sari); !l.Revokes(sariID, 2, "") || id.Generation != 3 || len(id.Groups) != 0 {
		t.Errorf("after the end of the group: %+v, %+v", id, l)
	}

	// A certificate has to stay small.
	admin := who(t, rani)
	var last api.Group
	for i := range 51 {
		g, err := s.Orgs.SaveGroup(t.Context(), admin, org, "", api.GroupRequest{Name: fmt.Sprint("group ", i)})
		if err != nil {
			t.Fatal(err)
		}
		if i == 50 {
			last = g
			break
		}
		if _, err := s.Orgs.SaveGroup(t.Context(), admin, org, g.ID, api.GroupRequest{Name: g.Name, Members: []string{budiID}}); err != nil {
			t.Fatal(err)
		}
	}
	_, err = save(rani, last.ID, last.Name, budiID)
	want(t, "one group too many", err, api.CodeConflict)
	if id, _ := certify(budi); len(id.Groups) != 50 || !slices.IsSorted(id.Groups) {
		t.Errorf("%+v", id)
	}
	c := do[api.Certificates](t, budi, "POST", path(api.PathCertificates, org), nil)
	if len(c.Client) > 4<<10 {
		t.Error("a certificate has", len(c.Client), "bytes")
	}
}

// Two Admins change groups while a computer asks for certificates. Each generation has one set of groups, and all but the
// last one are revoked.
func TestGroupsAtOnce(t *testing.T) {
	t.Parallel()
	s := testkit.NewServer(t)
	org, rani := s.Org(t, s.Operator(t), "A", "rani")
	budiID, budi := s.Join(t, rani, org, "budi", api.Member)
	_, sari := s.Join(t, rani, org, "sari", api.Admin)
	asks := who(t, budi)
	var admins, all sync.WaitGroup
	stop := make(chan struct{})
	for _, a := range []*testkit.App{rani, sari} {
		by := who(t, a)
		admins.Go(func() {
			g, err := s.Orgs.SaveGroup(t.Context(), by, org, "", api.GroupRequest{Name: by.Person})
			if err != nil {
				t.Error(err)
			}
			for i := range 15 {
				if _, err := s.Orgs.SaveGroup(t.Context(), by, org, g.ID, api.GroupRequest{Name: by.Person, Members: []string{budiID}[:(i+1)%2]}); err != nil {
					t.Error(err)
				}
			}
		})
	}
	var mu sync.Mutex
	seen := map[int64]string{}
	for range 3 {
		all.Go(func() {
			for {
				c, err := s.Orgs.Certify(t.Context(), asks, org)
				if err != nil {
					t.Error(err)
					return
				}
				id, _ := read(t, org, c)
				text := strings.Join(id.Groups, " ")
				mu.Lock()
				if old, ok := seen[id.Generation]; ok && old != text {
					t.Errorf("generation %d has %q and %q", id.Generation, old, text)
				}
				seen[id.Generation] = text
				mu.Unlock()
				select {
				case <-stop:
					return
				default:
				}
			}
		})
	}
	admins.Wait()
	close(stop)
	all.Wait()
	c, err := s.Orgs.Certify(t.Context(), asks, org)
	if err != nil {
		t.Fatal(err)
	}
	now, l := read(t, org, c)
	if now.Generation != 31 || len(now.Groups) != 2 || l.Members[budiID] != 30 { // 15 changes by each
		t.Errorf("%+v, %+v", now, l)
	}
	t.Logf("saw %d generations", len(seen))
}

func TestSharedWithGroup(t *testing.T) {
	t.Parallel()
	s := testkit.NewServer(t)
	org, rani := s.Org(t, s.Operator(t), "A", "rani")
	budiID, budi := s.Join(t, rani, org, "budi", api.Member)
	_, sari := s.Join(t, rani, org, "sari", api.Admin)
	raniID := details(t, rani, org).Member
	phone := s.SignIn(t, "rani")
	save := func(id string, members ...string) api.Group {
		t.Helper()
		if id == "" {
			return do[api.Group](t, sari, "POST", path(api.PathGroups, org), api.GroupRequest{Name: "Ops", Members: members})
		}
		return do[api.Group](t, sari, "PUT", path(api.PathGroup, org, id), api.GroupRequest{Name: "Ops", Members: members})
	}
	ops := save("", raniID, budiID)
	report := func(shares ...api.Share) error {
		return rani.Do(t.Context(), "PUT", path(api.PathHost, org), api.HostReport{Addresses: []string{"10.0.0.1"}, Port: 1, Relay: true, Shares: shares}, nil)
	}
	sees := func(what string, a *testkit.App, yes bool) {
		t.Helper()
		if l := do[[]api.Host](t, a, "GET", path(api.PathHosts, org), nil); (len(l) == 1) != yes {
			t.Errorf("%s: %+v", what, l)
		}
		code := api.CodeNotFound
		if yes {
			code = ""
		}
		want(t, what+", over the internet", a.Do(t.Context(), "POST", path(api.PathTicket, org), api.TicketRequest{Host: rani.Device()}, nil), code)
	}
	version := func(a *testkit.App) string {
		return do[api.Versions](t, a, "POST", api.PathWatch, api.Versions{}).Organizations[org]
	}
	want(t, "both", report(api.Share{Member: budiID, Group: ops.ID, Project: "p"}), api.CodeInvalid)
	want(t, "neither", report(api.Share{Project: "p"}), api.CodeInvalid)
	before, others := version(budi), version(sari)
	want(t, "a group, and one that is gone", report(api.Share{Group: ops.ID, Project: "p"}, api.Share{Group: "GONE", Project: "p"}), "")
	if version(budi) == before || version(sari) != others {
		t.Error("Watch tells the wrong ones about what is shared with a group")
	}
	sees("in the group", budi, true)
	sees("not in the group", sari, false)
	sees("the owner, on another computer", phone, false)
	save(ops.ID, raniID)
	sees("after leaving the group", budi, false)
	save(ops.ID, budiID)
	sees("back in the group", budi, true)
	want(t, "with the member instead", report(api.Share{Member: budiID, Project: "p"}), "")
	save(ops.ID)
	sees("with the member", budi, true)
	save(ops.ID, budiID)
	want(t, "with the group again", report(api.Share{Group: ops.ID, Project: "p"}), "")
	do[any](t, sari, "DELETE", path(api.PathGroup, org, ops.ID), nil)
	sees("after the end of the group", budi, false)
}

func TestPolicy(t *testing.T) {
	t.Parallel()
	s := testkit.NewServer(t)
	op := s.Operator(t)
	org, rani := s.Org(t, op, "A", "rani")
	_, budi := s.Join(t, rani, org, "budi", api.Member)
	_, sari := s.Join(t, rani, org, "sari", api.Admin)
	get := func() api.Policy { return do[api.Policy](t, budi, "GET", path(api.PathPolicy, org), nil) }
	put := func(a *testkit.App, p api.Policy) error {
		return a.Do(t.Context(), "PUT", path(api.PathPolicy, org), p, nil)
	}
	if p := get(); p != (api.Policy{}) {
		t.Errorf("%+v", p)
	}
	want(t, "the operator", op.Do(t.Context(), "GET", path(api.PathPolicy, org), nil, nil), api.CodeNotFound)
	want(t, "a member", put(budi, api.Policy{}), api.CodeForbidden)
	want(t, "no such role", put(rani, api.Policy{MaxRole: "owner"}), api.CodeInvalid)
	want(t, "too many days", put(rani, api.Policy{MaxDays: 3651}), api.CodeInvalid)
	want(t, "days before now", put(rani, api.Policy{MaxDays: -1}), api.CodeInvalid)
	p := api.Policy{MaxRole: "proposer", MaxDays: 30, ConfirmAgents: true, NoScreens: true, NoWikiAgents: true}
	want(t, "an Admin", put(sari, p), "")
	if d, c := details(t, budi, org).Policy, do[api.Certificates](t, budi, "POST", path(api.PathCertificates, org), nil).Policy; get() != p || d != p || c != p {
		t.Errorf("%+v, %+v, %+v", get(), d, c)
	}
	version := func() map[string]string {
		return do[api.Versions](t, budi, "POST", api.PathWatch, api.Versions{}).Organizations
	}
	before := version()
	want(t, "the same", put(rani, p), "")
	if now := version(); !maps.Equal(now, before) {
		t.Error("everybody hears of nothing")
	}
	// An app from before the wiki does not know of a part of it.
	want(t, "an old app", rani.Do(t.Context(), "PUT", path(api.PathPolicy, org), map[string]any{"maxDays": 30}, nil), "")
	if p := get(); p != (api.Policy{MaxDays: 30, NoWikiAgents: true}) {
		t.Errorf("an old app has changed what it does not know: %+v", p)
	}
	before = version()
	want(t, "none again", put(rani, api.Policy{}), "")
	if get() != (api.Policy{}) || maps.Equal(version(), before) {
		t.Errorf("%+v", get())
	}
}

// Whoever waits hears of changes in the organization itself, also when they are not in the group.
func TestWatchOrganization(t *testing.T) {
	t.Parallel()
	s := testkit.NewServer(t)
	org, rani := s.Org(t, s.Operator(t), "A", "rani")
	budiID, budi := s.Join(t, rani, org, "budi", api.Member)
	_, sari := s.Join(t, rani, org, "sari", api.Member)
	var ops api.Group
	seen := do[api.Versions](t, sari, "POST", api.PathWatch, api.Versions{}).Organizations
	for _, c := range []struct {
		name string
		do   func()
	}{
		{"a group", func() {
			ops = do[api.Group](t, rani, "POST", path(api.PathGroups, org), api.GroupRequest{Name: "Ops"})
		}},
		{"another name of it", func() {
			do[any](t, rani, "PUT", path(api.PathGroup, org, ops.ID), api.GroupRequest{Name: "Operations"})
		}},
		{"its members", func() {
			do[any](t, rani, "PUT", path(api.PathGroup, org, ops.ID), api.GroupRequest{Name: "Operations", Members: []string{budiID}})
		}},
		{"the end of it", func() { do[any](t, rani, "DELETE", path(api.PathGroup, org, ops.ID), nil) }},
		{"the policy", func() { do[any](t, rani, "PUT", path(api.PathPolicy, org), api.Policy{MaxDays: 3}) }},
		{"a role", func() {
			do[any](t, rani, "PATCH", path(api.PathMember, org, budiID), api.ChangeMember{Role: api.Admin})
		}},
		{"somebody new", func() { s.Join(t, rani, org, "ali", api.Member) }},
		{"another name", func() {
			s.SignInAs(t, map[string]any{"sub": "id-budi", "name": "Budi S.", "email": "budi@example.com", "email_verified": true})
		}},
		{"who leaves", func() { do[any](t, budi, "DELETE", path(api.PathMember, org, budiID), nil) }},
	} {
		heard := make(chan map[string]string, 1)
		go func() {
			var v api.Versions
			if err := sari.Do(t.Context(), "POST", api.PathWatch, api.Versions{Organizations: seen}, &v); err != nil {
				t.Error(err)
			}
			heard <- v.Organizations
		}()
		time.Sleep(100 * time.Millisecond) // until it waits
		c.do()
		select {
		case now := <-heard:
			if maps.Equal(now, seen) {
				t.Errorf("%s: woken for nothing", c.name)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: not heard", c.name)
		}
		seen = do[api.Versions](t, sari, "POST", api.PathWatch, api.Versions{}).Organizations // some change more than once
	}
}
