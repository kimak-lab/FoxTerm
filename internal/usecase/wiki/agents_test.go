package wiki

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"foxterm/internal/domain/wiki"
	"foxterm/protocol/api"
)

// office is a wiki with one page, and an agent that works for its organization.
type office struct {
	t *testing.T
	*server
	s      *Service
	page   string
	agent  wiki.Agent
	refuse atomic.Pointer[error] // for agents
	locked atomic.Bool

	mu   sync.Mutex
	told []bool // see Config.OnQuestion
}

func newOffice(t *testing.T) *office {
	f, _, cfg := setup(t)
	o := &office{t: t, server: f, page: rand.Text(), agent: wiki.Agent{Name: "claude", Project: "shop", Session: "shop/main", Key: "1", Process: "p1"}}
	cfg.Home = func(project string) (Home, error) {
		if project != "shop" {
			return Home{}, errors.New("no such project")
		}
		return Home{wiki.Place{Account: "me", Org: "acme"}, "Acme"}, nil
	}
	cfg.Agents = func(wiki.Place) error {
		if e := o.refuse.Load(); e != nil {
			return *e
		}
		return nil
	}
	cfg.Refuse = func() error {
		if o.locked.Load() {
			return errors.New("locked")
		}
		return nil
	}
	cfg.OnQuestion = func(_ string, waiting bool) { o.mu.Lock(); o.told = append(o.told, waiting); o.mu.Unlock() }
	cfg.AskWait = 5 * time.Second
	o.s = New(cfg)
	t.Cleanup(o.s.Close)
	f.set(api.WikiPage{ID: o.page, Title: "Deploy", Body: "one\ntwo", Revision: 7})
	o.catchUp()
	return o
}

func (o *office) catchUp() {
	o.news(o.s)
	want := o.version()
	until(o.t, "the copy", func() bool {
		w := o.s.wiki(wiki.Place{Account: "me", Org: "acme"})
		w.mu.Lock()
		defer w.mu.Unlock()
		return w.loaded && w.versionLocked() == want
	})
}

func (o *office) text(id string) string {
	o.server.mu.Lock()
	defer o.server.mu.Unlock()
	return o.pages[id].Body
}

type result struct {
	wiki.Outcome
	err error
}

// write proposes something in the background, and returns the question once it is there.
func (o *office) write(p wiki.Proposal) (Question, chan result) {
	o.t.Helper()
	out := make(chan result, 1)
	go func() {
		r, err := o.s.Write(context.Background(), o.agent, p)
		out <- result{r, err}
	}()
	var list []Question
	until(o.t, "the question", func() bool { list = must(o.s.Questions()); return len(list) == 1 })
	return list[0], out
}

func change(page string, revision int64, body string) wiki.Proposal {
	return wiki.Proposal{Page: page, Revision: revision, Body: &body}
}

func TestNothingIsSavedBeforeTheUserAgrees(t *testing.T) {
	o := newOffice(t)
	q, out := o.write(wiki.Proposal{Page: o.page, Revision: 7, Edits: []wiki.Edit{{Old: "two", New: "2"}}})
	if q.Organization != "Acme" || q.Session != "shop/main" || q.Agent != "claude" || q.Title != "Deploy" || q.New {
		t.Errorf("%+v", q)
	}
	if a := must(o.s.Question(q.ID)); a.Before != "one\ntwo" || a.After != "one\n2" {
		t.Errorf("%+v", a)
	}
	if got := o.text(o.page); got != "one\ntwo" {
		t.Fatal("it was saved without the user:", got)
	}
	// The user writes something themselves meanwhile, and that stays.
	if err := o.s.KeepDraft("me", "acme", wiki.Draft{Page: o.page, Body: "mine"}); err != nil {
		t.Fatal(err)
	}
	if err := o.s.Answer(t.Context(), q.ID, true); err != nil {
		t.Fatal(err)
	}
	if r := <-out; r.err != nil || !r.Saved || r.Page != o.page || r.Revision != 8 || r.Organization != "Acme" {
		t.Errorf("%+v", r)
	}
	if got := o.text(o.page); got != "one\n2" {
		t.Error(got)
	}
	if p := must(o.s.Page("me", "acme", o.page)); p.Draft == nil || p.Draft.Body != "mine" {
		t.Error("the draft of the user is gone")
	}
	if o.agents[o.page] != "claude" {
		t.Errorf("the server was told %q", o.agents[o.page])
	}
	if err := o.s.Answer(t.Context(), q.ID, true); err != errAnswered {
		t.Error(err)
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.told) != 2 || !o.told[0] || o.told[1] {
		t.Error(o.told)
	}
}

