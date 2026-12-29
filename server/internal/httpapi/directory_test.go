package httpapi_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"foxterm/protocol/api"
	"foxterm/protocol/cert"
	"foxterm/protocol/revocation"
	"foxterm/server/internal/orgs"
	"foxterm/server/internal/signer"
	"foxterm/server/internal/store"
	"foxterm/server/internal/testdb"
	"foxterm/server/internal/testkit"
)

// company is the directory of one, such as Okta or Entra.
type company struct {
	t          *testing.T
	url, token string
}

func turnOn(t *testing.T, owner *testkit.App, org string) company {
	t.Helper()
	d := do[api.Directory](t, owner, "POST", path(api.PathDirectory, org), nil)
	if !d.On || d.URL != owner.Server+"/scim/v2/"+org || len(d.Token) != 52 {
		t.Fatalf("%+v", d)
	}
	return company{t, d.URL, d.Token}
}

func (c company) ask(method, path, body string) (int, map[string]any) {
	c.t.Helper()
	r, err := http.NewRequestWithContext(c.t.Context(), method, c.url+path, strings.NewReader(body))
	if err != nil {
		c.t.Fatal(err)
	}
	r.Header.Set("Content-Type", "application/scim+json")
	if c.token != "" {
		r.Header.Set("Authorization", "Bearer "+c.token)
	}
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	text, _ := io.ReadAll(res.Body)
	var out map[string]any
	if len(text) > 0 && (json.Unmarshal(text, &out) != nil || res.Header.Get("Content-Type") != "application/scim+json") {
		c.t.Errorf("%s %s: %s %s", method, path, res.Header.Get("Content-Type"), text)
	}
	if res.StatusCode >= 400 && (out["status"] != fmt.Sprint(res.StatusCode) || out["detail"] == "" || !strings.Contains(string(text), "2.0:Error")) {
		c.t.Errorf("%s %s: not an error of SCIM: %s", method, path, text)
	}
	return res.StatusCode, out
}

// must returns the ID in the answer, or how many there are in a list.
func (c company) must(status int, method, path, body string) string {
	c.t.Helper()
	got, out := c.ask(method, path, body)
	if got != status {
		c.t.Fatalf("%s %s %s: %d instead of %d, %v", method, path, body, got, status, out)
	}
	if n, ok := out["totalResults"]; ok {
		return fmt.Sprint(n)
	}
	id, _ := out["id"].(string)
	return id
}

// user is what Entra sends for somebody new.
func (c company) user(name string) string {
	c.t.Helper()
	return c.must(201, "POST", "/Users", fmt.Sprintf(`{"schemas": ["urn:ietf:params:scim:schemas:core:2.0:User", "urn:ietf:params:scim:schemas:extension:enterprise:2.0:User"], "externalId": "ext-%s", "userName": "%[1]s@example.com",
		"active": true, "emails": [{"primary": true, "type": "work", "value": "%[1]s@example.com"}], "name": {"givenName": "%[1]s", "familyName": "X"}, "title": "Boss", "meta": {"resourceType": "User"}}`, name))
}

func patchOp(ops string) string {
	return `{"schemas": ["urn:ietf:params:scim:api:messages:2.0:PatchOp"], "Operations": [` + ops + `]}`
}

const off, on = `{"op": "Replace", "path": "active", "value": "False"}`, `{"op": "Replace", "path": "active", "value": "True"}`

func in(t *testing.T, a *testkit.App, org string) (member string) {
	t.Helper()
	for _, o := range me(t, a).Organizations {
		if o.ID == org {
			return o.Member
		}
	}
	return ""
}

func unverified(name, sub string) map[string]any {
	return map[string]any{"sub": sub, "name": name, "email": name + "@example.com"}
}

