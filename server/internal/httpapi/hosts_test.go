package httpapi_test

import (
	"bufio"
	"bytes"
	"crypto/ed25519"
	"crypto/x509"
	"errors"
	"maps"
	"net"
	"net/http"
	"net/http/httputil"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"foxterm/protocol/api"
	"foxterm/protocol/cert"
	"foxterm/protocol/revocation"
	"foxterm/server/internal/orgs"
	"foxterm/server/internal/signer"
	"foxterm/server/internal/store"
	"foxterm/server/internal/testkit"
)

func do[T any](t *testing.T, a *testkit.App, method, path string, in any) (out T) {
	t.Helper()
	if err := a.Do(t.Context(), method, path, in, &out); err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	return out
}

func TestCertificates(t *testing.T) {
	s := testkit.NewServer(t)
	op := s.Operator(t)
	org, rani := s.Org(t, op, "A", "rani")
	budiID, budi := s.Join(t, rani, org, "budi", api.Member)
	c := do[api.Certificates](t, budi, "POST", path(api.PathCertificates, org), nil)
	root, err := x509.ParseCertificate(c.Root)
	if err != nil {
		t.Fatal(err)
	}
	for side, der := range map[cert.Side][]byte{cert.Client: c.Client, cert.Host: c.Host} {
		x, err := x509.ParseCertificate(der)
		if err != nil {
			t.Fatal(err)
		}
		id, err := cert.Verify([]*x509.Certificate{x}, root, side, time.Now())
		if err != nil || id.Member != budiID || id.Org != org || id.Generation != 1 || !budi.Key.Public().(ed25519.PublicKey).Equal(x.PublicKey) {
			t.Errorf("%+v, %v", id, err)
		}
		if left := time.Until(x.NotAfter); left > 24*time.Hour || left < 23*time.Hour {
			t.Error("good for", left)
		}
	}
	key := root.PublicKey.(ed25519.PublicKey)
	if l, err := revocation.Open(key, org, c.Revoked); err != nil || l.Revokes(budiID, 1, budi.Device()) {
		t.Error(l, err)
	}
	want(t, "the operator", op.Do(t.Context(), "POST", path(api.PathCertificates, org), nil, nil), api.CodeNotFound)
	want(t, "remove", rani.Do(t.Context(), "DELETE", path(api.PathMember, org, budiID), nil, nil), "")
	want(t, "after leaving", budi.Do(t.Context(), "POST", path(api.PathCertificates, org), nil, nil), api.CodeNotFound)

	// After a restore, nobody gets one until an Owner has looked.
	db, err := pgx.Connect(t.Context(), s.Owner)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(t.Context())
	if _, err := db.Exec(t.Context(), "UPDATE organizations SET review = true"); err != nil {
		t.Fatal(err)
	}
	want(t, "after a restore", rani.Do(t.Context(), "POST", path(api.PathCertificates, org), nil, nil), api.CodeReview)
	want(t, "review", rani.Do(t.Context(), "POST", path(api.PathReviewed, org), nil, nil), "")
	// One of the Owners can be back who was removed after the backup, so the operator looks too, once an Owner has.
	restored := func() *api.Restored {
		for _, o := range do[[]api.Organization](t, op, "GET", api.PathOperatorOrgs, nil) {
			if o.ID == org {
				return o.Restored
			}
		}
		return nil
	}
	if r := restored(); r != nil {
		t.Errorf("the operator sees the Owners for no reason: %+v", r)
	}
	if _, err := db.Exec(t.Context(), "UPDATE organizations SET review = true, confirm = true"); err != nil {
		t.Fatal(err)
	}
	confirm := func(a *testkit.App) error {
		return a.Do(t.Context(), "POST", path(api.PathOperatorConfirm, org), nil, nil)
	}
	want(t, "confirm before the review", confirm(op), api.CodeConflict)
	do[any](t, rani, "POST", path(api.PathReviewed, org), nil)
	want(t, "an Owner confirms", confirm(rani), api.CodeForbidden)
	want(t, "before the operator", rani.Do(t.Context(), "POST", path(api.PathCertificates, org), nil, nil), api.CodeReview)
	if d := details(t, rani, org); d.Review || !d.Confirm {
		t.Errorf("%+v", d)
	}
	if r := restored(); r == nil || !r.Reviewed || !slices.Equal(r.Owners, []api.OwnerInfo{{Name: "rani", Email: "rani@example.com"}}) {
		t.Errorf("%+v", r)
	}
	want(t, "confirm", confirm(op), "")
	want(t, "again", confirm(op), api.CodeConflict)
	if restored() != nil {
		t.Error("the operator still sees the Owners")
	}
	want(t, "after the review", rani.Do(t.Context(), "POST", path(api.PathCertificates, org), nil, nil), "")
	// One device cannot use up what the signer does for all.
	var last error
	for range 30 {
		last = rani.Do(t.Context(), "POST", path(api.PathCertificates, org), nil, nil)
	}
	want(t, "too many", last, api.CodeLimit)
}

