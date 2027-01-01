package httpapi_test

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"foxterm/protocol/api"
	"foxterm/server/internal/testkit"
)

func addPage(t *testing.T, a *testkit.App, org, id, parent, title string) {
	t.Helper()
	if err := tryPage(t.Context(), a, org, id, parent, title); err != nil {
		t.Fatal(title, err)
	}
}

func tryPage(ctx context.Context, a *testkit.App, org, id, parent, title string) error {
	return a.Do(ctx, "POST", path(api.PathWikiPages, org), api.NewWikiPages{Pages: []api.NewWikiPage{{ID: id, Parent: parent, Title: title, Body: "Text of " + title}}}, nil)
}

// tree follows a wiki as an app does, and writes its pages with two spaces for each level.
type tree struct {
	tag   string
	last  int64
	pages map[string]api.WikiPage
}

func (x *tree) follow(t *testing.T, a *testkit.App, org string) (changed int) {
	t.Helper()
	for {
		c := do[api.WikiChanges](t, a, "GET", path(api.PathWiki, org)+fmt.Sprint("?after=", x.last), nil)
		if x.pages == nil {
			x.pages = map[string]api.WikiPage{}
		}
		x.tag = c.Tag
		for _, p := range c.Pages {
			changed++
			if p.Change <= x.last {
				t.Error("the changes are not in order")
			}
			x.last = p.Change
			if delete(x.pages, p.ID); !p.Deleted {
				x.pages[p.ID] = p
			} else if p.Title+p.Body+p.Editor != "" {
				t.Error("a deleted page still says something:", p)
			}
		}
		if !c.More {
			return changed
		}
	}
}

func (x *tree) String() string {
	var b strings.Builder
	var below func(parent, indent string)
	below = func(parent, indent string) {
		var list []api.WikiPage
		for _, p := range x.pages {
			if p.Parent == parent {
				list = append(list, p)
			}
		}
		slices.SortFunc(list, func(a, b api.WikiPage) int {
			if a.Place < b.Place {
				return -1
			}
			return 1
		})
		for _, p := range list {
			b.WriteString(indent + p.Title + "\n")
			below(p.ID, indent+" ")
		}
	}
	below("", "")
	return b.String()
}

