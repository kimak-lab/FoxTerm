package wiki

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"foxterm/internal/domain/wiki"
	"foxterm/internal/infra/wikifiles"
	"foxterm/protocol/api"
)

// server has one wiki, and does what the real one does with it as far as the app can tell.
type server struct {
	mu      sync.Mutex
	tag     string
	change  int64
	pages   map[string]api.WikiPage
	down    error
	few     int // pages in one answer
	asked   int
	log     []api.WikiEvent
	added   int
	failAt  int // the number of the request for new pages that fails
	batches int
	agents  map[string]string // who has written a page, by ID
}

func (f *server) version() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.tag + "." + fmt.Sprint(f.change)
}

func (f *server) set(p api.WikiPage) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.setLocked(p)
}

func (f *server) setLocked(p api.WikiPage) {
	f.change++
	p.Change = f.change
	if p.Deleted {
		p = api.WikiPage{ID: p.ID, Change: p.Change, Deleted: true}
	}
	f.pages[p.ID] = p
}

func (f *server) call(_ context.Context, account, method, path string, in, out any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down != nil {
		return f.down
	}
	if account != "me" {
		return errors.New("the wrong account")
	}
	u, _ := url.Parse(path)
	body, _ := json.Marshal(in)
	answer := func(v any) error {
		b, _ := json.Marshal(v)
		return json.Unmarshal(b, out)
	}
	rest := strings.TrimPrefix(u.Path, "/v1/organizations/acme/wiki")
	switch {
	case method == "GET" && rest == "":
		f.asked++
		after, _ := strconv.ParseInt(u.Query().Get(api.ParamAfter), 10, 64)
		var list []api.WikiPage
		for _, p := range f.pages {
			if p.Change > after {
				list = append(list, p)
			}
		}
		slices.SortFunc(list, func(a, b api.WikiPage) int { return int(a.Change - b.Change) })
		n := min(len(list), f.few)
		return answer(api.WikiChanges{Tag: f.tag, Pages: list[:n], More: n < len(list)})
	case method == "POST" && rest == "/pages":
		var r api.NewWikiPages
		_ = json.Unmarshal(body, &r)
		if f.batches++; f.batches == f.failAt {
			return errors.New("the connection broke")
		}
		for _, p := range r.Pages {
			if _, ok := f.pages[p.ID]; !ok {
				f.added++
				f.agents[p.ID] = p.Agent
				f.setLocked(api.WikiPage{ID: p.ID, Parent: p.Parent, Title: p.Title, Body: p.Body, Revision: 1, Place: float64(len(f.pages) + 1)})
			}
		}
		return nil
	case method == "PUT":
		id := strings.TrimPrefix(rest, "/pages/")
		var r api.SaveWikiPage
		_ = json.Unmarshal(body, &r)
		p, ok := f.pages[id]
		if !ok || p.Deleted {
			return &api.Error{Code: api.CodeNotFound, Message: "no page"}
		}
		if p.Revision != r.Base || f.tag != r.Tag {
			return &api.Error{Code: api.CodeStale, Message: "stale"}
		}
		f.agents[id] = r.Agent
		p.Title, p.Body, p.Revision = r.Title, r.Body, p.Revision+1
		f.setLocked(p)
		return answer(api.WikiSaved{Revision: p.Revision})
	case rest == "/log":
		var e api.WikiEvent
		_ = json.Unmarshal(body, &e)
		f.log = append(f.log, e)
		return nil
	}
	return &api.Error{Code: api.CodeNotFound, Message: method + " " + path}
}