func TestHosts(t *testing.T) {
	s := testkit.NewServer(t)
	op := s.Operator(t)
	org, rani := s.Org(t, op, "A", "rani")
	budiID, budi := s.Join(t, rani, org, "budi", api.Member)
	_, sari := s.Join(t, rani, org, "sari", api.Admin)
	hosts := func(a *testkit.App) []api.Host { return do[[]api.Host](t, a, "GET", path(api.PathHosts, org), nil) }
	report := api.HostReport{Addresses: []string{"192.168.1.5", "::ffff:10.0.0.4"}, Port: 27443, Shares: []api.Share{
		{Member: budiID, Project: "p1"}, {Member: "GONE", Project: "p2"}}}
	do[any](t, rani, "PUT", path(api.PathHost, org), report)
	got := hosts(budi)
	if len(got) != 1 || got[0].Device != rani.Device() || got[0].Person != "rani" || got[0].Port != 27443 ||
		!slices.Equal(got[0].Addresses, []string{"192.168.1.5", "10.0.0.4"}) {
		t.Errorf("%+v", got)
	}
	// Nobody else learns of it, also not an Admin.
	if l := hosts(sari); len(l) != 0 {
		t.Errorf("%+v", l)
	}
	if l := hosts(rani); len(l) != 0 {
		t.Errorf("%+v", l)
	}
	for name, r := range map[string]api.HostReport{
		"a name as an address": {Addresses: []string{"evil.example.com"}, Port: 1, Shares: report.Shares},
		"an address with zone": {Addresses: []string{"fe80::1%eth0"}, Port: 1, Shares: report.Shares},
		"no port":              {Addresses: []string{"10.0.0.1"}, Shares: report.Shares},
	} {
		want(t, name, rani.Do(t.Context(), "PUT", path(api.PathHost, org), r, nil), api.CodeInvalid)
	}
	do[any](t, rani, "PUT", path(api.PathHost, org), api.HostReport{})
	if l := hosts(budi); len(l) != 0 {
		t.Errorf("%+v", l)
	}
	// A computer that was lost is gone from the list.
	do[any](t, rani, "PUT", path(api.PathHost, org), report)
	other := s.SignIn(t, "rani")
	do[any](t, other, "DELETE", path(api.PathDevice, rani.Device()), nil)
	if l := hosts(budi); len(l) != 0 {
		t.Errorf("%+v", l)
	}
}

