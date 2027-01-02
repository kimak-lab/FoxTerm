package httpapi_test

import (
	"cmp"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"foxterm/protocol/api"
	"foxterm/protocol/proof"
	"foxterm/protocol/revocation"
	"foxterm/server/internal/httpapi"
	"foxterm/server/internal/testdb"
	"foxterm/server/internal/testkit"
)

func TestMain(m *testing.M) { testdb.Main(m) }

var path = testkit.Path

func want(t *testing.T, what string, err error, code api.Code) {
	t.Helper()
	if err == nil && code != "" || err != nil && testkit.Code(err) != code {
		t.Errorf("%s: %v instead of %q", what, err, code)
	}
}

func me(t *testing.T, a *testkit.App) (m api.Me) {
	t.Helper()
	if err := a.Do(t.Context(), "GET", api.PathMe, nil, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func details(t *testing.T, a *testkit.App, org string) (d api.OrganizationDetails) {
	t.Helper()
	if err := a.Do(t.Context(), "GET", path(api.PathOrg, org), nil, &d); err != nil {
		t.Fatal(err)
	}
	return d
}

func (l list) names() (out []string) {
	for _, m := range l {
		out = append(out, m.Name+" "+string(m.Role))
	}
	slices.Sort(out)
	return out
}

type list []api.MemberInfo

func TestFirstOperator(t *testing.T) {
	s := testkit.NewServer(t)
	ctx := t.Context()
	rani, budi := s.SignIn(t, "rani"), s.SignIn(t, "budi") // everybody can, until there is an operator
	if m := me(t, rani); !m.Claimable || m.Operator {
		t.Errorf("%+v", m)
	}
	old, _ := s.Orgs.NewClaimCode(ctx)
	code, err := s.Orgs.NewClaimCode(ctx) // after a restart
	if err != nil || code == "" {
		t.Fatal(err)
	}
	claim := func(a *testkit.App, code string) error {
		return a.Do(ctx, "POST", api.PathOperator, api.ClaimRequest{Code: code}, nil)
	}
	want(t, "an old code", claim(rani, old), api.CodeForbidden)
	want(t, "no code", claim(rani, ""), api.CodeForbidden)
	want(t, "before", rani.Do(ctx, "GET", api.PathOperatorOrgs, nil, nil), api.CodeForbidden)
	want(t, "before", rani.Do(ctx, "POST", api.PathOperatorOrgs, api.NewOrganization{Name: "x", Owner: "a@b"}, nil), api.CodeForbidden)
	want(t, "the code", claim(rani, " "+code+"\n"), "")
	want(t, "again", claim(budi, code), api.CodeForbidden)
	s.Refused(t, testkit.Verified("budi"))
	if m := me(t, rani); m.Claimable || !m.Operator {
		t.Errorf("%+v", m)
	}
	if again, err := s.Orgs.NewClaimCode(ctx); err != nil || again != "" {
		t.Error("another code after the first operator", err)
	}
}

func TestOrganization(t *testing.T) {
	s := testkit.NewServer(t)
	ctx := t.Context()
	op := s.Operator(t)
	want(t, "bad address", op.Do(ctx, "POST", api.PathOperatorOrgs, api.NewOrganization{Name: "x", Owner: "nobody"}, nil), api.CodeInvalid)
	want(t, "no name", op.Do(ctx, "POST", api.PathOperatorOrgs, api.NewOrganization{Name: "\n", Owner: "a@b"}, nil), api.CodeInvalid)
	org, rani := s.Org(t, op, "PT Contoh", "rani")

	// The operator knows that it exists, and nothing else.
	var all []api.Organization
	if err := op.Do(ctx, "GET", api.PathOperatorOrgs, nil, &all); err != nil || len(all) != 1 || all[0].Name != "PT Contoh" || all[0].Members != 0 {
		t.Error(all, err)
	}
	want(t, "operator looks inside", op.Do(ctx, "GET", path(api.PathOrg, org), nil, nil), api.CodeNotFound)
	want(t, "operator appoints another Owner", op.Do(ctx, "POST", path(api.PathOperatorOwner, org), api.InviteRequest{Email: "op@example.com"}, nil), api.CodeForbidden)

	aliID, ali := s.Join(t, rani, org, "ali", api.Admin)
	budiID, budi := s.Join(t, rani, org, "budi", api.Member)
	sariID, _ := s.Join(t, ali, org, "sari", api.Member)
	if got := list(details(t, budi, org).List).names(); !slices.Equal(got, []string{"ali admin", "budi member", "rani owner", "sari member"}) {
		t.Error(got)
	}
	raniID := details(t, rani, org).Member

	invite := func(a *testkit.App, role api.Role) error {
		return a.Do(ctx, "POST", path(api.PathInvitations, org), api.InviteRequest{Email: "new@example.com", Role: role}, nil)
	}
	set := func(a *testkit.App, id string, role api.Role) error {
		return a.Do(ctx, "PATCH", path(api.PathMember, org, id), api.ChangeMember{Role: role}, nil)
	}
	remove := func(a *testkit.App, id string) error {
		return a.Do(ctx, "DELETE", path(api.PathMember, org, id), nil, nil)
	}
	for name, c := range map[string]struct {
		err  error
		code api.Code
	}{
		"member invites":                {invite(budi, api.Member), api.CodeForbidden},
		"admin invites an admin":        {invite(ali, api.Admin), api.CodeForbidden},
		"admin invites an owner":        {invite(ali, api.Owner), api.CodeForbidden},
		"no such role":                  {invite(rani, "root"), api.CodeInvalid},
		"member removes":                {remove(budi, sariID), api.CodeForbidden},
		"admin removes the owner":       {remove(ali, raniID), api.CodeForbidden},
		"member makes themselves owner": {set(budi, budiID, api.Owner), api.CodeForbidden},
		"admin makes themselves owner":  {set(ali, aliID, api.Owner), api.CodeForbidden},
		"last owner leaves":             {remove(rani, raniID), api.CodeLastOwner},
		"last owner steps down":         {set(rani, raniID, api.Admin), api.CodeLastOwner},
		"member sees devices":           {budi.Do(ctx, "GET", path(api.PathMemberDevice, org, raniID), nil, nil), api.CodeForbidden},
		"admin says it was reviewed":    {ali.Do(ctx, "POST", path(api.PathReviewed, org), nil, nil), api.CodeForbidden},
		"admin deletes it":              {ali.Do(ctx, "DELETE", path(api.PathOrg, org), nil, nil), api.CodeForbidden},
		"unknown member":                {remove(rani, "nobody"), api.CodeNotFound},
	} {
		want(t, name, c.err, c.code)
	}
	if d := details(t, budi, org); d.Invitations != nil {
		t.Error("a member sees invitations:", d.Invitations)
	}
	want(t, "a second owner", set(rani, aliID, api.Owner), "")
	want(t, "then the first can leave", remove(rani, raniID), "")
	want(t, "and is out", rani.Do(ctx, "GET", path(api.PathOrg, org), nil, nil), api.CodeNotFound)

	// Two owners who step down at the same time cannot leave it without one.
	want(t, "owner again", set(ali, budiID, api.Owner), "")
	var both sync.WaitGroup
	both.Go(func() { _ = set(ali, aliID, api.Member) })
	both.Go(func() { _ = set(budi, budiID, api.Member) })
	both.Wait()
	owners := 0
	for _, m := range details(t, ali, org).List {
		if m.Role == api.Owner {
			owners++
		}
	}
	if owners != 1 {
		t.Errorf("%d owners", owners)
	}
}

func TestInvitations(t *testing.T) {
	s := testkit.NewServer(t)
	ctx := t.Context()
	op := s.Operator(t)
	org, rani := s.Org(t, op, "A", "rani")
	// Signed in already, so for them there is still the link.
	budi, ali := s.Known(t, op, "budi"), s.Known(t, op, "ali")
	invite := func(email string) (i api.Invitation) {
		t.Helper()
		if err := rani.Do(ctx, "POST", path(api.PathInvitations, org), api.InviteRequest{Email: email, Role: api.Member}, &i); err != nil {
			t.Fatal(err)
		}
		return i
	}
	accept := func(a *testkit.App, i api.Invitation) (out api.Accepted, err error) {
		return out, a.Do(ctx, "POST", api.PathAccept, api.InvitationRequest{Secret: i.Link}, &out)
	}
	i := invite("Budi@Example.com")
	if left := time.Until(i.Expires); left < 6*24*time.Hour || left > 7*24*time.Hour || !strings.HasPrefix(i.Link, s.URL+api.PathInvite+"#") {
		t.Errorf("%+v", i)
	}
	var info api.InvitationInfo
	if err := budi.Do(ctx, "POST", api.PathInvitation, api.InvitationRequest{Secret: i.Link}, &info); err != nil || info.Organization != "A" || info.Role != api.Member {
		t.Error(info, err)
	}
	_, err := accept(ali, i)
	want(t, "another verified address", err, api.CodeForbidden)
	_, err = accept(budi, api.Invitation{Link: "guess"})
	want(t, "a guess", err, api.CodeNotFound)
	if out, err := accept(budi, i); err != nil || out.Organization != org || out.Waiting {
		t.Error(out, err)
	}
	_, err = accept(budi, i)
	want(t, "twice", err, api.CodeNotFound)
	_, err = accept(budi, invite("budi@example.com"))
	want(t, "a member again", err, api.CodeConflict)

	i = invite("ali@example.com")
	want(t, "cancel", rani.Do(ctx, "DELETE", path(api.PathOneInvitation, org, i.ID), nil, nil), "")
	_, err = accept(ali, i)
	want(t, "cancelled", err, api.CodeNotFound)

	i = invite("ali@example.com")
	db, err := pgx.Connect(ctx, s.Owner)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(ctx)
	if _, err := db.Exec(ctx, "UPDATE invitations SET expires = now() WHERE id = $1", i.ID); err != nil {
		t.Fatal(err)
	}
	_, err = accept(ali, i)
	want(t, "too old", err, api.CodeNotFound)

	// Without a verified address, an Admin decides, also if the address looks right.
	i = invite("sari@example.com")
	want(t, "approved before anyone waits", rani.Do(ctx, "POST", path(api.PathApprove, org, i.ID), nil, nil), api.CodeConflict)
	sari := s.SignInAs(t, map[string]any{"sub": "sari", "name": "Sari", "email": "sari@example.com"}) // waits by that
	for range 2 {
		if out, err := accept(sari, i); err != nil || !out.Waiting || out.Organization != "" {
			t.Error(out, err)
		}
	}
	want(t, "waiting is not in", sari.Do(ctx, "GET", path(api.PathOrg, org), nil, nil), api.CodeNotFound)
	want(t, "approves themselves", sari.Do(ctx, "POST", path(api.PathApprove, org, i.ID), nil, nil), api.CodeNotFound)
	want(t, "a member approves", budi.Do(ctx, "POST", path(api.PathApprove, org, i.ID), nil, nil), api.CodeForbidden)
	thief := s.SignInAs(t, map[string]any{"sub": "thief", "name": "Sari", "email": "sari@example.com"})
	_, err = accept(thief, i)
	want(t, "takes the place of who waits", err, api.CodeNotFound)
	var waiting *api.Waiting
	for _, x := range details(t, rani, org).Invitations {
		if x.ID == i.ID {
			waiting = x.Waiting
		}
		if x.Link != "" {
			t.Error("the link is shown again")
		}
	}
	if waiting == nil || waiting.Name != "Sari" || !strings.Contains(s.Provider.URL, waiting.Provider) {
		t.Errorf("%+v", waiting)
	}
	want(t, "approve", rani.Do(ctx, "POST", path(api.PathApprove, org, i.ID), nil, nil), "")
	if d := details(t, sari, org); d.Role != api.Member {
		t.Errorf("%+v", d)
	}
}

func TestRevocations(t *testing.T) {
	s := testkit.NewServer(t)
	ctx := t.Context()
	op := s.Operator(t)
	org, rani := s.Org(t, op, "A", "rani")
	budiID, budi := s.Join(t, rani, org, "budi", api.Member)
	second := s.SignIn(t, "budi")
	db, err := pgx.Connect(ctx, s.Owner)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(ctx)
	var der []byte
	if err := db.QueryRow(ctx, "SELECT root FROM organizations WHERE id = $1", org).Scan(&der); err != nil {
		t.Fatal(err)
	}
	root, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	get := func() revocation.List {
		t.Helper()
		var x revocation.Signed
		if err := rani.Do(ctx, "GET", path(api.PathRevocations, org), nil, &x); err != nil {
			t.Fatal(err)
		}
		l, err := revocation.Open(root.PublicKey.(ed25519.PublicKey), org, x)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	first := get()
	if again := get(); again.Newer(first) || first.Revokes(budiID, 1, budi.Device()) {
		t.Error(first, again)
	}
	if m := me(t, budi); len(m.Devices) != 2 {
		t.Error(m.Devices)
	}
	// A lost device, revoked from the other one.
	want(t, "device of another", rani.Do(ctx, "DELETE", path(api.PathDevice, second.Device()), nil, nil), api.CodeNotFound)
	want(t, "own device", budi.Do(ctx, "DELETE", path(api.PathDevice, second.Device()), nil, nil), "")
	want(t, "revoked device", second.Do(ctx, "GET", api.PathMe, nil, nil), api.CodeSignedOut)
	second.Token = ""
	s.Provider.Says(testkit.Verified("budi"))
	want(t, "signs in with the same key", second.SignIn(ctx), api.CodeForbidden)
	l := get()
	if !l.Newer(first) || !l.Revokes(budiID, 1, second.Device()) || l.Revokes(budiID, 1, budi.Device()) {
		t.Error(l)
	}
	// Somebody can be removed while the signer is down.
	want(t, "remove", rani.Do(ctx, "DELETE", path(api.PathMember, org, budiID), nil, nil), "")
	want(t, "out", budi.Do(ctx, "GET", path(api.PathOrg, org), nil, nil), api.CodeNotFound)
	if len(me(t, budi).Organizations) != 0 {
		t.Error("still in it")
	}
	if l2 := get(); !l2.Newer(l) || !l2.Revokes(budiID, 99, budi.Device()) {
		t.Error(l2)
	}
	sariID, sari := s.Join(t, rani, org, "sari", api.Member)
	s.StopSigner()
	want(t, "remove without the signer", rani.Do(ctx, "DELETE", path(api.PathMember, org, sariID), nil, nil), "")
	want(t, "out without the signer", sari.Do(ctx, "GET", path(api.PathOrg, org), nil, nil), api.CodeNotFound)
	want(t, "list without the signer", rani.Do(ctx, "GET", path(api.PathRevocations, org), nil, nil), api.CodeInternal)
	// Signing out is revoking this device.
	want(t, "sign out", budi.Do(ctx, "DELETE", api.PathMe, nil, nil), "")
	want(t, "signed out", budi.Do(ctx, "GET", api.PathMe, nil, nil), api.CodeSignedOut)
}

// Whoever comes back is somebody new for hosts.
func TestJoinAgain(t *testing.T) {
	s := testkit.NewServer(t)
	org, rani := s.Org(t, s.Operator(t), "A", "rani")
	first, _ := s.Join(t, rani, org, "budi", api.Member)
	want(t, "remove", rani.Do(t.Context(), "DELETE", path(api.PathMember, org, first), nil, nil), "")
	if again, _ := s.Join(t, rani, org, "budi", api.Member); again == first {
		t.Error("the same ID")
	}
}

func TestStolen(t *testing.T) {
	s := testkit.NewServer(t)
	a, b := s.SignIn(t, "rani"), s.SignIn(t, "budi")
	send := func(r *http.Request) (int, api.Code) {
		t.Helper()
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var e api.Error
		_ = json.NewDecoder(res.Body).Decode(&e)
		return res.StatusCode, e.Code
	}
	request := func() *http.Request {
		r := a.Request(t.Context(), "GET", api.PathMe, nil)
		r.Body, r.GetBody, r.ContentLength = nil, nil, 0 // so that it can be sent again
		return r
	}
	good := request()
	if status, _ := send(good); status != 200 {
		t.Fatal(status)
	}
	with := func(fn func(*http.Request)) *http.Request { r := request(); fn(r); return r }
	sign := func(app *testkit.App, method, url, token string, at time.Time) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(proof.Header, proof.New(app.Key, method, url, token, at)) }
	}
	now, url := time.Now(), s.URL+api.PathMe
	for name, c := range map[string]struct {
		r    *http.Request
		code api.Code
	}{
		"same request again":     {good.Clone(t.Context()), api.CodeSignedOut},
		"token without a proof":  {with(func(r *http.Request) { r.Header.Del(proof.Header) }), api.CodeSignedOut},
		"token with another key": {with(sign(b, "GET", url, a.Token, now)), api.CodeSignedOut},
		"proof of other request": {with(sign(a, "DELETE", url, a.Token, now)), api.CodeSignedOut},
		"proof of other server":  {with(sign(a, "GET", "https://evil.example.com"+api.PathMe, a.Token, now)), api.CodeSignedOut},
		"proof of other token":   {with(sign(a, "GET", url, b.Token, now)), api.CodeSignedOut},
		"old proof":              {with(sign(a, "GET", url, a.Token, now.Add(-time.Hour))), api.CodeClock},
		"two proofs":             {with(func(r *http.Request) { r.Header.Add(proof.Header, r.Header.Get(proof.Header)) }), api.CodeSignedOut},
		"as a bearer token":      {with(func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+a.Token) }), api.CodeSignedOut},
		"no token":               {with(func(r *http.Request) { r.Header.Del("Authorization") }), api.CodeSignedOut},
		"token of another":       {with(func(r *http.Request) { r.Header.Set("Authorization", "DPoP "+b.Token) }), api.CodeSignedOut},
	} {
		if status, code := send(c.r); status != 401 || code != c.code {
			t.Errorf("%s: %d %s", name, status, code)
		}
	}
	// Many at once with the same proof: one works.
	same := request()
	var all sync.WaitGroup
	var mu sync.Mutex
	worked := 0
	for range 20 {
		all.Go(func() {
			res, err := http.DefaultClient.Do(same.Clone(t.Context()))
			if err != nil {
				t.Error(err)
				return
			}
			res.Body.Close()
			if res.StatusCode == 200 {
				mu.Lock()
				worked++
				mu.Unlock()
			}
		})
	}
	all.Wait()
	if worked != 1 {
		t.Errorf("one proof has worked %d times", worked)
	}
}