func TestDirectoryToken(t *testing.T) {
	t.Parallel()
	s := testkit.NewServer(t)
	op := s.Operator(t)
	org, rani := s.Org(t, op, "A", "rani")
	other, eve := s.Org(t, op, "B", "eve")
	aliID, ali := s.Join(t, rani, org, "ali", api.Admin)
	all := []struct{ method, path string }{{"GET", api.PathDirectory}, {"POST", api.PathDirectory}, {"POST", api.PathDirectoryToken}, {"DELETE", api.PathDirectory}}
	for _, r := range all {
		want(t, "an Admin: "+r.method+r.path, ali.Do(t.Context(), r.method, path(r.path, org), nil, nil), api.CodeForbidden)
		want(t, "the operator: "+r.method+r.path, op.Do(t.Context(), r.method, path(r.path, org), nil, nil), api.CodeNotFound)
	}
	if d := do[api.Directory](t, rani, "GET", path(api.PathDirectory, org), nil); d.On || d.URL != "" {
		t.Errorf("%+v", d)
	}
	want(t, "a new token while it is off", rani.Do(t.Context(), "POST", path(api.PathDirectoryToken, org), nil, nil), api.CodeConflict)
	want(t, "off while it is off", rani.Do(t.Context(), "DELETE", path(api.PathDirectory, org), nil, nil), api.CodeConflict)
	c, b := turnOn(t, rani, org), turnOn(t, eve, other)
	want(t, "on again", rani.Do(t.Context(), "POST", path(api.PathDirectory, org), nil, nil), api.CodeConflict)
	if d := do[api.Directory](t, rani, "GET", path(api.PathDirectory, org), nil); !d.On || d.Token != "" || d.NoToken || d.Maker != "rani" || !d.Called.IsZero() || time.Since(d.Since) > time.Minute {
		t.Errorf("%+v", d)
	}
	budi := c.user("budi")
	c.must(200, "GET", "/ServiceProviderConfig", "")
	if n := c.must(200, "GET", "/ResourceTypes", ""); n != "2" || c.must(200, "GET", "/Schemas", "") != "2" {
		t.Error(n)
	}
	c.must(200, "GET", "/Schemas/urn:ietf:params:scim:schemas:core:2.0:User", "")
	c.must(404, "POST", "/Bulk", "{}")

	// Whoever has no good token learns nothing, also not whether there is such an organization.
	refused := func(name string, x company) {
		t.Helper()
		_, first := x.ask("GET", "/Users", "")
		for _, r := range [][2]string{{"GET", "/Users/" + budi}, {"DELETE", "/Users/" + budi}, {"PATCH", "/Users/" + budi}, {"POST", "/Users"}, {"GET", "/Groups"}, {"GET", "/ServiceProviderConfig"}} {
			if status, out := x.ask(r[0], r[1], patchOp(off)); status != 401 || fmt.Sprint(out) != fmt.Sprint(first) {
				t.Errorf("%s: %v: %d %v", name, r, status, out)
			}
		}
		if _, nowhere := (company{t, s.URL + "/scim/v2/NOSUCHORG", x.token}).ask("GET", "/Users", ""); fmt.Sprint(nowhere) != fmt.Sprint(first) {
			t.Errorf("%s: %v | %v", name, first, nowhere)
		}
	}
	refused("no token", company{t, c.url, ""})
	refused("a guess", company{t, c.url, "guess"})
	refused("the token of another organization", company{t, c.url, b.token})
	refused("the token of a device", company{t, c.url, rani.Token})
	b.must(404, "GET", "/Users/"+budi, "")
	b.must(404, "PATCH", "/Users/"+budi, patchOp(off))
	b.must(404, "DELETE", "/Users/"+budi, "")
	b.must(400, "POST", "/Groups", `{"displayName": "x", "members": [{"value": "`+budi+`"}]}`)
	if n := b.must(200, "GET", "/Users", ""); n != "0" {
		t.Error(n, "users of another organization")
	}
	next := do[api.Directory](t, rani, "POST", path(api.PathDirectoryToken, org), nil)
	refused("the old token", c)
	if c.token = next.Token; c.must(200, "GET", "/Users", "") != "1" {
		t.Error("the new token")
	}
	if d := do[api.Directory](t, rani, "GET", path(api.PathDirectory, org), nil); d.Users != 1 || d.Joined != 0 || time.Since(d.Called) > time.Minute {
		t.Errorf("%+v", d)
	}

	// Whoever has made the token and is no Owner any more may still know it.
	do[any](t, rani, "PATCH", path(api.PathMember, org, aliID), api.ChangeMember{Role: api.Owner})
	do[any](t, ali, "PATCH", path(api.PathMember, org, details(t, rani, org).Member), api.ChangeMember{Role: api.Member})
	if d := do[api.Directory](t, ali, "GET", path(api.PathDirectory, org), nil); !d.On || d.Maker != "" {
		t.Errorf("%+v", d)
	}
	// Nobody guesses without an end.
	guess, last := company{t, c.url, "guess"}, 0
	for range 100 {
		last, _ = guess.ask("GET", "/Users", "")
	}
	if last != 429 {
		t.Error("no limit for guesses:", last)
	}
	c.must(200, "GET", "/Users", "") // from the same address
	do[any](t, ali, "DELETE", path(api.PathDirectory, org), nil)
	if status, _ := c.ask("GET", "/Users", ""); status != 401 && status != 429 {
		t.Error("the token works when it is off:", status)
	}
	text, _ := json.Marshal(log(t, ali, org, "?limit=500"))
	for _, secret := range []string{c.token, next.Token, "Bearer"} {
		if strings.Contains(string(text), secret) {
			t.Errorf("the log has %q", secret)
		}
	}
}