func setup(t *testing.T) (*server, *Service, Config) {
	t.Helper()
	old := retryAfter
	retryAfter = []time.Duration{10 * time.Millisecond}
	t.Cleanup(func() { retryAfter = old })
	f := &server{tag: "one", pages: map[string]api.WikiPage{}, agents: map[string]string{}, few: 2}
	cfg := Config{Store: wikifiles.Store(filepath.Join(t.TempDir(), "wiki")), Folders: wikifiles.Folders{}, Call: f.call, Refuse: func() error { return nil }, NewID: rand.Text}
	s := New(cfg)
	t.Cleanup(s.Close)
	return f, s, cfg
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func titles(t *testing.T, s *Service) string {
	t.Helper()
	v, err := s.Look("me", "acme")
	if err != nil {
		return err.Error()
	}
	var out []string
	for _, p := range v.Pages {
		out = append(out, p.Title)
	}
	return strings.Join(out, " ")
}

// until waits for something that another goroutine does.
func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 500 {
		if ok() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("not in time:", what)
}

func (f *server) news(s *Service) { s.News("me", map[string]string{"acme": f.version()}, nil) }

func TestFollow(t *testing.T) {
	f, s, cfg := setup(t)
	var ids []string
	for i := range 5 {
		ids = append(ids, rand.Text())
		f.set(api.WikiPage{ID: ids[i], Title: fmt.Sprint("P", i), Body: "Text " + fmt.Sprint(i), Place: float64(i), Revision: 1})
	}
	if v := must(s.Look("me", "acme")); v.Ready {
		t.Error("ready before the server has said anything")
	}
	f.news(s)
	until(t, "all pages", func() bool { return titles(t, s) == "P0 P1 P2 P3 P4" })
	until(t, "ready", func() bool { return must(s.Look("me", "acme")).Ready })
	f.set(api.WikiPage{ID: ids[1], Deleted: true})
	f.set(api.WikiPage{ID: ids[2], Title: "New", Body: "zebra", Place: 9, Revision: 2})
	f.news(s)
	until(t, "the changes", func() bool { return titles(t, s) == "P0 P3 P4 New" })
	if h := must(s.Search("me", "acme", "zebra")); len(h) != 1 || h[0].ID != ids[2] {
		t.Error(h)
	}
	if h := must(s.Search("me", "acme", "text")); len(h) != 3 {
		t.Error("finds what is not there anymore:", h)
	}
	f.mu.Lock()
	asked := f.asked
	f.mu.Unlock()
	f.news(s)
	time.Sleep(50 * time.Millisecond)
	f.mu.Lock()
	if f.asked != asked {
		t.Error("asked again without news")
	}
	// The app starts again, and the server is away.
	f.down = errors.New("no server")
	f.mu.Unlock()
	s.Close()
	s = New(cfg)
	defer s.Close()
	s.News("me", nil, f.down)
	v := must(s.Look("me", "acme"))
	if titles(t, s) != "P0 P3 P4 New" || !v.Silent || v.Old || !v.Ready || v.Checked.IsZero() {
		t.Error(v)
	}
	if h := must(s.Search("me", "acme", "zebra")); len(h) != 1 {
		t.Error(h)
	}
	// It comes back during an attempt.
	f.set(api.WikiPage{ID: rand.Text(), Title: "Later", Place: 10})
	f.news(s)
	until(t, "a problem", func() bool { return must(s.Look("me", "acme")).Problem != "" })
	f.mu.Lock()
	f.down = nil
	f.mu.Unlock()
	until(t, "the page after a break", func() bool {
		return strings.HasSuffix(titles(t, s), "Later") && must(s.Look("me", "acme")).Problem == ""
	})
	// An older server.
	s.News("me", nil, nil)
	if !must(s.Look("me", "acme")).Old {
		t.Error("the server has no wikis")
	}
}

func TestSave(t *testing.T) {
	f, s, cfg := setup(t)
	ctx := t.Context()
	id := must(s.Add(ctx, "me", "acme", "", "Deploy"))
	o := must(s.Page("me", "acme", id))
	draft := wiki.Draft{Page: id, Tag: o.Tag, Base: o.Page.Revision, Title: "Deploy", Body: "mine"}
	if err := s.KeepDraft("me", "acme", draft); err != nil {
		t.Fatal(err)
	}
	// The app is killed, and starts again.
	s.Close()
	s = New(cfg)
	defer s.Close()
	if o = must(s.Page("me", "acme", id)); o.Draft == nil || o.Draft.Body != "mine" || !must(s.Look("me", "acme")).Pages[0].Draft {
		t.Fatal("the draft is gone")
	}
	f.set(api.WikiPage{ID: id, Title: "Deploy", Body: "theirs", Revision: 2})
	save := func(tag string, base int64) Saved {
		return must(s.Save(ctx, "me", "acme", id, api.SaveWikiPage{Tag: tag, Base: base, Title: "Deploy", Body: "mine"}))
	}
	got := save(o.Tag, 1)
	if got.Newer == nil || got.Newer.Page.Body != "theirs" || got.Newer.Page.Revision != 2 || got.Newer.Draft == nil {
		t.Fatal(got)
	}
	if got = save(got.Newer.Tag, 2); got.Newer != nil || got.Revision != 3 {
		t.Error(got)
	}
	if o = must(s.Page("me", "acme", id)); o.Page.Body != "mine" || o.Draft != nil {
		t.Error(o)
	}
	// After a restore, the same number is another revision.
	f.mu.Lock()
	f.tag = "two"
	f.mu.Unlock()
	if got = save(o.Tag, 3); got.Newer == nil || got.Newer.Tag != "two" {
		t.Error("replaced something without a look:", got)
	}
	f.set(api.WikiPage{ID: id, Deleted: true})
	if _, err := s.Save(ctx, "me", "acme", id, api.SaveWikiPage{Tag: "two", Base: 3, Title: "x"}); code(err) != api.CodeNotFound {
		t.Error(err)
	}
	if _, err := s.Page("me", "acme", id); err != errPage {
		t.Error(err)
	}
}

func TestRestoredServer(t *testing.T) {
	f, s, cfg := setup(t)
	ctx := t.Context()
	old, same := rand.Text(), rand.Text()
	f.set(api.WikiPage{ID: old, Title: "Old", Body: "before", Revision: 1})
	f.set(api.WikiPage{ID: same, Title: "Same"})
	backup := map[string]api.WikiPage{old: f.pages[old], same: f.pages[same]}
	f.set(api.WikiPage{ID: old, Title: "Old", Body: "after", Revision: 2})
	f.set(api.WikiPage{ID: rand.Text(), Title: "Lost"})
	f.news(s)
	until(t, "all", func() bool { return titles(t, s) == "Lost Old Same" || strings.Count(titles(t, s), " ") == 2 })
	f.mu.Lock()
	f.tag, f.pages, f.change = "two", backup, 2
	f.mu.Unlock()
	f.news(s)
	until(t, "the restored wiki", func() bool { return strings.Count(titles(t, s), " ") == 1 })
	until(t, "what is newer", func() bool { return must(s.Look("me", "acme")).Older == 2 })
	s.Close()
	s = New(cfg)
	defer s.Close()
	if v := must(s.Look("me", "acme")); v.Older != 2 {
		t.Error("forgotten after a restart:", v.Older)
	}
	out := must(s.Export(ctx, "me", "acme", "Old pages", t.TempDir(), true))
	if b, err := os.ReadFile(filepath.Join(out.Folder, "Old.md")); err != nil || string(b) != "after" || out.Pages != 2 {
		t.Error(string(b), err, out)
	}
	if err := s.DropOlder("me", "acme"); err != nil || must(s.Look("me", "acme")).Older != 0 {
		t.Error(err)
	}
}

func TestForget(t *testing.T) {
	f, s, cfg := setup(t)
	id := must(s.Add(t.Context(), "me", "acme", "", "Secret"))
	if err := s.KeepDraft("me", "acme", wiki.Draft{Page: id, Body: "secret"}); err != nil {
		t.Fatal(err)
	}
	files := func() (n int) {
		_ = filepath.WalkDir(string(cfg.Store.(wikifiles.Store)), func(_ string, d os.DirEntry, _ error) error {
			if d != nil && !d.IsDir() {
				n++
			}
			return nil
		})
		return n
	}
	if err := s.Rename("me", "again"); err != nil {
		t.Fatal(err)
	}
	if err := s.Rename("again", "me"); err != nil || must(s.Page("me", "acme", id)).Draft == nil {
		t.Error("a new sign-in has lost a draft", err)
	}
	if err := s.Keep("me", "acme"); err != nil || files() != 3 {
		t.Error(err, files())
	}
	// Somebody was removed while this computer was getting pages.
	w := s.wiki(wiki.Place{Account: "me", Org: "acme"})
	if err := s.Keep("me"); err != nil || files() != 0 {
		t.Error("something is left:", err, files())
	}
	f.set(api.WikiPage{ID: rand.Text(), Title: "More"})
	if err := s.pull(t.Context(), w); err != errGone || files() != 0 {
		t.Error("it came back:", err, files())
	}
	if got := titles(t, s); got != "" {
		t.Error(got)
	}
}

func TestLocked(t *testing.T) {
	_, s, _ := setup(t)
	id := must(s.Add(t.Context(), "me", "acme", "", "Page"))
	locked := errors.New("locked")
	s.cfg.Refuse = func() error { return locked }
	ctx := t.Context()
	_, a := s.Look("me", "acme")
	_, b := s.Page("me", "acme", id)
	_, c := s.Search("me", "acme", "page")
	_, d := s.Add(ctx, "me", "acme", "", "x")
	_, e := s.Trash(ctx, "me", "acme")
	_, g := s.Revisions(ctx, "me", "acme", id, 0)
	_, h := s.Revision(ctx, "me", "acme", id, 1)
	_, i := s.Export(ctx, "me", "acme", "x", t.TempDir(), false)
	_, j := s.LookAtFolder("me", "acme", "", t.TempDir())
	for n, err := range []error{a, b, c, d, e, g, h, i, j, s.WipeRevision(ctx, "me", "acme", id, 1), s.Import(ctx, "x", nil), s.DropDraft("me", "acme", id), s.DropOlder("me", "acme"), s.Move(ctx, "me", "acme", id, api.MoveWikiPage{})} {
		if err != locked {
			t.Error(n, err)
		}
	}
	if err := s.KeepDraft("me", "acme", wiki.Draft{Page: id, Body: "last words"}); err != nil {
		t.Error(err)
	}
}

// A server that somebody has broken into cannot write where it likes, or make the app ask for ever.
func TestBadServer(t *testing.T) {
	for name, answer := range map[string]api.WikiChanges{
		"a path":        {Tag: "x", Pages: []api.WikiPage{{ID: "../../../../../../etc/x", Change: 1}}},
		"no end":        {Tag: "x", More: true},
		"the same":      {Tag: "x", Pages: []api.WikiPage{{ID: rand.Text(), Change: 1}, {ID: rand.Text(), Change: 1}}},
		"without a tag": {Pages: []api.WikiPage{{ID: rand.Text(), Change: 1}}},
	} {
		_, s, _ := setup(t)
		s.cfg.Call = func(_ context.Context, _, _, _ string, _, out any) error {
			*out.(*api.WikiChanges) = answer
			return nil
		}
		if err := s.pull(t.Context(), s.wiki(wiki.Place{Account: "me", Org: "acme"})); err != errOrder {
			t.Error(name, err)
		}
	}
}

func TestExportImport(t *testing.T) {
	f, s, _ := setup(t)
	f.few = 100
	ctx := t.Context()
	parent := must(s.Add(ctx, "me", "acme", "", "Top"))
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	for i := range 250 {
		if err := os.WriteFile(filepath.Join(dir, "docs", fmt.Sprintf("%03d.md", i)), []byte("[next]("+fmt.Sprintf("%03d.md", (i+1)%250)+")"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	v := must(s.LookAtFolder("me", "acme", parent, dir))
	if v.Pages != 251 || !slices.Equal(v.Titles, []string{"docs"}) || len(v.Skipped) != 0 {
		t.Fatal(v)
	}
	// The connection breaks once. Going on makes nothing twice.
	f.mu.Lock()
	f.added, f.batches, f.failAt = 0, 0, 2
	f.mu.Unlock()
	var last int
	told := func(done, all int) { last = done }
	if err := s.Import(ctx, v.ID, told); err == nil || last != 100 {
		t.Error(err, last)
	}
	if err := s.Import(ctx, v.ID, told); err != nil || last != 251 || f.added != 251 {
		t.Error(err, last, f.added)
	}
	if err := s.Import(ctx, v.ID, told); err == nil {
		t.Error("imported twice")
	}
	out := must(s.Export(ctx, "me", "acme", "Acme", t.TempDir(), false))
	if b, err := os.ReadFile(filepath.Join(out.Folder, "Top", "docs", "007.md")); err != nil || string(b) != "[next](008.md)" || out.Pages != 252 {
		t.Error(string(b), err, out.Pages)
	}
	if len(f.log) != 2 || f.log[0] != (api.WikiEvent{Event: api.WikiImport, Pages: 251}) || f.log[1].Event != api.WikiExport {
		t.Error(f.log)
	}
}