// Whoever waits hears of what matters to them soon, and of nothing else.
func TestWatch(t *testing.T) {
	s := testkit.NewServer(t)
	op := s.Operator(t)
	org, rani := s.Org(t, op, "A", "rani")
	budiID, budi := s.Join(t, rani, org, "budi", api.Member)
	sariID, sari := s.Join(t, rani, org, "sari", api.Member)
	watch := func(a *testkit.App, seen map[string]string) map[string]string {
		return do[api.Versions](t, a, "POST", api.PathWatch, api.Versions{Organizations: seen}).Organizations
	}
	type heard struct {
		now  map[string]string
		took time.Duration
	}
	wait := func(a *testkit.App, seen map[string]string) <-chan heard {
		c, start := make(chan heard, 1), time.Now()
		go func() {
			var v api.Versions
			if a.Do(t.Context(), "POST", api.PathWatch, api.Versions{Organizations: seen}, &v) == nil {
				c <- heard{v.Organizations, time.Since(start)}
			}
		}()
		time.Sleep(200 * time.Millisecond) // until it waits
		return c
	}
	soon := func(what string, c <-chan heard, seen map[string]string) map[string]string {
		t.Helper()
		start := time.Now()
		select {
		case h := <-c:
			if maps.Equal(h.now, seen) {
				t.Errorf("%s: woken for nothing", what)
			}
			t.Logf("%s: heard after %v", what, time.Since(start))
			return h.now
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: not heard", what)
			return nil
		}
	}
	b, r, x := watch(budi, nil), watch(rani, nil), watch(sari, nil)
	if len(b) != 1 || b[org] == "" {
		t.Fatal(b)
	}
	forBudi, forSari := wait(budi, b), wait(sari, x)
	do[any](t, rani, "PUT", path(api.PathHost, org), api.HostReport{Addresses: []string{"10.0.0.1"}, Port: 1, Shares: []api.Share{{Member: budiID, Project: "p"}}})
	b = soon("a share", forBudi, b)
	select {
	case <-forSari:
		t.Error("somebody hears of what is not shared with them")
	case <-time.After(time.Second):
	}
	forRani, forBudi := wait(rani, r), wait(budi, b)
	do[any](t, rani, "DELETE", path(api.PathMember, org, sariID), nil)
	soon("a removal", forRani, r)
	soon("a removal, for another", forBudi, b)
	if now := soon("one's own removal", forSari, x); len(now) != 0 {
		t.Error(now)
	}
	// After a restore, everybody waits for an Owner.
	db, err := pgx.Connect(t.Context(), s.Owner)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(t.Context())
	if _, err := db.Exec(t.Context(), "UPDATE organizations SET review = true WHERE id = $1", org); err != nil {
		t.Fatal(err)
	}
	b = watch(budi, nil)
	forBudi = wait(budi, b)
	do[any](t, rani, "POST", path(api.PathReviewed, org), nil)
	soon("that an Owner has looked", forBudi, b)
	// The own organization that somebody joins later.
	forSari = wait(sari, map[string]string{})
	var inv api.Invitation
	inv = do[api.Invitation](t, rani, "POST", path(api.PathInvitations, org), api.InviteRequest{Email: "sari@example.com", Role: api.Member})
	do[any](t, sari, "POST", api.PathAccept, api.InvitationRequest{Secret: inv.Link})
	soon("joining", forSari, map[string]string{})
	// A device cannot hold any number of requests open.
	seen := watch(rani, nil)
	for range 4 {
		wait(rani, seen)
	}
	want(t, "too many", rani.Do(t.Context(), "POST", api.PathWatch, api.Versions{Organizations: seen}, nil), api.CodeLimit)
}