func TestDirectoryUsers(t *testing.T) {
	t.Parallel()
	s := testkit.NewServer(t)
	org, rani := s.Org(t, s.Operator(t), "A", "rani")
	aliID, ali := s.Join(t, rani, org, "ali", api.Admin)
	c := turnOn(t, rani, org)

	// Somebody new is only a promise until they sign in.
	budiUser := c.user("budi")
	if n := len(details(t, rani, org).List); n != 2 {
		t.Error(n, "members before budi has signed in")
	}
	budi := s.SignIn(t, "budi")
	budiID := in(t, budi, org)
	if d := details(t, budi, org); budiID == "" || d.Role != api.Member {
		t.Fatalf("%+v", d)
	}
	for body, status := range map[string]int{
		`{"userName": "BUDI@example.com"}`:                              409, // the same one
		`{"userName": "b2", "emails": [{"value": "Budi@Example.com"}]}`: 409,
		`{"userName": "b2"}`:                                            400, // nobody can sign in with this
		`{"emails": [{"value": "x@example.com"}]}`:                      400,
		`{"userName": "x@example.com", "active": "maybe"}`:              400,
		`{"userName": "` + strings.Repeat("x", 200) + `@example.com"}`:  400,
		`{"userName": "x@example.com", "externalId": "\u0000"}`:         400,
		`[]`: 400,
		`{"userName": "` + strings.Repeat("x", 3<<20) + `"}`: 413,
	} {
		if got, out := c.ask("POST", "/Users", body); got != status || got == 409 && out["scimType"] != "uniqueness" || got == 400 && out["scimType"] == nil {
			t.Errorf("%.80s: %d instead of %d, %v", body, got, status, out)
		}
	}
	for filter, n := range map[string]string{`userName eq "Budi@example.com"`: "1", `externalId eq "ext-budi"`: "1", `externalId eq "EXT-budi"`: "0", `userName eq "nobody"`: "0"} {
		if got := c.must(200, "GET", "/Users?filter="+url.QueryEscape(filter), ""); got != n {
			t.Errorf("%s: %s", filter, got)
		}
	}
	c.must(400, "GET", "/Users?filter="+url.QueryEscape(`title pr`), "")
	c.must(400, "GET", "/Users?count=x", "")
	c.must(404, "GET", "/Users/%00", "")

	// A member who has the same verified address is the same person.
	aliUser := c.user("ali")
	if got := in(t, ali, org); got != aliID {
		t.Error("another member:", got)
	}
	if d := do[api.Directory](t, rani, "GET", path(api.PathDirectory, org), nil); d.Users != 2 || d.Joined != 2 || len(d.Apart) != 0 {
		t.Errorf("%+v", d)
	}
	_, page := c.ask("GET", "/Users?startIndex=2&count=1&attributes=userName", "")
	if l := page["Resources"].([]any); page["totalResults"] != 2.0 || page["startIndex"] != 2.0 || len(l) != 1 || l[0].(map[string]any)["userName"] != "ali@example.com" || l[0].(map[string]any)["meta"] != nil {
		t.Errorf("%v", page)
	}

	// Somebody who leaves the company, as Entra says it. The certificates that budi has end too.
	before := do[api.Certificates](t, budi, "POST", path(api.PathCertificates, org), nil)
	id, l := read(t, org, before)
	if l.Revokes(budiID, id.Generation, budi.Device()) {
		t.Error("revoked too early")
	}
	do[any](t, budi, "PUT", path(api.PathHost, org), api.HostReport{Addresses: []string{"10.0.0.1"}, Port: 1, Relay: true, Shares: []api.Share{{Member: aliID, Project: "p"}}})
	do[any](t, ali, "POST", path(api.PathTicket, org), api.TicketRequest{Host: budi.Device()})
	c.must(200, "PATCH", "/Users/"+budiUser, patchOp(off))
	c.must(200, "PATCH", "/Users/"+budiUser, patchOp(off))
	out := func(what string) {
		t.Helper()
		want(t, what+": looks", budi.Do(t.Context(), "GET", path(api.PathOrg, org), nil, nil), api.CodeNotFound)
		want(t, what+": new certificates", budi.Do(t.Context(), "POST", path(api.PathCertificates, org), nil, nil), api.CodeNotFound)
		want(t, what+": relay", budi.Do(t.Context(), "POST", path(api.PathTicket, org), api.TicketRequest{}, nil), api.CodeNotFound)
	}
	out("removed")
	want(t, "to the computer of who has left", ali.Do(t.Context(), "POST", path(api.PathTicket, org), api.TicketRequest{Host: budi.Device()}, nil), api.CodeNotFound)
	if _, l := read(t, org, do[api.Certificates](t, rani, "POST", path(api.PathCertificates, org), nil)); l.Members[budiID] != revocation.All {
		t.Errorf("%+v", l)
	}
	if again := s.SignIn(t, "budi"); in(t, again, org) != "" {
		t.Error("somebody who is not active has joined")
	}
	// Back again, which is a new membership, and only after they have signed in.
	c.must(200, "PATCH", "/Users/"+budiUser, patchOp(on))
	out("before signing in")
	if budi = s.SignIn(t, "budi"); in(t, budi, org) == "" || in(t, budi, org) == budiID {
		t.Error("not a new member:", in(t, budi, org))
	}

	// If an Admin removes somebody, the directory does not bring them back by itself. An invitation does.
	do[any](t, ali, "DELETE", path(api.PathMember, org, in(t, budi, org)), nil)
	c.must(200, "PUT", "/Users/"+budiUser, `{"userName": "budi@example.com", "displayName": "Budi", "active": true}`)
	if budi = s.SignIn(t, "budi"); in(t, budi, org) != "" {
		t.Error("back without anybody who wanted it")
	}
	_, budi = s.Join(t, rani, org, "budi", api.Member)
	c.must(204, "DELETE", "/Users/"+budiUser, "")
	out("deleted")
	c.must(404, "GET", "/Users/"+budiUser, "")

	// The directory cannot touch an Owner, in no way.
	raniUser := c.user("rani")
	c.must(403, "PATCH", "/Users/"+raniUser, patchOp(off))
	c.must(403, "PUT", "/Users/"+raniUser, `{"userName": "x@example.com", "active": false}`)
	c.must(403, "DELETE", "/Users/"+raniUser, "")
	if _, u := c.ask("GET", "/Users/"+raniUser, ""); u["active"] != true || u["userName"] != "rani@example.com" || u["title"] != nil {
		t.Errorf("%v", u)
	}
	do[any](t, rani, "PATCH", path(api.PathMember, org, aliID), api.ChangeMember{Role: api.Owner})
	c.must(403, "DELETE", "/Users/"+aliUser, "")
	do[any](t, rani, "PATCH", path(api.PathMember, org, aliID), api.ChangeMember{Role: api.Admin})
	c.must(204, "DELETE", "/Users/"+aliUser, "")
	want(t, "an Admin who has left", ali.Do(t.Context(), "GET", path(api.PathOrg, org), nil, nil), api.CodeNotFound)
	if d := details(t, rani, org); len(d.List) != 1 || d.Role != api.Owner {
		t.Errorf("%+v", d)
	}
	// An address that is not active removes who has it, also in the first request.
	_, sari := s.Join(t, rani, org, "sari", api.Member)
	c.must(201, "POST", "/Users", `{"userName": "sari@example.com", "active": "False"}`)
	want(t, "who has left before", sari.Do(t.Context(), "GET", path(api.PathOrg, org), nil, nil), api.CodeNotFound)
	c.must(204, "DELETE", "/Users/"+c.find("userName", "sari@example.com"), "")

	var got []string
	for _, e := range slices.Backward(log(t, rani, org, "?limit=500")) {
		if e.Person == "the directory" && e.Email == "" && e.Device == "" {
			got = append(got, strings.Join([]string{e.Event, e.Subject, e.Role, e.Result}, "|"))
		}
	}
	if list := []string{"directory-user-add|budi@example.com|member|ok", "directory-user-add|ali@example.com|member|ok", "directory-user-connect|ali||ok",
		"member-remove|budi|member|ok", "directory-user-add|budi@example.com|member|ok", "member-remove|budi|member|ok",
		"directory-user-add|rani@example.com|member|ok", "directory-user-connect|rani||ok",
		"directory-refuse|rani|owner|an Owner cannot be removed by the directory", "directory-refuse|ali|owner|an Owner cannot be removed by the directory", "member-remove|ali|admin|ok",
		"member-remove|sari|member|ok"}; !slices.Equal(got, list) {
		t.Errorf("the log has\n%s\ninstead of\n%s", strings.Join(got, "\n"), strings.Join(list, "\n"))
	}
}