func TestDeclined(t *testing.T) {
	o := newOffice(t)
	q, out := o.write(change(o.page, 7, "three"))
	if err := o.s.Answer(t.Context(), q.ID, false); err != nil {
		t.Fatal(err)
	}
	if r := <-out; r.err != nil || r.Saved || !r.Declined {
		t.Errorf("%+v", r)
	}
	if got := o.text(o.page); got != "one\ntwo" {
		t.Error(got)
	}
}

func TestNewPageOfAnAgent(t *testing.T) {
	o := newOffice(t)
	body := "How to go back"
	q, out := o.write(wiki.Proposal{Title: "  Rollback ", Parent: o.page, Body: &body})
	if !q.New || q.Title != "Rollback" || strings.Join(q.Above, "/") != "Deploy" {
		t.Errorf("%+v", q)
	}
	// The connection breaks, so the question stays, and trying again does not make two pages.
	o.server.mu.Lock()
	o.failAt = o.batches + 1
	o.server.mu.Unlock()
	if err := o.s.Answer(t.Context(), q.ID, true); err == nil || len(must(o.s.Questions())) != 1 {
		t.Fatal(err)
	}
	if err := o.s.Answer(t.Context(), q.ID, true); err != nil {
		t.Fatal(err)
	}
	r := <-out
	if r.err != nil || !r.Saved || r.Revision != 1 || o.text(r.Page) != body {
		t.Errorf("%+v", r)
	}
	if got := titles(t, o.s); got != "Deploy Rollback" {
		t.Error(got)
	}
}

// The agent hears later what the user has decided, and asks only once.
func TestStillWaiting(t *testing.T) {
	o := newOffice(t)
	o.s.cfg.AskWait = 20 * time.Millisecond
	p := change(o.page, 7, "three")
	for range 2 {
		if r, err := o.s.Write(t.Context(), o.agent, p); err != nil || r.Saved || r.Declined {
			t.Fatalf("%+v %v", r, err)
		}
	}
	list := must(o.s.Questions())
	if len(list) != 1 {
		t.Fatalf("%+v", list)
	}
	if _, err := o.s.Write(t.Context(), o.agent, change(o.page, 7, "four")); err != errOther {
		t.Error("a second question of the same session:", err)
	}
	other := o.agent
	other.Key = "2"
	if _, err := o.s.Write(t.Context(), other, change(o.page, 7, "five")); err != nil {
		t.Error("another session:", err)
	}
	if err := o.s.Answer(t.Context(), list[0].ID, true); err != nil {
		t.Fatal(err)
	}
	if r, err := o.s.Write(t.Context(), o.agent, p); err != nil || !r.Saved || r.Revision != 8 {
		t.Errorf("%+v %v", r, err)
	}
	// Only once: from here on, it is a new proposal, for a revision that is not the newest one.
	if _, err := o.s.Write(t.Context(), o.agent, p); err != errRevision {
		t.Error(err)
	}
}

func TestChangedWhileTheUserLooks(t *testing.T) {
	o := newOffice(t)
	q, out := o.write(change(o.page, 7, "three"))
	o.set(api.WikiPage{ID: o.page, Title: "Deploy", Body: "of somebody else", Revision: 8})
	if err := o.s.Answer(t.Context(), q.ID, true); err != errChanged {
		t.Error(err)
	}
	if r := <-out; r.err != errRevision {
		t.Errorf("%+v", r)
	}
	if got := o.text(o.page); got != "of somebody else" {
		t.Error(got)
	}
	if len(must(o.s.Questions())) != 0 {
		t.Error("the question is still there")
	}
}

func TestQuestionsEnd(t *testing.T) {
	policy := errors.New("not for agents")
	for name, c := range map[string]struct {
		end  func(*office, Question)
		want error
	}{
		"the agent is closed": {func(o *office, _ Question) { o.s.Leave("p1") }, nil},
		"out of the organization": {func(o *office, _ Question) {
			if err := o.s.Keep("me"); err != nil {
				o.t.Error(err)
			}
		}, errGone},
		"the policy": {func(o *office, q Question) {
			o.refuse.Store(&policy)
			if err := o.s.Answer(o.t.Context(), q.ID, true); err != policy {
				o.t.Error(err)
			}
		}, policy},
	} {
		t.Run(name, func(t *testing.T) {
			o := newOffice(t)
			q, out := o.write(change(o.page, 7, "three"))
			c.end(o, q)
			if r := <-out; r.err == nil || c.want != nil && r.err != c.want {
				t.Errorf("%+v", r)
			}
			if len(must(o.s.Questions())) != 0 || o.text(o.page) != "one\ntwo" {
				t.Error("it did not end")
			}
			if _, err := o.s.Question(q.ID); err != errAnswered {
				t.Error(err)
			}
		})
	}
}

