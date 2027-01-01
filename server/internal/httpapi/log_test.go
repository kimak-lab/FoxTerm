package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"foxterm/protocol/api"
	"foxterm/server/internal/testkit"
)

func log(t *testing.T, a *testkit.App, org, query string) []api.LogEntry {
	t.Helper()
	return do[[]api.LogEntry](t, a, "GET", path(api.PathLog, org)+query, nil)
}

func TestLog(t *testing.T) {
	t.Parallel()
	s := testkit.NewServer(t)
	op := s.Operator(t)
	org, rani := s.Org(t, op, "A", "rani")
	other, eve := s.Org(t, op, "B", "eve")
	budiID, budi := s.Join(t, rani, org, "budi", api.Member)
	sariID, sari := s.Join(t, rani, org, "sari", api.Member)
	invite := func(name string) api.Invitation {
		return do[api.Invitation](t, rani, "POST", path(api.PathInvitations, org), api.InviteRequest{Email: name + "@example.com", Role: api.Member})
	}
	one, two, three := invite("one"), invite("two"), invite("three")
	do[any](t, rani, "DELETE", path(api.PathOneInvitation, org, one.ID), nil)
	for name, i := range map[string]api.Invitation{"Two": two, "Three": three} { // they wait for an Admin
		do[any](t, s.SignInAs(t, map[string]any{"sub": name, "name": name, "email": name + "@example.com"}), "POST", api.PathAccept, api.InvitationRequest{Secret: i.Link})
	}
	do[any](t, rani, "DELETE", path(api.PathOneInvitation, org, two.ID), nil)
	do[any](t, rani, "POST", path(api.PathApprove, org, three.ID), nil)
	do[any](t, rani, "PATCH", path(api.PathMember, org, sariID), api.ChangeMember{Role: api.Admin})
	do[any](t, rani, "PATCH", path(api.PathMember, org, sariID), api.ChangeMember{Role: api.Admin}) // nothing new
	phone := s.SignIn(t, "budi")
	do[any](t, budi, "DELETE", path(api.PathDevice, phone.Device()), nil)
	ops := do[api.Group](t, sari, "POST", path(api.PathGroups, org), api.GroupRequest{Name: "Ops", Members: []string{budiID}})
	do[any](t, sari, "PUT", path(api.PathGroup, org, ops.ID), api.GroupRequest{Name: "Team", Members: []string{sariID}})
	do[any](t, sari, "DELETE", path(api.PathGroup, org, ops.ID), nil)
	do[any](t, sari, "PUT", path(api.PathPolicy, org), api.Policy{MaxRole: "viewer", MaxDays: 7})
	do[any](t, rani, "DELETE", path(api.PathMember, org, sariID), nil)
	do[any](t, budi, "DELETE", path(api.PathMember, org, budiID), nil)
	db, err := pgx.Connect(t.Context(), s.Owner)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(t.Context())
	if _, err := db.Exec(t.Context(), "UPDATE organizations SET review = true, confirm = true WHERE id = $1", org); err != nil {
		t.Fatal(err)
	}
	do[any](t, rani, "POST", path(api.PathReviewed, org), nil)
	do[any](t, rani, "POST", path(api.PathReviewed, org), nil) // nothing new
	do[any](t, op, "POST", path(api.PathOperatorConfirm, org), nil)

	all := log(t, rani, org, "?limit=500")
	var got []string
	for _, e := range slices.Backward(all) {
		got = append(got, strings.Join([]string{e.Person, e.Event, e.Subject, e.Role, e.Result}, "|"))
		if slices.Contains(api.HostEvents, e.Event) || e.Host != "" || e.Owner != "" || time.Since(e.Time) > time.Minute || e.Device != "PC" || e.Email != e.Person+"@example.com" {
			t.Errorf("%+v", e)
		}
	}
	if list := []string{
		"op|organization-create|A||ok", "op|invitation-create|rani@example.com|owner|ok", "rani|member-join|rani|owner|ok",
		"rani|invitation-create|budi@example.com|member|ok", "budi|member-join|budi|member|ok", "rani|invitation-create|sari@example.com|member|ok", "sari|member-join|sari|member|ok",
		"rani|invitation-create|one@example.com|member|ok", "rani|invitation-create|two@example.com|member|ok", "rani|invitation-create|three@example.com|member|ok",
		"rani|invitation-cancel|one@example.com|member|ok", "rani|invitation-refuse|two@example.com|member|ok",
		"rani|invitation-approve|three@example.com|member|ok", "rani|member-join|Three|member|ok",
		"rani|member-role|sari|admin|was member", "budi|device-add|PC||ok", "budi|device-revoke|PC||ok",
		"sari|group-create|Ops||+budi", "sari|group-rename|Team||was Ops", "sari|group-change|Team||+sari, -budi", "sari|group-delete|Team||ok",
		"sari|policy-change||viewer|maxRole=viewer maxDays=7 confirmAgents=false noScreens=false noWikiAgents=false", "rani|member-remove|sari|admin|ok", "budi|member-leave|budi|member|ok",
		"rani|restore-review|||ok", "op|restore-confirm|||ok",
	}; !slices.Equal(got, list) {
		t.Errorf("the log has\n%s\ninstead of\n%s", strings.Join(got, "\n"), strings.Join(list, "\n"))
	}
	text, _ := json.Marshal(all)
	for _, secret := range []string{rani.Token, budi.Token, secretOf(one), secretOf(two), secretOf(three), "#", "/"} {
		if strings.Contains(string(text), secret) {
			t.Errorf("the log has %q", secret)
		}
	}

	// The newest first, in pages.
	var pages []api.LogEntry
	for before := ""; ; {
		page := log(t, rani, org, "?limit=10"+before)
		pages = append(pages, page...)
		if len(page) < 10 {
			break
		}
		before = fmt.Sprintf("&before=%d", page[9].ID)
	}
	if a, _ := json.Marshal(pages); string(a) != string(text) {
		t.Errorf("pages:\n%s\n%s", a, text)
	}
	for _, q := range []string{"?limit=x", "?limit=-1", "?before=1.5"} {
		want(t, q, rani.Do(t.Context(), "GET", path(api.PathLog, org)+q, nil, nil), api.CodeInvalid)
	}
	want(t, "who has left", budi.Do(t.Context(), "GET", path(api.PathLog, org), nil, nil), api.CodeNotFound)
	want(t, "the operator", op.Do(t.Context(), "GET", path(api.PathLog, org), nil, nil), api.CodeNotFound)
	want(t, "an Owner of another organization", eve.Do(t.Context(), "GET", path(api.PathLog, org), nil, nil), api.CodeNotFound)
	if l := log(t, eve, other, ""); len(l) != 3 || l[0].ID != 3 {
		t.Errorf("another organization: %+v", l)
	}
}