func TestWiki(t *testing.T) {
	t.Parallel()
	s := testkit.NewServer(t)
	ctx := t.Context()
	org, rani := s.Org(t, s.Operator(t), "A", "rani")
	_, ali := s.Join(t, rani, org, "ali", api.Member)
	page := func(id string) string { return path(api.PathWikiPage, org, id) }
	move := func(id, parent, before string) error {
		return ali.Do(ctx, "POST", path(api.PathWikiMove, org, id), api.MoveWikiPage{Parent: parent, Before: before}, nil)
	}
	var x tree
	is := func(what string, changed int, lines ...string) {
		t.Helper()
		n := x.follow(t, rani, org)
		if got, want := x.String(), strings.Join(append(lines, ""), "\n"); got != want || n != changed {
			t.Errorf("%s: %d changes, and\n%swanted %d and\n%s", what, n, got, changed, want)
		}
		var all tree
		if all.follow(t, ali, org); all.String() != x.String() {
			t.Errorf("%s: somebody new sees\n%s", what, all.String())
		}
	}

	tag := do[api.WikiChanges](t, ali, "GET", path(api.PathWiki, org), nil).Tag
	deploy, prod, back, start := rand.Text(), rand.Text(), rand.Text(), rand.Text()
	addPage(t, ali, org, deploy, "", "Deploy")
	addPage(t, ali, org, prod, deploy, "Production")
	addPage(t, ali, org, back, deploy, "Roll back")
	addPage(t, ali, org, start, "", " Getting\nstarted ")
	is("new", 4, "Deploy", " Production", " Roll back", "Getting started")
	addPage(t, ali, org, deploy, "", "Sent again")
	is("sent again", 0, "Deploy", " Production", " Roll back", "Getting started")

	// Two write the same page.
	saved := do[api.WikiSaved](t, rani, "PUT", page(prod), api.SaveWikiPage{Tag: tag, Base: 1, Title: "Server", Body: "one\r\ntwo"})
	if saved.Revision != 2 {
		t.Error(saved)
	}
	want(t, "an older base", ali.Do(ctx, "PUT", page(prod), api.SaveWikiPage{Tag: tag, Base: 1, Title: "Server", Body: "mine"}, nil), api.CodeStale)
	if again := do[api.WikiSaved](t, rani, "PUT", page(prod), api.SaveWikiPage{Tag: tag, Base: 1, Title: "Server", Body: "one\ntwo"}); again.Revision != 2 {
		t.Error("a repeated request made another revision:", again)
	}
	want(t, "the tag from before a restore", ali.Do(ctx, "PUT", page(prod), api.SaveWikiPage{Tag: "old", Base: 2, Title: "Server", Body: "mine"}, nil), api.CodeStale)
	is("saved", 1, "Deploy", " Server", " Roll back", "Getting started")
	if p := x.pages[prod]; p.Body != "one\ntwo" || p.Editor != "rani" || p.Revision != 2 {
		t.Error(p)
	}
	list := do[[]api.WikiRevision](t, ali, "GET", path(api.PathWikiRevisions, org, prod), nil)
	if len(list) != 2 || list[0].Number != 2 || list[0].Editor != "rani" || list[1].Editor != "ali" || list[1].Title != "Production" || list[0].Body != "" {
		t.Error(list)
	}
	if r := do[api.WikiRevision](t, ali, "GET", path(api.PathWikiRevision, org, prod, "1"), nil); r.Body != "Text of Production" {
		t.Error(r)
	}

	// Moving.
	for what, err := range map[string]error{"below itself": move(deploy, deploy, ""), "below its child": move(deploy, prod, ""), "below nothing": move(prod, rand.Text(), ""), "before one elsewhere": move(prod, deploy, start)} {
		want(t, what, err, api.CodeConflict)
	}
	want(t, "no page", move(rand.Text(), "", ""), api.CodeNotFound)
	if err := errors.Join(move(back, deploy, prod), move(start, "", deploy)); err != nil {
		t.Fatal(err)
	}
	is("moved", 2, "Getting started", "Deploy", " Roll back", " Server")
	// Until there is no number left between two places.
	other := rand.Text()
	addPage(t, ali, org, other, deploy, "Other")
	x.follow(t, rani, org)
	quiet := x.pages[prod].Change
	for i := range 60 {
		id := []string{back, other}[i%2]
		by := []*testkit.App{ali, rani}[i%2] // each has a limit of its own
		if err := by.Do(ctx, "POST", path(api.PathWikiMove, org, id), api.MoveWikiPage{Parent: deploy, Before: []string{other, back}[i%2]}, nil); err != nil {
			t.Fatal(err)
		}
	}
	x.follow(t, rani, org)
	is("moved often", 0, "Getting started", "Deploy", " Server", " Other", " Roll back")
	if x.pages[prod].Change == quiet {
		t.Error("the places never ran out, so this has tried nothing")
	}

	// The trash.
	do[any](t, ali, "DELETE", page(back), nil)
	do[any](t, ali, "DELETE", page(deploy), nil)
	is("deleted", 4, "Getting started")
	want(t, "save a deleted page", ali.Do(ctx, "PUT", page(prod), api.SaveWikiPage{Tag: tag, Base: 2, Title: "x"}, nil), api.CodeNotFound)
	want(t, "below a deleted page", tryPage(ctx, ali, org, rand.Text(), deploy, "x"), api.CodeConflict)
	trash := do[[]api.WikiTrashed](t, ali, "GET", path(api.PathWikiTrash, org), nil)
	if len(trash) != 2 || trash[0].Title != "Deploy" || trash[0].Below != 2 || trash[0].By != "ali" || trash[1].Title != "Roll back" || trash[1].Below != 0 {
		t.Error(trash)
	}
	want(t, "only a part of it", ali.Do(ctx, "POST", path(api.PathWikiRestore, org, prod), nil, nil), api.CodeNotFound)
	do[any](t, ali, "POST", path(api.PathWikiRestore, org, back), nil)
	is("restored without its parent", 1, "Getting started", "Roll back")
	do[any](t, ali, "POST", path(api.PathWikiRestore, org, deploy), nil)
	x.follow(t, rani, org)
	if got := x.String(); !strings.Contains(got, "Deploy\n Server\n Other\n") {
		t.Error(got)
	}

	// For good.
	do[any](t, ali, "DELETE", page(deploy), nil)
	want(t, "a member", ali.Do(ctx, "DELETE", path(api.PathWikiForever, org, deploy), nil, nil), api.CodeForbidden)
	want(t, "not in the trash", rani.Do(ctx, "DELETE", path(api.PathWikiForever, org, start), nil, nil), api.CodeNotFound)
	do[any](t, rani, "DELETE", path(api.PathWikiForever, org, deploy), nil)
	want(t, "restore what is gone", ali.Do(ctx, "POST", path(api.PathWikiRestore, org, deploy), nil, nil), api.CodeNotFound)
	want(t, "read what is gone", ali.Do(ctx, "GET", path(api.PathWikiRevisions, org, prod), nil, nil), api.CodeNotFound)
	want(t, "an old revision of it", ali.Do(ctx, "GET", path(api.PathWikiRevision, org, prod, "1"), nil, nil), api.CodeNotFound)
	x.follow(t, rani, org)
	is("gone", 0, "Getting started", "Roll back")

	// A password in an old revision.
	do[any](t, ali, "PUT", page(start), api.SaveWikiPage{Tag: tag, Base: 1, Title: "Getting started", Body: "fixed"})
	one := path(api.PathWikiRevision, org, start, "1")
	want(t, "a member", ali.Do(ctx, "DELETE", one, nil, nil), api.CodeForbidden)
	want(t, "the newest one", rani.Do(ctx, "DELETE", path(api.PathWikiRevision, org, start, "2"), nil, nil), api.CodeConflict)
	want(t, "no number", rani.Do(ctx, "DELETE", path(api.PathWikiRevision, org, start, "x"), nil, nil), api.CodeNotFound)
	do[any](t, rani, "DELETE", one, nil)
	if r := do[api.WikiRevision](t, ali, "GET", one, nil); !r.Gone || r.Body+r.Title != "" || r.Editor != "ali" {
		t.Error(r)
	}
	do[any](t, ali, "POST", path(api.PathWikiLog, org), api.WikiEvent{Event: api.WikiExport, Pages: 2})
	want(t, "another event", ali.Do(ctx, "POST", path(api.PathWikiLog, org), api.WikiEvent{Event: "member-remove"}, nil), api.CodeInvalid)
	var events []string
	for _, e := range do[[]api.LogEntry](t, rani, "GET", path(api.PathLog, org), nil)[:3] {
		events = append(events, e.Event+" "+e.Subject+" "+e.Result+" "+e.Person)
	}
	if got := strings.Join(events, "|"); got != "wiki-export  2 pages ali|wiki-delete-revision Getting started revision 1 rani|wiki-delete-forever Deploy 3 pages rani" {
		t.Error(got)
	}
	// What counts for the limit is what there is.
	db, err := pgx.Connect(ctx, s.Owner)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(ctx)
	var right bool
	if err := db.QueryRow(ctx, "SELECT wiki_size = (SELECT sum(size) FROM wiki_revisions) AND wiki_size > 0 FROM organizations").Scan(&right); err != nil || !right {
		t.Error("the size is wrong", err)
	}
}