// An agent that somebody has interrupted can go on later.
func TestInterrupted(t *testing.T) {
	o := newOffice(t)
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(30*time.Millisecond, cancel)
	if _, err := o.s.Write(ctx, o.agent, change(o.page, 7, "three")); err != context.Canceled {
		t.Error(err)
	}
	if len(must(o.s.Questions())) != 1 {
		t.Error("the question is gone")
	}
}

func TestBadProposals(t *testing.T) {
	o := newOffice(t)
	text, same, control, long := "x", "one\ntwo", "a\x00b", strings.Repeat("x", api.MaxWikiBody+1)
	for name, p := range map[string]wiki.Proposal{
		"nothing": {}, "a new page without a title": {Body: &text}, "a new page without a body": {Title: "x"}, "a revision of a new page": {Title: "x", Body: &text, Revision: 1},
		"below nothing": {Title: "x", Body: &text, Parent: "nope"}, "a page that is not there": change("nope", 1, "x"),
		"another revision": change(o.page, 6, "x"), "no revision": change(o.page, 0, "x"), "no change": {Page: o.page, Revision: 7}, "the same": {Page: o.page, Revision: 7, Body: &same},
		"another title": {Page: o.page, Revision: 7, Title: "x", Body: &text}, "both": {Page: o.page, Revision: 7, Body: &text, Edits: []wiki.Edit{{Old: "one", New: "1"}}},
		"no text": {Page: o.page, Revision: 7, Body: &control}, "too long": {Page: o.page, Revision: 7, Body: &long}, "an edit that does not fit": {Page: o.page, Revision: 7, Edits: []wiki.Edit{{Old: "three", New: "3"}}},
	} {
		if r, err := o.s.Write(t.Context(), o.agent, p); err == nil {
			t.Errorf("%s: %+v", name, r)
		}
	}
	o.s.News("me", nil, errors.New("no answer"))
	if _, err := o.s.Write(t.Context(), o.agent, change(o.page, 7, "x")); err != errNoServer {
		t.Error("without the server:", err)
	}
	if len(must(o.s.Questions())) != 0 {
		t.Error("the user is asked about it")
	}
}

func TestAgentReads(t *testing.T) {
	o := newOffice(t)
	below := rand.Text()
	o.set(api.WikiPage{ID: below, Parent: o.page, Title: "Rollback", Body: strings.Repeat("a line\n", 10_000), Revision: 2, Editor: "Rani", Agent: "codex"})
	o.catchUp()
	if f := must(o.s.Find(o.agent, "", "")); f.Organization != "Acme" || f.All != 2 || len(f.Lines) != 2 || f.Lines[1].Depth != 1 || f.Hits != nil {
		t.Errorf("%+v", f)
	}
	if f := must(o.s.Find(o.agent, "LINE", "")); len(f.Hits) != 1 || f.Hits[0].ID != below || f.More {
		t.Errorf("%+v", f)
	}
	if f := must(o.s.Find(o.agent, "deploy", o.page)); len(f.Hits) != 0 {
		t.Errorf("%+v", f)
	}
	if _, err := o.s.Find(o.agent, "", "nope"); err != errNoPage {
		t.Error(err)
	}
	var all string
	for from, n := 0, 0; n < 5; n++ {
		p := must(o.s.Read(o.agent, below, from))
		if all += p.Text; p.Title != "Rollback" || p.Above[0] != "Deploy" || p.Revision != 2 || p.Size != 70_000 {
			t.Errorf("%+v", p)
		}
		if from = p.Next; from == 0 {
			break
		}
	}
	if len(all) != 70_000 {
		t.Error(len(all))
	}
	for _, from := range []int{-1, 70_001} {
		if _, err := o.s.Read(o.agent, below, from); err == nil {
			t.Error(from)
		}
	}

	// Nothing else reaches it.
	try := func(what string, a wiki.Agent) {
		t.Helper()
		_, err1 := o.s.Find(a, "", "")
		_, err2 := o.s.Read(a, o.page, 0)
		_, err3 := o.s.Write(t.Context(), a, change(o.page, 7, "x"))
		if err1 == nil || err2 == nil || err3 == nil {
			t.Error(what, err1, err2, err3)
		}
	}
	other := o.agent
	other.Project = "another"
	try("another project", other)
	o.locked.Store(true)
	try("locked", o.agent)
	if _, err := o.s.Questions(); err == nil {
		t.Error("the questions while locked")
	}
	o.locked.Store(false)
	policy := errors.New("not for agents")
	o.refuse.Store(&policy)
	try("the policy", o.agent)
}