func TestHostLog(t *testing.T) {
	t.Parallel()
	s := testkit.NewServer(t)
	op := s.Operator(t)
	org, rani := s.Org(t, op, "A", "rani")
	other, eve := s.Org(t, op, "B", "eve")
	budiID, budi := s.Join(t, rani, org, "budi", api.Member)
	sariID, sari := s.Join(t, rani, org, "sari", api.Member)
	tell := func(a *testkit.App, events ...api.HostEvent) error {
		return a.Do(t.Context(), "POST", path(api.PathLog, org), events, nil)
	}
	event := func(id string) api.HostEvent {
		return api.HostEvent{ID: id, Time: time.Now(), Event: "guest-connect", Result: "ok", Member: budiID, Device: budi.Device(), Project: "shop", Role: "viewer"}
	}
	told := func(a *testkit.App) (out []api.LogEntry) {
		t.Helper()
		for _, e := range log(t, a, org, "?limit=500") {
			if e.Host != "" {
				out = append(out, e)
			}
		}
		return out
	}
	with := func(e api.HostEvent, fn func(*api.HostEvent)) api.HostEvent { fn(&e); return e }
	old, future := with(event("old"), func(e *api.HostEvent) { e.Time = time.Now().AddDate(-1, 0, 0) }), with(event("future"), func(e *api.HostEvent) { e.Time = time.Now().Add(time.Hour) })
	// sari is only a member, and tells about their computer.
	want(t, "tell", tell(sari, event("1"), event("1"), old, future), "")
	want(t, "again", tell(sari, event("1"), with(event("2"), func(e *api.HostEvent) {
		e.Result, e.Project, e.Role = "refused:\n/home/sari/secret C:\\x "+strings.Repeat("é", 200), "/home/sari", "root"
	})), "")
	want(t, "the same ID on another host", tell(budi, with(event("1"), func(e *api.HostEvent) { e.Member, e.Device = sariID, rani.Device() })), "")
	l := told(rani)
	if len(l) != 5 {
		t.Fatalf("%+v", l)
	}
	if e := l[4]; e.Person != "budi" || e.Email != "budi@example.com" || e.Device != "PC" || e.Host != "PC" || e.Owner != "sari" || e.Event != "guest-connect" || e.Project != "shop" || e.Role != "viewer" {
		t.Errorf("%+v", e)
	}
	if d := time.Since(l[3].Time); d < 7*24*time.Hour-time.Minute || d > 7*24*time.Hour+time.Minute {
		t.Error("an old one is from", l[3].Time)
	}
	if d := time.Since(l[2].Time); d < 0 || d > time.Minute {
		t.Error("one from the future is from", l[2].Time)
	}
	if e := l[1]; strings.ContainsAny(e.Result+e.Project, "/\\\n") || len([]rune(e.Result)) != 100 || !strings.HasPrefix(e.Result, "refused: … … é") || e.Role != "" || e.Project != "" {
		t.Errorf("%+v", e)
	}
	if e := l[0]; e.Owner != "budi" || e.Person != "sari" || e.Device != "" { // the computer is not one of sari
		t.Errorf("%+v", e)
	}
	// Members see what is about them or their computers.
	_, ali := s.Join(t, rani, org, "ali", api.Member)
	if a, b, c := told(sari), told(budi), told(ali); len(a) != 5 || len(b) != 5 || len(c) != 0 {
		t.Error(len(a), len(b), len(c))
	}
	if l := log(t, ali, org, ""); len(l) != 1 || l[0].Event != "member-join" {
		t.Errorf("%+v", l)
	}

	for name, e := range map[string]api.HostEvent{
		"an event of the server": with(event("x"), func(e *api.HostEvent) { e.Event = "member-remove" }),
		"no event":               with(event("x"), func(e *api.HostEvent) { e.Event = "" }),
		"no ID":                  event(""),
		"a long ID":              event(strings.Repeat("x", 65)),
		"nobody":                 with(event("x"), func(e *api.HostEvent) { e.Member = "" }),
	} {
		want(t, name, tell(sari, event("good"), e), api.CodeInvalid)
	}
	want(t, "too many at once", tell(sari, make([]api.HostEvent, api.MaxEvents+1)...), api.CodeInvalid)
	want(t, "nothing", tell(sari), "")
	want(t, "another organization", tell(eve, event("x")), api.CodeNotFound)
	if n := len(told(rani)); n != 5 {
		t.Error(n, "entries: some of what was refused is there")
	}
	// Nobody finds out who has an ID in another organization.
	if err := eve.Do(t.Context(), "POST", path(api.PathLog, other), []api.HostEvent{event("1")}, nil); err != nil {
		t.Error(err)
	}
	if e := log(t, eve, other, "")[0]; e.Host != "PC" || e.Owner != "eve" || e.Person != "" || e.Email != "" || e.Device != "" {
		t.Errorf("%+v", e)
	}
	// The end of a connection comes after somebody was removed, and still has their name.
	do[any](t, rani, "DELETE", path(api.PathMember, org, budiID), nil)
	want(t, "after the removal", tell(sari, with(event("3"), func(e *api.HostEvent) { e.Event = "guest-disconnect" })), "")
	if e := told(rani)[0]; e.Event != "guest-disconnect" || e.Person != "budi" || e.Device != "PC" {
		t.Errorf("%+v", e)
	}

	// Nobody fills the disk.
	db, err := pgx.Connect(t.Context(), s.Owner)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(t.Context())
	if _, err := db.Exec(t.Context(), "INSERT INTO log (org, id, time, event, result, host_device, event_id) SELECT $1, 1000 + n, now() - '6 days'::interval, 'open', 'ok', $2, 'many-' || n FROM generate_series(1, 4994) n", org, sari.Device()); err != nil {
		t.Fatal(err)
	}
	want(t, "the last of the day", tell(sari, event("4")), "")
	want(t, "one more", tell(sari, event("5")), api.CodeLimit)
	want(t, "what is there already", tell(sari, event("4")), "")
	want(t, "another host", tell(rani, event("1")), "")

	// Old entries go, and new ones stay.
	if _, err := db.Exec(t.Context(), "UPDATE log SET time = now() - '91 days'::interval WHERE event = 'open'"); err != nil {
		t.Fatal(err)
	}
	var before, left int
	if err := db.QueryRow(t.Context(), "SELECT count(*) FROM log WHERE event <> 'open'").Scan(&before); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); s.Orgs.Forget(ctx, 90, func(err error) { t.Error(err) }) }()
	for range 50 {
		if err := db.QueryRow(t.Context(), "SELECT count(*) FROM log").Scan(&left); err != nil {
			t.Fatal(err)
		}
		if left == before {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	cancel()
	<-done
	if left != before {
		t.Errorf("%d entries instead of %d", left, before)
	}
	s.Orgs.Forget(t.Context(), 0, nil) // keeps all, and returns
}