func (c company) find(by, value string) string {
	c.t.Helper()
	_, out := c.ask("GET", "/Users?filter="+url.QueryEscape(by+` eq "`+value+`"`), "")
	l, _ := out["Resources"].([]any)
	if len(l) != 1 {
		c.t.Fatal(out)
	}
	return l[0].(map[string]any)["id"].(string)
}

// Without a verified address, nobody joins by themselves, and nobody is taken for somebody else.
func TestDirectoryUnverified(t *testing.T) {
	t.Parallel()
	s := testkit.NewServer(t)
	org, rani := s.Org(t, s.Operator(t), "A", "rani")
	c := turnOn(t, rani, org)
	budiUser := c.user("budi")
	group := c.must(201, "POST", "/Groups", `{"displayName": "Ops", "members": [{"value": "`+budiUser+`"}]}`)
	waiting := func() (out []api.Invitation) {
		for _, i := range details(t, rani, org).Invitations {
			if i.Directory {
				out = append(out, i)
			}
		}
		return out
	}
	thief, budi := s.SignInAs(t, unverified("budi", "thief")), s.SignInAs(t, unverified("budi", "real"))
	l := waiting()
	if len(l) != 1 || l[0].ID == budiUser || l[0].Role != api.Member || l[0].Waiting == nil || l[0].Waiting.Name != "budi" || in(t, thief, org) != "" || in(t, budi, org) != "" {
		t.Fatalf("%+v", l)
	}
	want(t, "looks while waiting", thief.Do(t.Context(), "GET", path(api.PathOrg, org), nil, nil), api.CodeNotFound)
	want(t, "approves themselves", thief.Do(t.Context(), "POST", path(api.PathApprove, org, l[0].ID), nil, nil), api.CodeNotFound)
	do[any](t, rani, "DELETE", path(api.PathOneInvitation, org, l[0].ID), nil)
	s.SignInAs(t, unverified("budi", "thief"))
	if l := waiting(); len(l) != 0 {
		t.Errorf("who was refused waits again: %+v", l)
	}
	budi = s.SignInAs(t, unverified("budi", "real"))
	// The Owner lets in the one that they have seen, and not whoever waits by now.
	want(t, "another one waits", rani.Do(t.Context(), "POST", path(api.PathApprove, org, l[0].ID), nil, nil), api.CodeNotFound)
	do[any](t, rani, "POST", path(api.PathApprove, org, waiting()[0].ID), nil)
	if d := details(t, budi, org); d.Role != api.Member || len(d.Groups) != 1 || d.Groups[0].ID != group || !slices.Equal(d.Groups[0].Members, []string{d.Member}) {
		t.Errorf("%+v", d)
	}
	c.must(200, "PATCH", "/Users/"+budiUser, patchOp(off))
	want(t, "removed", budi.Do(t.Context(), "GET", path(api.PathOrg, org), nil, nil), api.CodeNotFound)

	// A member whose address nobody has verified stays apart, and the Owner sees that.
	var inv api.Invitation
	if err := rani.Do(t.Context(), "POST", path(api.PathInvitations, org), api.InviteRequest{Email: "sari@example.com", Role: api.Member}, &inv); err != nil {
		t.Fatal(err)
	}
	sari := s.SignInAs(t, unverified("sari", "sari"))
	do[any](t, sari, "POST", api.PathAccept, api.InvitationRequest{Secret: inv.Link})
	do[any](t, rani, "POST", path(api.PathApprove, org, inv.ID), nil)
	sariUser := c.user("sari")
	sari = s.SignInAs(t, unverified("sari", "sari"))
	state := func() []api.Apart { return do[api.Directory](t, rani, "GET", path(api.PathDirectory, org), nil).Apart }
	if l := state(); len(l) != 1 || l[0] != (api.Apart{Member: in(t, sari, org), Name: "sari", Email: "sari@example.com"}) || len(waiting()) != 0 {
		t.Errorf("%+v, %+v", l, waiting())
	}
	c.must(200, "PATCH", "/Users/"+sariUser, patchOp(off))
	if l := state(); len(l) != 1 || !l[0].Inactive || in(t, sari, org) == "" {
		t.Errorf("%+v", l)
	}
	if e := log(t, rani, org, "?limit=1")[0]; e.Event != "directory-user-end" || !strings.Contains(e.Result, "not verified") {
		t.Errorf("%+v", e)
	}
	// Once the provider says that it is theirs, they are the same.
	c.must(200, "PATCH", "/Users/"+sariUser, patchOp(on))
	sari = s.SignInAs(t, map[string]any{"sub": "sari", "name": "sari", "email": "sari@example.com", "email_verified": true})
	if l := state(); len(l) != 0 {
		t.Errorf("%+v", l)
	}
	c.must(204, "DELETE", "/Users/"+sariUser, "")
	want(t, "removed", sari.Do(t.Context(), "GET", path(api.PathOrg, org), nil, nil), api.CodeNotFound)
}