func TestWikiLimits(t *testing.T) {
	t.Parallel()
	s := testkit.NewServer(t)
	ctx := t.Context()
	s.Orgs.SetWikiSize(1 << 20)
	org, rani := s.Org(t, s.Operator(t), "A", "rani")
	add := func(pages ...api.NewWikiPage) error {
		return rani.Do(ctx, "POST", path(api.PathWikiPages, org), api.NewWikiPages{Pages: pages}, nil)
	}
	parent := ""
	var ids []string
	for i := range api.MaxWikiDepth {
		id := rand.Text()
		addPage(t, rani, org, id, parent, fmt.Sprint("Level ", i+1))
		ids, parent = append(ids, id), id
	}
	want(t, "too deep", tryPage(ctx, rani, org, rand.Text(), parent, "x"), api.CodeConflict)
	pair := rand.Text()
	if err := add(api.NewWikiPage{ID: pair, Title: "Pair"}, api.NewWikiPage{ID: rand.Text(), Parent: pair, Title: "Below"}); err != nil {
		t.Fatal(err)
	}
	want(t, "too deep with what is below", rani.Do(ctx, "POST", path(api.PathWikiMove, org, pair), api.MoveWikiPage{Parent: ids[6]}, nil), api.CodeConflict)
	do[any](t, rani, "POST", path(api.PathWikiMove, org, pair), api.MoveWikiPage{Parent: ids[5]})

	big := strings.Repeat("<", api.MaxWikiBody)
	for what, p := range map[string]api.NewWikiPage{
		"no title": {ID: rand.Text(), Title: " \n"}, "a long title": {ID: rand.Text(), Title: strings.Repeat("é", api.MaxWikiTitle+1)}, "a path as an ID": {ID: "../../../etc/passwd-------", Title: "x"},
		"a short ID": {ID: "A", Title: "x"}, "too large": {ID: rand.Text(), Title: "x", Body: big + "x"}, "a control character": {ID: rand.Text(), Title: "x", Body: "a\x00b"},
	} {
		want(t, what, add(p), api.CodeInvalid)
	}
	want(t, "nothing", add(), api.CodeInvalid)
	// Half of a request does not stay.
	first := rand.Text()
	want(t, "the second one is wrong", add(api.NewWikiPage{ID: first, Title: "First"}, api.NewWikiPage{ID: rand.Text(), Parent: rand.Text(), Title: "Second"}), api.CodeConflict)
	// Full. JSON makes each of these six times as large, and the answers must stay below what an app reads.
	var last error
	n := 0
	for ; last == nil && n < 9; n++ {
		last = add(api.NewWikiPage{ID: rand.Text(), Title: "Big", Body: big})
	}
	want(t, "full", last, api.CodeConflict)
	if n != 4 {
		t.Error("full after", n)
	}
	var x tree
	x.follow(t, rani, org)
	if _, ok := x.pages[first]; ok || len(x.pages) != 8+2+3 {
		t.Error(len(x.pages), ok)
	}
	res, err := http.DefaultClient.Do(rani.Request(ctx, "GET", path(api.PathWiki, org), nil))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if n, err := io.Copy(io.Discard, res.Body); err != nil || n > 4<<20 {
		t.Error("an answer has", n, err)
	}
}

