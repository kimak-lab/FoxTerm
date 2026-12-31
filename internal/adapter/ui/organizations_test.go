package ui

import (
	"crypto/ed25519"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"foxterm/internal/adapter/remote/host"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/locale"
	"foxterm/internal/domain/session"
	"foxterm/internal/infra/hostkeys"
	"foxterm/internal/usecase/guests"
	"foxterm/internal/usecase/orgs"
	"foxterm/protocol/cert"
	"foxterm/protocol/revocation"
)

func TestShare(t *testing.T) {
	v := hostkeys.Vault(t.TempDir())
	store, err := guests.Open(guests.Config{Grants: v.File("grants.json"), Known: v.File("known.json"), Met: v.File("met.json")})
	if err != nil {
		t.Fatal(err)
	}
	_, key, _ := ed25519.GenerateKey(nil)
	root, err := cert.NewRoot("acme", key, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	list, err := revocation.Sign(key, revocation.List{Org: "acme", Epoch: 1, Number: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Learn("a", "acme", root.Raw, nil, list); err != nil {
		t.Fatal(err)
	}
	projects := []session.Project{{ID: "shop", Name: "Shop", Path: "/src/shop"}, {ID: "docs", Name: "Docs", Path: "/src/docs"}}
	s := &OrganizationsService{guests: store, projects: func() []session.Project { return projects }}
	good := ShareRequest{Account: "a", Org: "acme", Member: "budi", Name: "Budi", Role: access.Viewer, Project: "shop", Path: "/src/shop", Expires: time.Now().Add(time.Hour)}
	with := func(fn func(*ShareRequest)) ShareRequest { r := good; fn(&r); return r }

	for name, r := range map[string]ShareRequest{
		"a project of another computer": with(func(r *ShareRequest) { r.Project = "laptop/shop" }),
		"nobody":                        with(func(r *ShareRequest) { r.Member = "" }),
		"an unknown organization":       with(func(r *ShareRequest) { r.Org = "other" }),
		"an unknown server":             with(func(r *ShareRequest) { r.Account = "b" }),
		"a time that has passed":        with(func(r *ShareRequest) { r.Expires = time.Now().Add(-time.Hour) }),
		"no role":                       with(func(r *ShareRequest) { r.Role = "" }),
		"the role of the owner":         with(func(r *ShareRequest) { r.Role = access.Owner }),
		"full access without a name":    with(func(r *ShareRequest) { r.Role = access.Full }),
		"full access, another name":     with(func(r *ShareRequest) { r.Role, r.Typed = access.Full, "Rani" }),
		"full access for a group":       with(func(r *ShareRequest) { r.Role, r.Typed, r.Member, r.Group = access.Full, "Budi", "", "g1" }),
		"a person and a group":          with(func(r *ShareRequest) { r.Group = "g1" }),
		"without a time":                with(func(r *ShareRequest) { r.Expires = time.Time{} }),
	} {
		if err := s.Share(r); err == nil {
			t.Errorf("shared with %s", name)
		}
	}
	// An agent can move a project while the user looks at the dialog.
	if err := s.Share(with(func(r *ShareRequest) { r.Path = "/src/old" })); !errors.Is(err, session.ErrMoved) {
		t.Errorf("a folder that the user has not seen: %v", err)
	}
	if len(store.Grants()) != 0 {
		t.Fatal(store.Grants())
	}

	if err := s.Share(good); err != nil {
		t.Fatal(err)
	}
	if g := store.Grants(); len(g) != 1 || g[0].Role != access.Viewer || g[0].Path != "/src/shop" {
		t.Fatalf("%+v", g)
	}
	if ids := s.SharedProjects(); !slices.Equal(ids, []string{"shop"}) {
		t.Error(ids)
	}
	projects[0].Path = "/src/elsewhere"
	if list, err := s.Shares("shop"); err != nil || len(list) != 1 || !list[0].Moved || len(s.SharedProjects()) != 0 {
		t.Errorf("after it has moved: %+v, %v, %v", list, err, s.SharedProjects())
	}
	projects[0].Path = "/src/shop"
	if err := s.Unshare("a", "acme", "budi", "", "docs"); err != nil || len(store.Grants()) != 1 {
		t.Error("another project was taken", err)
	}
	if err := s.Unshare("a", "acme", "budi", "", "shop"); err != nil || len(store.Grants()) != 0 {
		t.Error(err, store.Grants())
	}

	// A person and a group are apart, and full access takes the name.
	for _, r := range []ShareRequest{with(func(r *ShareRequest) { r.Role, r.Typed = access.Full, " budi " }), with(func(r *ShareRequest) { r.Member, r.Group, r.Name = "", "g1", "Backend" })} {
		if err := s.Share(r); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Unshare("a", "acme", "", "g1", "shop"); err != nil || len(store.Grants()) != 1 || store.Grants()[0].Role != access.Full {
		t.Errorf("%v, %+v", err, store.Grants())
	}

	// Where nothing can be shared, such as in a session of an AI.
	s.guests = nil
	if list, err := s.Shares("shop"); err != nil || len(list) != 0 || len(s.SharedProjects()) != 0 {
		t.Error(list, err)
	}
	if s.Share(good) == nil || s.Unshare("a", "acme", "budi", "", "shop") == nil {
		t.Error("shared without a store")
	}
}

func TestMoveProject(t *testing.T) {
	v := hostkeys.Vault(t.TempDir())
	store, err := guests.Open(guests.Config{Grants: v.File("grants.json"), Known: v.File("known.json"), Met: v.File("met.json"), Homes: v.File("homes.json")})
	if err != nil {
		t.Fatal(err)
	}
	s := &OrganizationsService{guests: store, projects: func() []session.Project { return []session.Project{{ID: "shop", Name: "Shop", Path: "/src/shop"}} }}
	if err := s.MoveProject("shop", "a", "acme"); err != nil {
		t.Fatal(err)
	}
	if h := s.ProjectHomes(); len(h) != 1 || h[0].Project != "shop" || h[0].Org != "acme" {
		t.Error(h)
	}
	if s.MoveProject("laptop:shop", "a", "acme") == nil || s.MoveProject("shop", "a", "") == nil {
		t.Error("moved a project of another computer, or to no organization of a server")
	}

	// Its name only helps somebody who is in several.
	list := []orgs.Membership{{Account: "a", Org: "acme", Name: "Acme"}}
	name := func(project string) string {
		return organizationOf(store, func() ([]orgs.Membership, error) { return list, nil }, project)
	}
	if got := name("shop"); got != "" {
		t.Errorf("in one organization: %q", got)
	}
	list = append(list, orgs.Membership{Account: "b", Org: "acme", Name: "Another"})
	if got := name("shop"); got != "Acme" {
		t.Errorf("%q", got)
	}
	if got := name("docs"); got != "Acme" {
		t.Errorf("a project without a home belongs to the first: %q", got)
	}
	if organizationOf(nil, nil, "shop") != "" {
		t.Error("a name without a store")
	}

	// An agent chooses one for a new project, and cannot move it after that.
	if err := placeProject(store, "new", guests.Place{Account: "b", Org: "acme"}); err != nil || name("new") != "Another" {
		t.Error(err, name("new"))
	}
	if placeProject(store, "new", guests.Place{Account: "a", Org: "acme"}) == nil || name("new") != "Another" {
		t.Error("an agent moved a project")
	}
	if placeProject(nil, "new", guests.Place{Account: "a", Org: "acme"}) == nil {
		t.Error("placed without a store")
	}
	if err := store.ForgetProject("new"); err != nil {
		t.Fatal(err)
	}

	if err := s.MoveProject("shop", "", ""); err != nil || len(s.ProjectHomes()) != 0 {
		t.Error(err, s.ProjectHomes())
	}
	s.guests = nil
	if s.MoveProject("shop", "a", "acme") == nil || len(s.ProjectHomes()) != 0 {
		t.Error("moved without a store")
	}
}

func TestGuestMessage(t *testing.T) {
	m := guestMessage(locale.English, host.GuestConnection{Device: "d", Name: "Budi <budi@example.com>", Computer: "laptop", Address: "10.0.0.7"}, []string{"shop", "docs", "api", "more"}, false, true)
	for _, want := range []string{"Budi", "budi@example.com"} {
		if !strings.Contains(m.title, want) {
			t.Errorf("%q does not say %q", m.title, want)
		}
	}
	for _, want := range []string{"laptop", "10.0.0.7", "shop, docs, api and more", "can watch"} {
		if !strings.Contains(m.body, want) {
			t.Errorf("%q does not say %q", m.body, want)
		}
	}
	// Whoever connects chooses the name of their computer.
	m = guestMessage(locale.English, host.GuestConnection{Device: "d", Name: "Budi", Computer: "<b>x</b>\n\u202e" + strings.Repeat("y", 5000), Address: "10.0.0.7"}, nil, true, false)
	if strings.ContainsAny(m.title+m.body, "\n\u202e") || len(m.body) > 600 || !strings.Contains(m.body, "10.0.0.7") || !strings.Contains(m.body, "stop sharing") {
		t.Errorf("%d bytes: %q", len(m.body), m.body)
	}
}

func TestLogName(t *testing.T) {
	now := time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)
	for org, want := range map[string]string{"Acme": "acme", "../../etc": "etc", "Größe & Co": "gr--e---co", "工房": "organization", strings.Repeat("a", 90): strings.Repeat("a", 40)} {
		if got := logName(org, now); got != want+"-log-2026-12-29.jsonl" {
			t.Errorf("%q: %q", org, got)
		}
	}
}