func TestDirectoryGroups(t *testing.T) {
	t.Parallel()
	s := testkit.NewServer(t)
	org, rani := s.Org(t, s.Operator(t), "A", "rani")
	budiID, budi := s.Join(t, rani, org, "budi", api.Member)
	mine := do[api.Group](t, rani, "POST", path(api.PathGroups, org), api.GroupRequest{Name: "Ops", Members: []string{budiID}})
	c := turnOn(t, rani, org)
	budiUser, sariUser := c.user("budi"), c.user("sari")
	certify := func() (cert.Identity, revocation.List) {
		t.Helper()
		return read(t, org, do[api.Certificates](t, budi, "POST", path(api.PathCertificates, org), nil))
	}

	// A group of FoxTerm with the same name stays as it is, and the directory does not see it.
	if status, out := c.ask("POST", "/Groups", `{"displayName": "ops"}`); status != 409 || out["scimType"] != "uniqueness" {
		t.Error(status, out)
	}
	for _, r := range [][2]string{{"GET", ""}, {"DELETE", ""}, {"PATCH", patchOp(`{"op": "remove", "path": "members"}`)}, {"PUT", `{"displayName": "x"}`}} {
		c.must(404, r[0], "/Groups/"+mine.ID, r[1])
	}
	if n := c.must(200, "GET", "/Groups?filter="+url.QueryEscape(`displayName eq "Ops"`), ""); n != "0" {
		t.Error("the directory sees a group of FoxTerm")
	}
	first, _ := certify()

	// Who is a member is in it at once, and who is not yet, once they sign in.
	team := c.must(201, "POST", "/Groups", `{"displayName": "Team", "externalId": "g1", "members": []}`)
	c.must(204, "PATCH", "/Groups/"+team, patchOp(`{"op": "Add", "path": "members", "value": [{"$ref": null, "value": "`+budiUser+`"}, {"value": "`+sariUser+`"}]}`))
	both := slices.Sorted(slices.Values([]string{mine.ID, team}))
	second, l := certify()
	if !l.Revokes(budiID, first.Generation, "") || l.Revokes(budiID, second.Generation, "") || !slices.Equal(second.Groups, both) {
		t.Errorf("%+v, %+v", second, l)
	}
	sari := s.SignIn(t, "sari")
	find := func(id string) api.Group {
		t.Helper()
		for _, g := range details(t, rani, org).Groups {
			if g.ID == id {
				return g
			}
		}
		t.Fatal("no group", id)
		return api.Group{}
	}
	if g := find(team); !g.Directory || len(g.Members) != 2 || !slices.Contains(g.Members, in(t, sari, org)) || find(mine.ID).Directory {
		t.Errorf("%+v", g)
	}
	want(t, "change it in FoxTerm", rani.Do(t.Context(), "PUT", path(api.PathGroup, org, team), api.GroupRequest{Name: "Team"}, nil), api.CodeConflict)
	want(t, "delete it in FoxTerm", rani.Do(t.Context(), "DELETE", path(api.PathGroup, org, team), nil, nil), api.CodeConflict)

	c.must(200, "GET", "/Groups/"+team, "")
	_, g := c.ask("GET", "/Groups?excludedAttributes=members&filter="+url.QueryEscape(`externalId eq "g1"`), "")
	if x := g["Resources"].([]any)[0].(map[string]any); x["displayName"] != "Team" || x["members"] != nil {
		t.Errorf("%v", g)
	}
	// All of a request, or nothing.
	c.must(400, "PATCH", "/Groups/"+team, patchOp(`{"op": "replace", "path": "displayName", "value": "Other"}, {"op": "add", "path": "members", "value": [{"value": "NOBODY"}]}`))
	c.must(400, "PATCH", "/Groups/"+team, patchOp(`{"op": "replace", "path": "displayName", "value": "`+strings.Repeat("x", 65)+`"}`))
	c.must(409, "PATCH", "/Groups/"+team, patchOp(`{"op": "replace", "value": {"displayName": "Ops"}}`))
	if g := find(team); g.Name != "Team" {
		t.Errorf("%+v", g)
	}

	// Out of the group, as Okta says it, and in again, and out as Entra does.
	for i, out := range []string{`{"op": "remove", "path": "members[value eq \"` + budiUser + `\"]"}`, `{"op": "Remove", "path": "members", "value": [{"$ref": null, "value": "` + budiUser + `"}]}`} {
		c.must(204, "PATCH", "/Groups/"+team, patchOp(out))
		id, l := certify()
		if !l.Revokes(budiID, second.Generation+int64(2*i), "") || l.Revokes(budiID, id.Generation, "") || !slices.Equal(id.Groups, []string{mine.ID}) || id.Generation != second.Generation+int64(2*i)+1 {
			t.Errorf("%s: %+v, %+v", out, id, l)
		}
		c.must(204, "PATCH", "/Groups/"+team, patchOp(`{"op": "add", "path": "members", "value": [{"value": "`+budiUser+`"}]}`))
	}
	c.must(200, "PUT", "/Groups/"+team, `{"displayName": "Crew", "members": [{"value": "`+budiUser+`"}]}`)
	if g := find(team); g.Name != "Crew" || !slices.Equal(g.Members, []string{budiID}) {
		t.Errorf("%+v", g)
	}

	// Nobody is in more groups than their certificate can have, also who has not joined yet.
	aliUser := c.user("ali")
	last := ""
	for i := range 50 {
		last = c.must(201, "POST", "/Groups", fmt.Sprintf(`{"displayName": "g%d", "members": [{"value": "%s"}]}`, i, aliUser))
	}
	c.must(409, "POST", "/Groups", `{"displayName": "one too many", "members": [{"value": "`+aliUser+`"}]}`)
	ali := s.SignIn(t, "ali")
	if id, _ := read(t, org, do[api.Certificates](t, ali, "POST", path(api.PathCertificates, org), nil)); len(id.Groups) != 50 || id.Generation != 1 {
		t.Errorf("%+v", id)
	}
	c.must(204, "DELETE", "/Groups/"+last, "")

	// When it is off, everything stays, and belongs to FoxTerm.
	do[any](t, rani, "DELETE", path(api.PathDirectory, org), nil)
	if g := find(team); g.Directory || !slices.Equal(g.Members, []string{budiID}) || in(t, ali, org) == "" {
		t.Errorf("%+v", g)
	}
	do[any](t, rani, "PUT", path(api.PathGroup, org, team), api.GroupRequest{Name: "Crew"})
	do[any](t, rani, "DELETE", path(api.PathGroup, org, team), nil)
}

