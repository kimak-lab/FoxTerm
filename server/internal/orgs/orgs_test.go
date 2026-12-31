package orgs_test

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"foxterm/protocol/api"
	"foxterm/server/internal/orgs"
	"foxterm/server/internal/testdb"
	"foxterm/server/internal/testkit"
)

func TestMain(m *testing.M) { testdb.Main(m) }

func turnOn(t *testing.T, s *testkit.Server, owner *testkit.App, org string) (by orgs.Directed, token string) {
	t.Helper()
	var d api.Directory
	if err := owner.Do(t.Context(), "POST", testkit.Path(api.PathDirectory, org), nil, &d); err != nil {
		t.Fatal(err)
	}
	by, err := s.Orgs.ForDirectory(t.Context(), org, d.Token)
	if err != nil {
		t.Fatal(err)
	}
	return by, d.Token
}

// If the check of roles is broken, the database alone still keeps organizations apart.
func TestOnlyTheDatabase(t *testing.T) {
	s := testkit.NewServer(t)
	ctx := t.Context()
	op := s.Operator(t)
	a, rani := s.Org(t, op, "Secret A", "rani")
	b, budi := s.Org(t, op, "B", "budi")
	aliID, ali := s.Join(t, rani, a, "ali", api.Member)
	var inv, waiting api.Invitation
	for _, i := range []*api.Invitation{&inv, &waiting} {
		if err := rani.Do(ctx, "POST", testkit.Path(api.PathInvitations, a), api.InviteRequest{Email: "x@example.com", Role: api.Member}, i); err != nil {
			t.Fatal(err)
		}
	}
	sari := s.SignInAs(t, map[string]any{"sub": "sari", "name": "Sari", "email": "x@example.com"})
	if err := sari.Do(ctx, "POST", api.PathAccept, api.InvitationRequest{Secret: waiting.Link}, nil); err != nil {
		t.Fatal(err)
	}
	db, err := pgx.Connect(ctx, s.Owner)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(ctx)
	dump := func() string {
		t.Helper()
		var out string
		if err := db.QueryRow(ctx, `SELECT (SELECT json_agg(o ORDER BY id) FROM organizations o WHERE id = $1)::text || (SELECT json_agg(m ORDER BY id) FROM members m WHERE org = $1)::text
			|| (SELECT json_agg(i ORDER BY id) FROM invitations i WHERE org = $1)::text || coalesce((SELECT json_agg(r ORDER BY id) FROM revoked r WHERE org = $1)::text, '') || coalesce((SELECT json_agg(h ORDER BY device) FROM hosts h WHERE org = $1)::text, '')
			|| coalesce((SELECT json_agg(x ORDER BY project) FROM shares x WHERE org = $1)::text, '') || (SELECT json_agg(x ORDER BY id) FROM groups x WHERE org = $1)::text || (SELECT json_agg(x) FROM group_members x WHERE org = $1)::text
			|| coalesce((SELECT json_agg(x) FROM group_shares x WHERE org = $1)::text, '') || (SELECT json_agg(x) FROM policies x WHERE org = $1)::text || (SELECT json_agg(x ORDER BY id) FROM log x WHERE org = $1)::text
			|| (SELECT json_agg(to_jsonb(x) - 'called') FROM directories x WHERE org = $1)::text || (SELECT json_agg(x ORDER BY id) FROM directory_users x WHERE org = $1)::text
			|| (SELECT json_agg(x) FROM directory_groups x WHERE org = $1)::text || (SELECT json_agg(x) FROM directory_group_members x WHERE org = $1)::text`, a).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	var ops api.Group
	if err := rani.Do(ctx, "POST", testkit.Path(api.PathGroups, a), api.GroupRequest{Name: "Secret group", Members: []string{aliID}}, &ops); err != nil {
		t.Fatal(err)
	}
	if err := rani.Do(ctx, "PUT", testkit.Path(api.PathPolicy, a), api.Policy{MaxDays: 77}, nil); err != nil {
		t.Fatal(err)
	}
	if err := rani.Do(ctx, "PUT", testkit.Path(api.PathHost, a), api.HostReport{Addresses: []string{"10.0.0.1"}, Port: 1, Shares: []api.Share{{Member: aliID, Project: "p"}, {Group: ops.ID, Project: "q"}}}, nil); err != nil {
		t.Fatal(err)
	}
	who := func(app *testkit.App) orgs.Who {
		var me api.Me
		if err := app.Do(ctx, "GET", api.PathMe, nil, &me); err != nil {
			t.Fatal(err)
		}
		return orgs.Who{Person: me.Person.ID, Device: app.Device(), Key: string(app.Key.Public().(ed25519.PublicKey))}
	}
	dirA, _ := turnOn(t, s, rani, a)
	dirB, tokenB := turnOn(t, s, budi, b)
	user, err := s.Orgs.AddDirectoryUser(ctx, dirA, orgs.DirectoryUser{UserName: "ali@example.com", Active: true})
	if err != nil {
		t.Fatal(err)
	}
	team, err := s.Orgs.AddDirectoryGroup(ctx, dirA, orgs.DirectoryGroup{Name: "Secret team", Members: map[string]string{user.ID: ""}})
	if err != nil {
		t.Fatal(err)
	}
	thief, operator := who(budi), who(op)
	before := dump()
	o := s.Orgs
	o.Break()

	// It really is broken: in their own organization, a member can do what they may not.
	if _, err := o.Invite(ctx, who(ali), a, api.InviteRequest{Email: "test@example.com", Role: api.Owner}); err != nil {
		t.Fatal("the check still works, so this test shows nothing:", err)
	}
	before = dump()
	// And the log only shows a member what they did, or what was about them.
	if l, err := o.Log(ctx, who(ali), a, 0, 0); err != nil || len(l) == 0 || slices.ContainsFunc(l, func(e api.LogEntry) bool {
		return e.Person != "ali" && e.Subject != "ali" && e.Event != "group-create" && e.Event != "invitation-approve"
	}) {
		t.Errorf("%+v, %v", l, err)
	}

	// The directory of B, also when it says that it is the one of A.
	for _, d := range []orgs.Directed{dirB, orgs.Pretend(a, tokenB), orgs.Pretend(a, "")} {
		all := orgs.DirectoryFind{Limit: 100}
		users, n, _ := o.DirectoryUsers(ctx, d, all)
		groups, m, _ := o.DirectoryGroups(ctx, d, all)
		u, err1 := o.DirectoryUser(ctx, d, user.ID)
		g, err2 := o.DirectoryGroup(ctx, d, team.ID)
		_, err3 := o.ChangeDirectoryUser(ctx, d, user.ID, func(u *orgs.DirectoryUser) error { u.Active = false; return nil })
		_, err4 := o.ChangeDirectoryGroup(ctx, d, team.ID, func(g *orgs.DirectoryGroup) error { clear(g.Members); return nil })
		_, err5 := o.AddDirectoryGroup(ctx, d, orgs.DirectoryGroup{Name: "x", Members: map[string]string{user.ID: ""}})
		if len(users)+len(groups)+n+m > 0 || u.ID != "" || g.ID != "" || slices.Contains([]error{err1, err2, err3, err4, err5, o.DeleteDirectoryUser(ctx, d, user.ID), o.DeleteDirectoryGroup(ctx, d, team.ID)}, nil) {
			t.Errorf("the directory of B in A: %v, %v, %v, %v", users, groups, u, g)
		}
		if now := dump(); now != before {
			t.Errorf("the directory of B has changed A:\n%s\n%s", before, now)
		}
	}

	for _, w := range []orgs.Who{thief, operator} {
		for _, org := range []string{a, b} { // the organization that they name, while the IDs are of a
			try := func(name string, fn func(context.Context) (any, error)) {
				t.Helper()
				out, err := fn(ctx)
				text, _ := json.Marshal(out)
				all := string(text) + fmt.Sprint(err)
				if w == operator { // who knows the names of all organizations
					all = strings.ReplaceAll(all, "Secret A", "")
				}
				for _, secret := range []string{"Secret A", "rani", "ali@", "Sari", aliID, inv.ID, ali.Device(), "Secret group", "Secret team", team.ID, user.ID, ops.ID, `"maxDays":77`} {
					if org == a && strings.Contains(all, secret) || org == b && strings.Contains(string(text), secret) {
						t.Errorf("%s shows %q: %s", name, secret, all)
					}
				}
				if now := dump(); now != before {
					t.Errorf("%s has changed A:\n%s\n%s", name, before, now)
					before = now
				}
			}
			try("details", func(ctx context.Context) (any, error) { return o.Details(ctx, w, org) })
			try("devices", func(ctx context.Context) (any, error) { return o.Devices(ctx, w, org, aliID) })
			try("revocations", func(ctx context.Context) (any, error) { return o.Revocations(ctx, w, org) })
			try("certify", func(ctx context.Context) (any, error) {
				_, err := o.Certify(ctx, w, org)
				if org == a && err == nil {
					t.Error("got a certificate of A")
				}
				return nil, err
			})
			try("hosts", func(ctx context.Context) (any, error) { return o.Hosts(ctx, w, org) })
			try("report", func(ctx context.Context) (any, error) {
				return nil, o.Report(ctx, w, org, api.HostReport{Addresses: []string{"10.0.0.9"}, Port: 1, Shares: []api.Share{{Member: aliID, Project: "x"}, {Group: ops.ID, Project: "x"}}})
			})
			try("policy", func(ctx context.Context) (any, error) { return o.Policy(ctx, w, org) })
			try("log", func(ctx context.Context) (any, error) { return o.Log(ctx, w, org, 0, 500) })
			try("tell", func(ctx context.Context) (any, error) {
				err := o.Told(ctx, w, org, []api.HostEvent{{ID: "1", Event: "guest-connect", Member: aliID, Device: ali.Device()}})
				if org == a && err == nil {
					t.Error("told A something")
				}
				return nil, err
			})
			try("the log after that", func(ctx context.Context) (any, error) { return o.Log(ctx, w, org, 0, 500) })
			try("make a group", func(ctx context.Context) (any, error) {
				_, err := o.SaveGroup(ctx, w, org, "", api.GroupRequest{Name: "x", Members: []string{aliID}})
				if err == nil {
					t.Error("a member of A is in a group of", org)
				}
				return nil, err
			})
			try("change a group", func(ctx context.Context) (any, error) {
				_, err := o.SaveGroup(ctx, w, org, ops.ID, api.GroupRequest{Name: "x"})
				if err == nil {
					t.Error("changed a group of A")
				}
				return nil, err
			})
			try("delete a group", func(ctx context.Context) (any, error) { return nil, o.DeleteGroup(ctx, w, org, ops.ID) })
			if org == a {
				try("the directory", func(ctx context.Context) (any, error) { return o.Directory(ctx, w, org) })
				try("turn on the directory", func(ctx context.Context) (any, error) { return o.TurnOnDirectory(ctx, w, org) })
				try("a new token", func(ctx context.Context) (any, error) { return o.NewDirectoryToken(ctx, w, org) })
				try("turn off the directory", func(ctx context.Context) (any, error) { return nil, o.TurnOffDirectory(ctx, w, org) })
				try("invite", func(ctx context.Context) (any, error) {
					_, err := o.Invite(ctx, w, org, api.InviteRequest{Email: "evil@example.com", Role: api.Owner})
					if err == nil {
						t.Error("invited to A")
					}
					return nil, err
				})
				try("set the policy", func(ctx context.Context) (any, error) {
					return nil, o.SetPolicy(ctx, w, org, orgs.NewPolicy{Policy: api.Policy{MaxDays: 1}})
				})
				try("delete", func(ctx context.Context) (any, error) { return nil, o.Delete(ctx, w, org) })
			}
			try("cancel", func(ctx context.Context) (any, error) { return nil, o.Cancel(ctx, w, org, inv.ID) })
			try("approve", func(ctx context.Context) (any, error) { return nil, o.Approve(ctx, w, org, waiting.ID) })
			try("set role", func(ctx context.Context) (any, error) { return nil, o.SetRole(ctx, w, org, aliID, api.Owner) })
			try("remove", func(ctx context.Context) (any, error) { return nil, o.Remove(ctx, w, org, aliID) })
			try("revoke device", func(ctx context.Context) (any, error) { return nil, o.RevokeDevice(ctx, w, ali.Device()) })
		}
	}
}