// A request with pages can be large, but only from somebody who is signed in.
func TestWikiLargeRequest(t *testing.T) {
	t.Parallel()
	s := testkit.NewServer(t)
	ctx := t.Context()
	org, rani := s.Org(t, s.Operator(t), "A", "rani")
	pages := api.NewWikiPages{}
	for range 6 {
		pages.Pages = append(pages.Pages, api.NewWikiPage{ID: rand.Text(), Title: "x", Body: strings.Repeat("x", api.MaxWikiBody)})
	}
	do[api.WikiAdded](t, rani, "POST", path(api.PathWikiPages, org), pages)
	want(t, "too large elsewhere", rani.Do(ctx, "POST", path(api.PathWikiLog, org), pages, nil), api.CodeInvalid)
	stranger := testkit.NewApp(s.URL)
	stranger.Token = "wrong"
	r := stranger.Request(ctx, "POST", path(api.PathWikiPages, org), nil)
	var sent atomic.Int64 // the transport can still read after Do has returned
	r.Body, r.ContentLength = io.NopCloser(readerFunc(func(p []byte) (int, error) { sent.Add(int64(len(p))); time.Sleep(time.Millisecond); return len(p), nil })), api.MaxWikiRequest
	res, err := http.DefaultClient.Do(r)
	if err == nil {
		defer res.Body.Close()
		if res.StatusCode != http.StatusUnauthorized {
			t.Error(res.Status)
		}
	}
	if sent.Load() >= api.MaxWikiRequest {
		t.Error("the server has read all of it")
	}
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(p []byte) (int, error) { return f(p) }

// Whatever many do at once, nobody hears of a change before an earlier one, and no page ends up below itself.
func TestWikiAtOnce(t *testing.T) {
	t.Parallel()
	s := testkit.NewServer(t)
	ctx := t.Context()
	org, rani := s.Org(t, s.Operator(t), "A", "rani")
	a, b := rand.Text(), rand.Text()
	addPage(t, rani, org, a, "", "A")
	addPage(t, rani, org, b, "", "B")
	tag := do[api.WikiChanges](t, rani, "GET", path(api.PathWiki, org), nil).Tag
	var all sync.WaitGroup
	var mu sync.Mutex
	saved := 0
	for i := range 12 {
		all.Go(func() {
			switch i % 3 {
			case 0:
				_ = rani.Do(ctx, "POST", path(api.PathWikiMove, org, a), api.MoveWikiPage{Parent: b}, nil)
			case 1:
				_ = rani.Do(ctx, "POST", path(api.PathWikiMove, org, b), api.MoveWikiPage{Parent: a}, nil)
			default:
				if rani.Do(ctx, "PUT", path(api.PathWikiPage, org, a), api.SaveWikiPage{Tag: tag, Base: 1, Title: "A", Body: fmt.Sprint(i)}, nil) == nil {
					mu.Lock()
					saved++
					mu.Unlock()
				}
			}
		})
	}
	all.Wait()
	var x tree
	if x.follow(t, rani, org); saved != 1 || strings.Count(x.String(), "\n") != 2 {
		t.Errorf("%d were saved, and there is\n%s", saved, x.String())
	}
}

// Those who wait hear of the wiki, and an app that does not know it is left alone.
func TestWikiWatch(t *testing.T) {
	t.Parallel()
	s := testkit.NewServer(t)
	org, rani := s.Org(t, s.Operator(t), "A", "rani")
	_, ali := s.Join(t, rani, org, "ali", api.Member)
	seen := do[api.Versions](t, ali, "POST", api.PathWatch, api.Versions{Wiki: map[string]string{}})
	old := do[api.Versions](t, rani, "POST", api.PathWatch, api.Versions{})
	if seen.Wiki[org] == "" || old.Wiki != nil || len(old.Organizations) != 1 {
		t.Fatal(seen, old)
	}
	next, quiet := make(chan api.Versions, 1), make(chan api.Versions, 1)
	watch := func(a *testkit.App, v api.Versions, to chan api.Versions) {
		var out api.Versions
		if a.Do(t.Context(), "POST", api.PathWatch, v, &out) == nil {
			to <- out
		}
	}
	go watch(ali, seen, next)
	go watch(rani, old, quiet)
	time.Sleep(200 * time.Millisecond)
	addPage(t, rani, org, rand.Text(), "", "New")
	select {
	case v := <-next:
		if v.Wiki[org] == seen.Wiki[org] || v.Organizations[org] != seen.Organizations[org] {
			t.Error(v, seen)
		}
	case <-time.After(5 * time.Second):
		t.Error("nobody has told")
	}
	select {
	case v := <-quiet:
		t.Error("an older app was woken:", v)
	case <-time.After(300 * time.Millisecond):
	}
}

// The history says what was written by an agent, and an organization can keep agents out.
func TestWikiAgents(t *testing.T) {
	t.Parallel()
	s := testkit.NewServer(t)
	org, rani := s.Org(t, s.Operator(t), "A", "rani")
	id := rand.Text()
	add := func(id, agent string) error {
		return rani.Do(t.Context(), "POST", path(api.PathWikiPages, org), api.NewWikiPages{Pages: []api.NewWikiPage{{ID: id, Title: "Deploy", Body: "one", Agent: agent}}}, nil)
	}
	save := func(tag string, base int64, body, agent string) error {
		return rani.Do(t.Context(), "PUT", path(api.PathWikiPage, org, id), api.SaveWikiPage{Tag: tag, Base: base, Title: "Deploy", Body: body, Agent: agent}, nil)
	}
	want(t, "a name that is none", add(id, "<b>Claude</b>"), api.CodeInvalid)
	want(t, "a new page", add(id, "claude"), "")
	x := &tree{}
	x.follow(t, rani, org)
	if p := x.pages[id]; p.Agent != "claude" || p.Editor == "" {
		t.Errorf("%+v", p)
	}
	want(t, "a name that is too long", save(x.tag, 1, "two", strings.Repeat("a", 41)), api.CodeInvalid)
	want(t, "by the user", save(x.tag, 1, "two", ""), "")
	want(t, "by the agent", save(x.tag, 2, "three", "codex"), "")
	var agents []string
	for _, r := range do[[]api.WikiRevision](t, rani, "GET", path(api.PathWikiRevisions, org, id), nil) {
		agents = append(agents, r.Agent)
	}
	if !slices.Equal(agents, []string{"codex", "", "claude"}) {
		t.Errorf("%q", agents)
	}

	want(t, "the policy", rani.Do(t.Context(), "PUT", path(api.PathPolicy, org), api.Policy{NoWikiAgents: true}, nil), "")
	want(t, "an agent changes a page", save(x.tag, 3, "four", "claude"), api.CodeForbidden)
	want(t, "an agent adds a page", add(rand.Text(), "claude"), api.CodeForbidden)
	want(t, "the user can", save(x.tag, 3, "four", ""), "")
}