// After a restore, the token of then does not work, and nobody joins because of what the directory has said then.
func TestDirectoryRestore(t *testing.T) {
	t.Parallel()
	s := testkit.NewServer(t)
	org, rani := s.Org(t, s.Operator(t), "A", "rani")
	c := turnOn(t, rani, org)
	c.user("budi")
	s.SignIn(t, "budi")
	c.user("sari") // who has not signed in
	owner := who(t, rani)
	var b bytes.Buffer
	if err := store.Backup(t.Context(), s.Owner, &b); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(b.String(), c.token) {
		t.Error("the backup has the token")
	}
	address, forAPI := testdb.New(t)
	if _, err := store.Restore(t.Context(), address, forAPI, &b); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(t.Context(), forAPI)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	o := orgs.New(db, signer.NewClient(s.Socket), s.URL, "x", orgs.Relay{})
	_, err = o.ForDirectory(t.Context(), org, c.token)
	want(t, "the token from the backup", err, api.CodeSignedOut)
	_, err = o.ForDirectory(t.Context(), org, "")
	want(t, "no token", err, api.CodeSignedOut)
	if d, err := o.Directory(t.Context(), owner, org); err != nil || !d.On || !d.NoToken || d.Users != 1 || d.Joined != 1 {
		t.Errorf("%+v, %v", d, err)
	}
	_, err = o.NewDirectoryToken(t.Context(), owner, org)
	want(t, "a new token before the review", err, api.CodeReview)
	raw, err := pgx.Connect(t.Context(), address)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close(t.Context())
	want(t, "the review", o.Reviewed(t.Context(), owner, org), "")
	_, err = o.NewDirectoryToken(t.Context(), owner, org)
	want(t, "a new token before the operator", err, api.CodeReview)
	if _, err := raw.Exec(t.Context(), "UPDATE organizations SET confirm = false"); err != nil {
		t.Fatal(err)
	}
	d, err := o.NewDirectoryToken(t.Context(), owner, org)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := o.ForDirectory(t.Context(), org, d.Token); err != nil {
		t.Error("the new token:", err)
	}
	_, err = o.ForDirectory(t.Context(), org, c.token)
	want(t, "the old token after that", err, api.CodeSignedOut)
}