// Each request, by somebody of another organization, with IDs of this one. None may work, and none may say whether the
// ID exists.
func TestOtherOrganization(t *testing.T) {
	s := testkit.NewServer(t)
	ctx := t.Context()
	op := s.Operator(t)
	a, rani := s.Org(t, op, "A", "rani")
	b, budi := s.Org(t, op, "B", "budi")
	aliID, ali := s.Join(t, rani, a, "ali", api.Member)
	var inv api.Invitation
	if err := rani.Do(ctx, "POST", path(api.PathInvitations, a), api.InviteRequest{Email: "x@example.com", Role: api.Member}, &inv); err != nil {
		t.Fatal(err)
	}
	ops := do[api.Group](t, rani, "POST", path(api.PathGroups, a), api.GroupRequest{Name: "Ops", Members: []string{aliID}})
	do[any](t, rani, "PUT", path(api.PathPolicy, a), api.Policy{MaxRole: "viewer"})
	pages := []string{rand.Text(), rand.Text()}
	addPage(t, rani, a, pages[0], "", "Secret")
	addPage(t, rani, a, pages[1], "", "Trashed secret")
	do[any](t, rani, "DELETE", path(api.PathWikiPage, a, pages[1]), nil)
	tag := do[api.WikiChanges](t, rani, "GET", path(api.PathWiki, a), nil).Tag
	do[api.WikiSaved](t, rani, "PUT", path(api.PathWikiPage, a, pages[0]), api.SaveWikiPage{Tag: tag, Base: 1, Title: "Secret", Body: "new"})
	shop, secret, trashed, said, shot := newBoard(t, rani, a, "SHOP"), rand.Text(), rand.Text(), rand.Text(), rand.Text()
	do[any](t, rani, "POST", path(api.PathBoardImages, a, shop.ID), api.NewImage{ID: shot, Name: "x.png", Data: picture(t, 2, 2)})
	do[api.IssueAdded](t, rani, "POST", path(api.PathBoardIssues, a, shop.ID), api.NewIssue{ID: secret, Kind: api.Task, Title: "Secret", Column: shop.Columns[0].ID, Body: "![x](image:" + shot + ")"})
	do[api.IssueAdded](t, rani, "POST", path(api.PathBoardIssues, a, shop.ID), api.NewIssue{ID: trashed, Kind: api.Task, Title: "Trashed secret", Column: shop.Columns[0].ID})
	do[any](t, rani, "DELETE", path(api.PathIssue, a, trashed), nil)
	do[any](t, rani, "POST", path(api.PathComments, a, secret), api.NewComment{ID: said, Body: "Secret"})
	now := do[api.BoardChanges](t, rani, "GET", path(api.PathBoards, a), nil)
	bot, chat := rand.Text(), rand.Text()
	do[any](t, rani, "PUT", path(api.PathBot, bot), api.SaveBot{Body: text("Secret")})
	do[any](t, rani, "POST", path(api.PathBotChat, chat), api.PushBotChat{Bot: bot, Body: text("Secret"), Items: []api.BotItem{{ID: 1, Body: text("Secret")}}})
	state := func() string {
		out, _ := json.Marshal([]any{details(t, rani, a), do[api.BotChanges](t, rani, "GET", api.PathBots, nil), do[api.BotItems](t, rani, "GET", path(api.PathBotItems, chat)+"?all=1", nil), do[api.WikiChanges](t, rani, "GET", path(api.PathWiki, a), nil),
			do[api.BoardChanges](t, rani, "GET", path(api.PathBoards, a), nil), do[[]api.IssueTrashed](t, rani, "GET", path(api.PathBoardTrash, a), nil), do[[]api.IssueEvent](t, rani, "GET", path(api.PathIssueEvents, a, secret), nil),
			do[[]api.WikiTrashed](t, rani, "GET", path(api.PathWikiTrash, a), nil), do[api.WikiRevision](t, rani, "GET", path(api.PathWikiRevision, a, pages[0], "1"), nil)})
		return string(out)
	}
	before := state()
	// The bodies are good ones, so that nothing is refused for another reason. ids has the ID of the thing in a.
	requests := map[string]struct {
		body any
		id   string
		last string // instead of a revision
		own  bool   // it is not about an organization, so there is nothing to try
	}{
		"GET " + api.PathMe: {own: true}, "DELETE " + api.PathMe: {own: true}, "POST " + api.PathOperator: {own: true},
		"POST " + api.PathInvitation: {own: true}, "POST " + api.PathAccept: {own: true},
		"GET " + api.PathOperatorOrgs:     {},
		"POST " + api.PathOperatorOrgs:    {body: api.NewOrganization{Name: "x", Owner: "x@example.com"}},
		"POST " + api.PathOperatorOwner:   {body: api.InviteRequest{Email: "x@example.com"}},
		"POST " + api.PathOperatorConfirm: {},
		"DELETE " + api.PathDevice:        {id: ali.Device()},
		"GET " + api.PathOrg:              {},
		"DELETE " + api.PathOrg:           {},
		"POST " + api.PathInvitations:     {body: api.InviteRequest{Email: "x@example.com", Role: api.Member}},
		"DELETE " + api.PathOneInvitation: {id: inv.ID},
		"POST " + api.PathApprove:         {id: inv.ID},
		"PATCH " + api.PathMember:         {id: aliID, body: api.ChangeMember{Role: api.Owner}},
		"DELETE " + api.PathMember:        {id: aliID},
		"GET " + api.PathMemberDevice:     {id: aliID},
		"GET " + api.PathRevocations:      {},
		"POST " + api.PathReviewed:        {},
		"POST " + api.PathWatch:           {own: true},
		"POST " + api.PathCertificates:    {},
		"POST " + api.PathMissed:          {body: revocation.Signed{}},
		"PUT " + api.PathHost:             {body: api.HostReport{Addresses: []string{"10.0.0.1"}, Port: 1, Shares: []api.Share{{Member: aliID, Project: "p"}}}},
		"POST " + api.PathGroups:          {body: api.GroupRequest{Name: "x"}},
		"PUT " + api.PathGroup:            {id: ops.ID, body: api.GroupRequest{Name: "x"}},
		"DELETE " + api.PathGroup:         {id: ops.ID},
		"GET " + api.PathPolicy:           {},
		"GET " + api.PathDirectory:        {},
		"POST " + api.PathDirectory:       {},
		"DELETE " + api.PathDirectory:     {},
		"POST " + api.PathDirectoryToken:  {},
		"PUT " + api.PathPolicy:           {body: api.Policy{MaxRole: "full"}},
		"GET " + api.PathLog:              {},
		"POST " + api.PathLog:             {body: []api.HostEvent{{ID: "1", Time: time.Now(), Event: "guest-connect", Member: aliID, Device: ali.Device()}}},
		"GET " + api.PathWiki:             {},
		"POST " + api.PathWikiPages:       {body: api.NewWikiPages{Pages: []api.NewWikiPage{{ID: rand.Text(), Title: "x"}}}},
		"PUT " + api.PathWikiPage:         {id: pages[0], body: api.SaveWikiPage{Tag: tag, Base: 2, Title: "x"}},
		"DELETE " + api.PathWikiPage:      {id: pages[0]},
		"POST " + api.PathWikiMove:        {id: pages[0], body: api.MoveWikiPage{}},
		"POST " + api.PathWikiRestore:     {id: pages[1]},
		"DELETE " + api.PathWikiForever:   {id: pages[1]},
		"GET " + api.PathWikiTrash:        {},
		"GET " + api.PathWikiRevisions:    {id: pages[0]},
		"GET " + api.PathWikiRevision:     {id: pages[0]},
		"DELETE " + api.PathWikiRevision:  {id: pages[0]},
		"POST " + api.PathWikiLog:         {body: api.WikiEvent{Event: api.WikiExport}},
		"GET " + api.PathBoards:           {},
		"POST " + api.PathBoards:          {body: api.NewBoard{ID: rand.Text(), Key: "NEW", Name: "x", Columns: columns()}},
		"PUT " + api.PathBoard:            {id: shop.ID, body: api.SaveBoard{Tag: now.Tag, Base: now.Boards[0].Change, Name: "x", Columns: shop.Columns}},
		"DELETE " + api.PathBoard:         {id: shop.ID},
		"POST " + api.PathBoardLabels:     {id: shop.ID, body: api.BoardLabel{ID: rand.Text(), Name: "x", Color: "red"}},
		"POST " + api.PathBoardIssues:     {id: shop.ID, body: api.NewIssue{ID: rand.Text(), Kind: api.Epic, Title: "x"}},
		"POST " + api.PathBoardMove:       {id: shop.ID, body: api.MoveIssues{Issues: []api.MovedIssue{{ID: secret, From: shop.Columns[0].ID}}, To: shop.Columns[1].ID}},
		"POST " + api.PathBoardImages:     {id: shop.ID, body: api.NewImage{ID: rand.Text(), Name: "x", Data: picture(t, 1, 1)}},
		"GET " + api.PathBoardTrash:       {},
		"POST " + api.PathBoardLog:        {body: api.BoardEvent{Event: api.BoardExport}},
		"PATCH " + api.PathIssue:          {id: secret, body: api.ChangeIssue{Tag: now.Tag, Text: &api.IssueText{Base: 1, Title: "x"}}},
		"DELETE " + api.PathIssue:         {id: secret},
		"POST " + api.PathIssueRestore:    {id: trashed},
		"DELETE " + api.PathIssueForever:  {id: trashed},
		"GET " + api.PathIssueEvents:      {id: secret},
		"GET " + api.PathIssueEvent:       {id: secret},
		"POST " + api.PathComments:        {id: secret, body: api.NewComment{ID: rand.Text(), Body: "x"}},
		"PUT " + api.PathComment:          {id: secret, last: said, body: api.SaveComment{Body: "x"}},
		"DELETE " + api.PathComment:       {id: secret, last: said},
		"GET " + api.PathImage:            {id: shot},
		"DELETE " + api.PathImage:         {id: shot},
		"GET " + api.PathHosts:            {},
		"GET " + api.PathBots:             {own: true},
		"PUT " + api.PathBot:              {own: true}, // the same ID is another bot for each person, see TestBots
		"POST " + api.PathBotChat:         {own: true},
		"DELETE " + api.PathBot:           {id: bot},
		"DELETE " + api.PathBotChat:       {id: chat},
		"POST " + api.PathBotTake:         {id: chat, body: api.TakeBotChat{Anyway: true}},
		"GET " + api.PathBotItems:         {id: chat},
		"POST " + api.PathTicket:          {body: api.TicketRequest{Host: ali.Device()}},
	}
	patterns := httpapi.Patterns()
	if len(patterns) != len(requests) {
		t.Errorf("%d requests exist, and %d are tried here", len(patterns), len(requests))
	}
	for _, p := range patterns {
		c, ok := requests[p]
		if !ok {
			t.Errorf("%s is not tried", p)
		}
		if c.own {
			continue
		}
		method, pattern, _ := strings.Cut(p, " ")
		var try func(org, id string) (int, string)
		try = func(org, id string) (int, string) {
			ids := []string{org, id, cmp.Or(c.last, "1")} // the last one is a revision of a wiki
			if !strings.Contains(pattern, "{org}") {
				ids = ids[1:]
			}
			ids = ids[:strings.Count(pattern, "{")]
			res, err := http.DefaultClient.Do(budi.Request(ctx, method, path(pattern, ids...), c.body))
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			if res.StatusCode == http.StatusTooManyRequests { // there are many to try
				time.Sleep(200 * time.Millisecond)
				return try(org, id)
			}
			text, _ := io.ReadAll(res.Body)
			return res.StatusCode, string(text)
		}
		status, said := try(a, c.id)
		if status != 403 && status != 404 {
			t.Errorf("%s in A: %d %s", p, status, said)
		}
		if s2, t2 := try("NOSUCHORG", "NOSUCHID"); s2 != status || t2 != said {
			t.Errorf("%s tells what exists: %s | %s", p, said, t2)
		}
		if c.id != "" { // the ID of A in one's own organization
			if status, text := try(b, c.id); status != 404 {
				t.Errorf("%s with an ID of A in B: %d %s", p, status, text)
			}
		}
	}
	if after := state(); before != after {
		t.Errorf("A has changed:\n%s\n%s", before, after)
	}
}

func TestUnknown(t *testing.T) {
	s := testkit.NewServer(t)
	a := testkit.NewApp(s.URL)
	var info api.Server
	if err := a.Do(t.Context(), "GET", api.PathServer, nil, &info); err != nil || info.Release != "test" || info.Source == "" || !slices.Contains(info.Versions, 1) {
		t.Error(info, err)
	}
	want(t, "a request of a later version", a.Do(t.Context(), "GET", "/v1/later", nil, nil), api.CodeNotFound)
	want(t, "another method", a.Do(t.Context(), "PUT", api.PathMe, nil, nil), api.CodeNotFound)
	if r, err := http.Get(s.URL + "/health"); err != nil || r.StatusCode != 200 {
		t.Error(r, err)
	}
	limited := false
	for range 200 {
		if testkit.Code(a.Do(t.Context(), "POST", api.PathToken, api.TokenRequest{}, nil)) == api.CodeLimit {
			limited = true
		}
	}
	if !limited {
		t.Error("no limit for strangers")
	}
}