// After a restore, hosts still know who was removed after the backup.
func TestMissed(t *testing.T) {
	s := testkit.NewServer(t)
	op := s.Operator(t)
	org, rani := s.Org(t, op, "A", "rani")
	budiID, budi := s.Join(t, rani, org, "budi", api.Member)
	sariID, sari := s.Join(t, rani, org, "sari", api.Member)
	list := func(a *testkit.App) revocation.Signed {
		return do[revocation.Signed](t, a, "GET", path(api.PathRevocations, org), nil)
	}
	// The database as it was before: budi and the phone of sari are not removed, and rani is the only Owner.
	db, err := pgx.Connect(t.Context(), s.Owner)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(t.Context())
	exec := func(q string) {
		t.Helper()
		if _, err := db.Exec(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	phone := s.SignIn(t, "sari")
	exec("CREATE TABLE old_members AS TABLE members; CREATE TABLE old_devices AS TABLE devices")
	do[any](t, sari, "DELETE", path(api.PathDevice, phone.Device()), nil)
	do[any](t, rani, "PATCH", path(api.PathMember, org, sariID), api.ChangeMember{Role: api.Owner})
	do[any](t, rani, "DELETE", path(api.PathMember, org, budiID), nil)
	var raniID string
	for _, o := range me(t, rani).Organizations {
		raniID = o.Member
	}
	do[api.Group](t, sari, "POST", path(api.PathGroups, org), api.GroupRequest{Name: "Ops", Members: []string{sariID}})
	do[any](t, sari, "DELETE", path(api.PathMember, org, raniID), nil)
	before := list(sari)
	exec(`DELETE FROM members; INSERT INTO members TABLE old_members; DELETE FROM revoked;
		UPDATE devices d SET revoked = o.revoked, token = o.token FROM old_devices o WHERE o.id = d.id;
		UPDATE organizations SET epoch = epoch + 1, number = 1, signed = NULL, signed_epoch = 0, signed_number = 0, review = true`)

	want(t, "back after the restore", budi.Do(t.Context(), "GET", path(api.PathOrg, org), nil, nil), "")
	want(t, "the phone too", phone.Do(t.Context(), "GET", api.PathMe, nil, nil), "")
	forged := before
	forged.Body = append([]byte{}, before.Body...)
	forged.Body[len(forged.Body)-3]++
	want(t, "a forged list", sari.Do(t.Context(), "POST", path(api.PathMissed, org), forged, nil), api.CodeInvalid)
	want(t, "the list of a host", sari.Do(t.Context(), "POST", path(api.PathMissed, org), before, nil), "")
	want(t, "removed again", budi.Do(t.Context(), "GET", path(api.PathOrg, org), nil, nil), api.CodeNotFound)
	want(t, "the phone again", phone.Do(t.Context(), "GET", api.PathMe, nil, nil), api.CodeSignedOut)
	want(t, "the last Owner stays", rani.Do(t.Context(), "GET", path(api.PathOrg, org), nil, nil), "")
	var der []byte
	if err := db.QueryRow(t.Context(), "SELECT root FROM organizations").Scan(&der); err != nil {
		t.Fatal(err)
	}
	root, _ := x509.ParseCertificate(der)
	first := list(sari)
	l, err := revocation.Open(root.PublicKey.(ed25519.PublicKey), org, first)
	if err != nil || !l.Revokes(budiID, 1, "") || !l.Revokes("", 0, phone.Device()) || !l.Revokes(raniID, 1, "") || l.Revokes(sariID, 2, sari.Device()) {
		t.Error(l, err)
	}
	// Once is enough, and a list of now changes nothing.
	want(t, "again", sari.Do(t.Context(), "POST", path(api.PathMissed, org), before, nil), "")
	want(t, "the list of now", sari.Do(t.Context(), "POST", path(api.PathMissed, org), first, nil), "")
	if again := list(sari); string(again.Body) != string(first.Body) {
		t.Errorf("%s\n%s", again.Body, first.Body)
	}
	// The groups of sari had changed, so their first certificate is not good any more. A new one is.
	do[any](t, rani, "POST", path(api.PathReviewed, org), nil)
	if id, l := read(t, org, do[api.Certificates](t, sari, "POST", path(api.PathCertificates, org), nil)); !l.Revokes(sariID, 1, "") || l.Revokes(sariID, id.Generation, "") {
		t.Errorf("%+v, %+v", id, l)
	}
	// The log does not say that sari has decided this.
	var back []string
	for _, e := range log(t, rani, org, "") {
		if e.Result == "from before the restore" {
			back = append(back, e.Event+" "+e.Subject)
		}
	}
	if slices.Sort(back); !slices.Equal(back, []string{"device-revoke PC", "member-remove budi"}) {
		t.Error(back)
	}
}

func TestNewKey(t *testing.T) {
	s := testkit.NewServer(t)
	op := s.Operator(t)
	org, rani := s.Org(t, op, "A", "rani")
	other, _ := s.Org(t, op, "B", "sari")
	before := do[api.Certificates](t, rani, "POST", path(api.PathCertificates, org), nil)
	seen := do[api.Versions](t, rani, "POST", api.PathWatch, api.Versions{}).Organizations
	old := parse(t, before.Root)
	set := func(k signer.NewKey) error { return store.SetKey(t.Context(), s.Owner, k.Org, k.Root, k.Statement) }

	for _, leaked := range []bool{false, true} {
		next, err := s.Keys.Replace(org, leaked, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if err := set(signer.NewKey{Org: other, Root: next.Root}); err == nil {
			t.Error("another organization has the key now")
		}
		for range 2 { // again does no harm
			if err := set(next); err != nil {
				t.Fatal(err)
			}
		}
		// Whoever waits is told.
		now := do[api.Versions](t, rani, "POST", api.PathWatch, api.Versions{Organizations: seen}).Organizations
		if now[org] == seen[org] {
			t.Error("nobody is told")
		}
		seen = now
		c := do[api.Certificates](t, rani, "POST", path(api.PathCertificates, org), nil)
		root := parse(t, c.Root)
		if root.Equal(old) {
			t.Fatal("the key is the old one")
		}
		if _, err := cert.Verify([]*x509.Certificate{parse(t, c.Client)}, root, cert.Client, time.Now()); err != nil {
			t.Error(err)
		}
		if _, err := cert.Verify([]*x509.Certificate{parse(t, c.Client)}, old, cert.Client, time.Now()); err == nil {
			t.Error("the old key has signed a certificate")
		}
		if _, err := revocation.Open(root.PublicKey.(ed25519.PublicKey), org, c.Revoked); err != nil {
			t.Error(err)
		}
		var said *x509.Certificate
		if c.Statement != nil {
			said = parse(t, c.Statement)
		}
		if err := cert.Follow(old, root, said, time.Now()); (err == nil) == leaked {
			t.Errorf("leaked: %v, but %v", leaked, err)
		}
		if again, err := s.Keys.Current(org); err != nil || !bytes.Equal(again.Root, next.Root) || !bytes.Equal(again.Statement, next.Statement) {
			t.Error("show-key says something else", err)
		}
		old = root
	}
	if l := log(t, rani, org, ""); l[0].Event != "key-change" || l[0].Result != "leaked" || l[1].Event != "key-change" || l[1].Result != "ok" || l[0].Person != "" || l[2].Event == "key-change" {
		t.Errorf("%+v", l)
	}
	if _, err := s.Keys.Replace("ABCDEFGHIJKLMNOPQRSTUVWXYZ", false, time.Now()); err == nil {
		t.Error("a key for nobody")
	}
}

func parse(t *testing.T, der []byte) *x509.Certificate {
	t.Helper()
	x, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return x
}

// An operator can also be a member, which gives no right to make somebody an Owner.
func TestOperatorWhoIsMember(t *testing.T) {
	s := testkit.NewServer(t)
	op := s.Operator(t)
	org, rani := s.Org(t, op, "A", "rani")
	in := do[api.Invitation](t, rani, "POST", path(api.PathInvitations, org), api.InviteRequest{Email: "op@example.com", Role: api.Member})
	do[api.Accepted](t, op, "POST", api.PathAccept, api.InvitationRequest{Secret: secretOf(in)})
	do[api.Invitation](t, rani, "POST", path(api.PathInvitations, org), api.InviteRequest{Email: "new@example.com", Role: api.Member})
	want(t, "appoint", op.Do(t.Context(), "POST", path(api.PathOperatorOwner, org), api.InviteRequest{Email: "op2@example.com"}, nil), api.CodeForbidden)
	if d := details(t, rani, org); len(d.Invitations) != 1 || d.Invitations[0].Email != "new@example.com" {
		t.Errorf("%+v", d.Invitations)
	}
}

// Whoever is out must not come back with an invitation that they have sent to another account of their own.
func TestInvitationsEndWithTheirSender(t *testing.T) {
	s := testkit.NewServer(t)
	op := s.Operator(t)
	org, rani := s.Org(t, op, "A", "rani")
	aliID, ali := s.Join(t, rani, org, "ali", api.Owner)
	budiID, budi := s.Join(t, rani, org, "budi", api.Admin)
	invite := func(a *testkit.App, name string, role api.Role) string {
		return secretOf(do[api.Invitation](t, a, "POST", path(api.PathInvitations, org), api.InviteRequest{Email: name + "@example.com", Role: role}))
	}
	ali2, budi2 := s.Known(t, op, "ali2"), s.Known(t, op, "budi2")
	byAli, byBudi, byRani := invite(ali, "ali2", api.Owner), invite(budi, "budi2", api.Member), invite(rani, "sari", api.Member)
	do[any](t, rani, "DELETE", path(api.PathMember, org, aliID), nil)
	do[any](t, rani, "PATCH", path(api.PathMember, org, budiID), api.ChangeMember{Role: api.Member})
	for a, secret := range map[*testkit.App]string{ali2: byAli, budi2: byBudi} {
		if err := a.Do(t.Context(), "POST", api.PathAccept, api.InvitationRequest{Secret: secret}, nil); err == nil {
			t.Error("has joined")
		}
	}
	if len(me(t, s.SignIn(t, "sari")).Organizations) != 1 {
		t.Error("sari has not joined", byRani)
	}
}

func secretOf(i api.Invitation) string { return i.Link[strings.Index(i.Link, "#")+1:] }

// hold sends a request without the last byte of its body.
func hold(t *testing.T, r *http.Request) (c net.Conn, last []byte) {
	t.Helper()
	b, err := httputil.DumpRequestOut(r, true)
	if err != nil {
		t.Fatal(err)
	}
	if c, err = net.Dial("tcp", r.URL.Host); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	if _, err := c.Write(b[:len(b)-1]); err != nil {
		t.Fatal(err)
	}
	return c, b[len(b)-1:]
}

func TestHeldRequests(t *testing.T) {
	s := testkit.NewServer(t)
	op := s.Operator(t)
	org, rani := s.Org(t, op, "A", "rani")
	send := func(r *http.Request, then func()) int {
		t.Helper()
		c, last := hold(t, r)
		time.Sleep(200 * time.Millisecond) // it has arrived, but for the end
		if then != nil {
			then()
			_, _ = c.Write(last)
		}
		_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
		res, err := http.ReadResponse(bufio.NewReader(c), r)
		if errors.Is(err, os.ErrDeadlineExceeded) {
			t.Error("still open")
		} else if err != nil {
			return 0
		}
		res.Body.Close()
		return res.StatusCode
	}
	invite := func() *http.Request {
		return rani.Request(t.Context(), "POST", path(api.PathInvitations, org), api.InviteRequest{Email: "eve@example.com", Role: api.Owner})
	}
	if code := send(invite(), func() {}); code != http.StatusOK {
		t.Error("nothing has happened meanwhile:", code)
	}
	// The end of it comes after the device was revoked.
	if code := send(invite(), func() { do[any](t, rani, "DELETE", api.PathMe, nil) }); code != http.StatusUnauthorized {
		t.Error("a revoked device:", code)
	}
	// Nobody waits for the rest for long.
	strange, err := http.NewRequest("POST", s.URL+api.PathToken, strings.NewReader(`{"code":"x"}`))
	if err != nil {
		t.Fatal(err)
	}
	if code := send(strange, nil); code == http.StatusOK {
		t.Error(code)
	}
	for _, p := range []string{org + "/Users", "nothing"} {
		scim, err := http.NewRequest("POST", s.URL+orgs.DirectoryPath+p, strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		if code := send(scim, nil); code != http.StatusUnauthorized && code != http.StatusNotFound {
			t.Error(p, code)
		}
	}
}

// The other computers of the same person find this one if its owner wants that, and nobody else does.
func TestOwnComputers(t *testing.T) {
	s := testkit.NewServer(t)
	op := s.Operator(t)
	org, rani := s.Org(t, op, "A", "rani")
	budiID, budi := s.Join(t, rani, org, "budi", api.Admin)
	laptop := s.SignIn(t, "rani")
	hosts := func(a *testkit.App) []api.Host { return do[[]api.Host](t, a, "GET", path(api.PathHosts, org), nil) }
	ticket := func(a *testkit.App, host string) error {
		return a.Do(t.Context(), "POST", path(api.PathTicket, org), api.TicketRequest{Host: host}, nil)
	}
	report := func(r api.HostReport) { do[any](t, rani, "PUT", path(api.PathHost, org), r) }

	report(api.HostReport{Own: true})
	got := hosts(laptop)
	if len(got) != 1 || got[0].Device != rani.Device() || !got[0].Own || got[0].Relay {
		t.Errorf("%+v", got)
	}
	if l := slices.Concat(hosts(budi), hosts(rani)); len(l) != 0 {
		t.Errorf("%+v", l)
	}
	want(t, "the computer itself", ticket(rani, ""), "")
	want(t, "the other one", ticket(laptop, rani.Device()), "")
	want(t, "somebody else", ticket(budi, rani.Device()), api.CodeNotFound)

	// What is shared opens the relay to the member only if that is on too, and Own is not told to them.
	report(api.HostReport{Addresses: []string{"10.0.0.1"}, Port: 1, Own: true, Shares: []api.Share{{Member: budiID, Project: api.ShareScreen}}})
	if l := hosts(budi); len(l) != 1 || l[0].Own || l[0].Relay {
		t.Errorf("%+v", l)
	}
	want(t, "a member without the relay", ticket(budi, rani.Device()), api.CodeNotFound)
	report(api.HostReport{Addresses: []string{"10.0.0.1"}, Port: 1, Relay: true, Shares: []api.Share{{Member: budiID, Project: api.ShareScreen}}})
	want(t, "a member with it", ticket(budi, rani.Device()), "")
	want(t, "the other computer without Own", ticket(laptop, rani.Device()), api.CodeNotFound)
	if l := hosts(laptop); len(l) != 0 {
		t.Errorf("%+v", l)
	}
	report(api.HostReport{})
	want(t, "nothing", ticket(rani, ""), api.CodeNotFound)
}