func confirmed(name, sub string) map[string]any {
	return map[string]any{"sub": sub, "name": name, "email": name + "@example.com", "email_verified": true}
}

// Whoever the directory or an Admin has put out must not find another way in.
func TestDirectoryKeepsOut(t *testing.T) {
	s := testkit.NewServer(t)
	org, rani := s.Org(t, s.Operator(t), "A", "rani")
	c := turnOn(t, rani, org)
	invite := func(name string) string {
		return do[api.Invitation](t, rani, "POST", path(api.PathInvitations, org), api.InviteRequest{Email: name + "@example.com", Role: api.Admin}).Link
	}
	accept := func(a *testkit.App, link string) error {
		return a.Do(t.Context(), "POST", api.PathAccept, api.InvitationRequest{Secret: link}, nil)
	}

	// An invitation from before.
	budiUser, link := c.user("budi"), invite("budi")
	budi := s.SignIn(t, "budi")
	c.must(200, "PATCH", "/Users/"+budiUser, patchOp(off))
	if err := accept(budi, link); err == nil || in(t, budi, org) != "" {
		t.Error("an old invitation still works:", err)
	}
	aliUser, link := c.user("ali"), invite("ali") // who has not joined
	c.must(204, "DELETE", "/Users/"+aliUser, "")
	if err := accept(s.SignIn(t, "ali"), link); err == nil {
		t.Error("an invitation of somebody who has never joined")
	}
	// The same if an Admin does it.
	c.must(200, "PATCH", "/Users/"+budiUser, patchOp(on))
	budi, link = s.SignIn(t, "budi"), invite("budi")
	do[any](t, rani, "DELETE", path(api.PathMember, org, in(t, budi, org)), nil)
	if err := accept(budi, link); err == nil || in(t, s.SignIn(t, "budi"), org) != "" {
		t.Error("back after an Admin has removed them:", err)
	}
	if err := accept(budi, invite("budi")); err != nil || in(t, budi, org) == "" {
		t.Error("a new invitation has to work:", err)
	}

	// Refused, and then with an address that the provider confirms.
	c.user("sari")
	s.SignInAs(t, unverified("sari", "x"))
	for _, i := range details(t, rani, org).Invitations {
		do[any](t, rani, "DELETE", path(api.PathOneInvitation, org, i.ID), nil)
	}
	if in(t, s.SignInAs(t, confirmed("sari", "x")), org) != "" {
		t.Error("who was refused is in")
	}
	if in(t, s.SignInAs(t, confirmed("sari", "y")), org) == "" {
		t.Error("another person with this address is not")
	}

	// Somebody who had the address long ago does not get what is for the one who has it now, but still goes with it.
	_, before := s.Join(t, rani, org, "tono", api.Member)
	if _, err := database(t, s).Exec(t.Context(), "UPDATE persons SET confirmed = now() - interval '100 days' WHERE email = 'tono@example.com'"); err != nil {
		t.Fatal(err)
	}
	tono := c.user("tono")
	c.must(201, "POST", "/Groups", `{"displayName": "Secret", "members": [{"value": "`+tono+`"}]}`)
	if d := details(t, before, org); len(d.Groups) != 1 || len(d.Groups[0].Members) != 0 {
		t.Errorf("%+v", d.Groups)
	}
	c.must(200, "PATCH", "/Users/"+tono, patchOp(off))
	if in(t, before, org) != "" {
		t.Error("the account from before stays")
	}
}

// A request that has waited while an Owner made another token must not say that somebody is gone.
func TestDirectoryNewTokenMeanwhile(t *testing.T) {
	s := testkit.NewServer(t)
	org, rani := s.Org(t, s.Operator(t), "A", "rani")
	c := turnOn(t, rani, org)
	u, db := c.user("budi"), database(t, s)
	for _, r := range [][3]string{{"PATCH", "/Users/" + u, patchOp(off)}, {"DELETE", "/Users/" + u, ""}, {"POST", "/Users", `{"userName": "q@example.com"}`}} {
		tx, err := db.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		_, err = tx.Exec(t.Context(), "SELECT FROM organizations WHERE id = $1 FOR UPDATE", org)
		got := make(chan int)
		go func() { n, _ := c.ask(r[0], r[1], r[2]); got <- n }()
		time.Sleep(200 * time.Millisecond)
		_, err2 := tx.Exec(t.Context(), "UPDATE directories SET token = token || 'x'")
		if err := errors.Join(err, err2, tx.Commit(t.Context())); err != nil {
			t.Fatal(err)
		}
		if n := <-got; n != http.StatusUnauthorized {
			t.Error(r[0], r[1], n)
		}
		if _, err := db.Exec(t.Context(), "UPDATE directories SET token = left(token, -1)"); err != nil {
			t.Fatal(err)
		}
	}
}

// One organization must not keep the others waiting, or fill the memory.
func TestDirectoryIsBusy(t *testing.T) {
	s := testkit.NewServer(t)
	op := s.Operator(t)
	org, rani := s.Org(t, op, "A", "rani")
	other, eve := s.Org(t, op, "B", "eve")
	a, b, db := turnOn(t, rani, org), turnOn(t, eve, other), database(t, s)
	for _, q := range []string{
		"INSERT INTO directory_users (org, id, user_name, address, active) SELECT $1, 'u' || n, 'u' || n, 'u' || n || '@example.com', true FROM generate_series(1, 9000) n",
		"INSERT INTO groups (org, id, name) SELECT $1, 'g' || n, 'g' || n FROM generate_series(1, 5) n",
		"INSERT INTO directory_groups (org, id) SELECT $1, 'g' || n FROM generate_series(1, 5) n",
		"INSERT INTO directory_group_members SELECT $1, g.id, u.id FROM directory_groups g, directory_users u",
	} {
		if _, err := db.Exec(t.Context(), q, other); err != nil {
			t.Fatal(err)
		}
	}
	_, page := b.ask("GET", "/Groups", "")
	if n := page["itemsPerPage"]; n != 2.0 || page["totalResults"] != 5.0 {
		t.Error(n, page["totalResults"])
	}
	if _, page = b.ask("GET", "/Groups?startIndex=5", ""); page["itemsPerPage"] != 1.0 {
		t.Error(page["itemsPerPage"])
	}

	tx, err := db.Begin(t.Context()) // so that every change of B waits
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(t.Context(), "SELECT FROM organizations WHERE id = $1 FOR UPDATE", other); err != nil {
		t.Fatal(err)
	}
	var all sync.WaitGroup
	for i := range 30 {
		all.Go(func() { b.ask("POST", "/Users", fmt.Sprintf(`{"userName": "new%d@example.com"}`, i)) })
	}
	time.Sleep(300 * time.Millisecond)
	start := time.Now()
	me(t, rani)
	a.user("budi")
	if d := time.Since(start); d > 2*time.Second {
		t.Error("others wait for", d)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	all.Wait()
}

func database(t *testing.T, s *testkit.Server) *pgxpool.Pool {
	t.Helper()
	db, err := pgxpool.New(t.Context(), s.Owner)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	return db
}
