package board

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"foxterm/internal/domain/board"
	"foxterm/internal/domain/org"
	"foxterm/internal/infra/boardfiles"
	"foxterm/protocol/api"
)

// server has the boards of one organization, and does what the real one does with them as far as the app can tell.
type server struct {
	mu       sync.Mutex
	tag      string
	change   int64
	boards   map[string]api.Board
	issues   map[string]api.Issue
	comments map[string]api.Comment
	images   map[string]api.Image
	data     map[string][]byte
	down     error
	// lost is how many requests are still done without an answer.
	lost  int
	calls []string
	part  int // how many changes there are in one answer
}

var errCut error = &org.Unreachable{Err: errors.New("Cannot reach https://x: timeout: no recent network activity")}

func newServer() *server {
	return &server{tag: "one", boards: map[string]api.Board{}, issues: map[string]api.Issue{}, comments: map[string]api.Comment{}, images: map[string]api.Image{}, data: map[string][]byte{}, part: 3}
}

func (s *server) next() int64 { s.change++; return s.change }

func (s *server) versions() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return map[string]string{"org": s.tag + "." + strconv.FormatInt(s.change, 10)}
}

func as[T any](in any) (out T) {
	b, _ := json.Marshal(in)
	_ = json.Unmarshal(b, &out)
	return out
}

func (s *server) call(ctx context.Context, account, method, path string, in, out any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, _ := url.Parse(path)
	parts := strings.Split(strings.TrimPrefix(u.Path, "/v1/organizations/org/"), "/")
	s.calls = append(s.calls, method+" "+parts[0]+" "+parts[len(parts)-1])
	if s.down != nil {
		return s.down
	}
	answer, err := s.answer(method, parts, u.Query(), in)
	if err != nil {
		return err
	}
	if s.lost > 0 && method != "GET" {
		s.lost--
		return errCut
	}
	if out != nil {
		b, _ := json.Marshal(answer)
		return json.Unmarshal(b, out)
	}
	return nil
}

func (s *server) answer(method string, parts []string, query url.Values, in any) (any, error) {
	stale := &api.Error{Code: api.CodeStale, Message: "Budi has changed this first."}
	missing := &api.Error{Code: api.CodeNotFound, Message: "no"}
	use := func(text, issue, comment string) {
		for _, id := range api.ImagesIn(text) {
			if p, ok := s.images[id]; ok && p.Issue == "" {
				p.Issue, p.Comment, p.Change = issue, comment, s.next()
				s.images[id] = p
			}
		}
	}
	id := ""
	if len(parts) > 1 {
		id = parts[1]
	}
	switch method + " " + parts[0] + " " + fmt.Sprint(len(parts)) + " " + parts[len(parts)-1] {
	case "GET boards 1 boards":
		after, _ := strconv.ParseInt(query.Get(api.ParamAfter), 10, 64)
		type one struct {
			change int64
			put    func(*api.BoardChanges)
		}
		var all []one
		for _, b := range s.boards {
			all = append(all, one{b.Change, func(c *api.BoardChanges) { c.Boards = append(c.Boards, b) }})
		}
		for _, b := range s.issues {
			if b.Deleted {
				b = api.Issue{ID: b.ID, Change: b.Change, Deleted: true}
			}
			all = append(all, one{b.Change, func(c *api.BoardChanges) { c.Issues = append(c.Issues, b) }})
		}
		for _, b := range s.comments {
			all = append(all, one{b.Change, func(c *api.BoardChanges) { c.Comments = append(c.Comments, b) }})
		}
		for _, b := range s.images {
			if b.Issue != "" {
				all = append(all, one{b.Change, func(c *api.BoardChanges) { c.Images = append(c.Images, b) }})
			}
		}
		slices.SortFunc(all, func(a, b one) int { return cmp.Compare(a.change, b.change) })
		all = slices.DeleteFunc(all, func(o one) bool { return o.change <= after })
		out := api.BoardChanges{Tag: s.tag, Last: s.change}
		for n, o := range all {
			if n == s.part {
				out.More, out.Last = true, all[n-1].change
				break
			}
			o.put(&out)
		}
		return out, nil
	case "POST boards 1 boards":
		b := in.(api.NewBoard)
		s.boards[b.ID] = api.Board{ID: b.ID, Key: b.Key, Name: b.Name, Columns: b.Columns, Change: s.next()}
	case "POST boards 3 images":
		p := in.(api.NewImage)
		kind, w, h, ok := api.CheckImage(p.Data)
		if !ok {
			return nil, &api.Error{Code: api.CodeInvalid, Message: "no image"}
		}
		if _, ok := s.images[p.ID]; !ok {
			s.images[p.ID], s.data[p.ID] = api.Image{ID: p.ID, Name: p.Name, Type: kind, Width: w, Height: h}, p.Data
		}
	case "POST boards 3 issues":
		n := in.(api.NewIssue)
		if _, ok := s.issues[n.ID]; !ok {
			s.issues[n.ID] = api.Issue{ID: n.ID, Board: id, Number: int64(len(s.issues) + 1), Kind: n.Kind, Title: n.Title, Body: n.Body, Column: n.Column, Priority: cmp.Or(n.Priority, "medium"), Place: float64(len(s.issues)), Revision: 1, Change: s.next()}
			use(n.Body, n.ID, "")
		}
		return api.IssueAdded{Number: s.issues[n.ID].Number}, nil
	case "PATCH issues 2 " + id:
		c, i := in.(api.ChangeIssue), s.issues[id]
		if i.ID == "" || i.Deleted {
			return nil, missing
		}
		for _, p := range c.Parts {
			at := map[string]*string{api.PartColumn: &i.Column, api.PartPriority: &i.Priority}[p.Part]
			if *at != p.Old && *at != p.New {
				return nil, stale
			}
			*at = p.New
		}
		if c.Text != nil {
			if c.Text.Base != i.Revision || c.Tag != s.tag {
				return nil, stale
			}
			i.Title, i.Body, i.Revision = c.Text.Title, c.Text.Body, i.Revision+1
			use(i.Body, id, "")
		}
		i.Change = s.next()
		s.issues[id] = i
		return api.IssueSaved{Revision: i.Revision}, nil
	case "DELETE issues 2 " + id:
		i := s.issues[id]
		i.Deleted, i.Change = true, s.next()
		s.issues[id] = i
	case "POST issues 3 comments":
		if i := s.issues[id]; i.ID == "" || i.Deleted {
			return nil, missing
		}
		n := in.(api.NewComment)
		if _, ok := s.comments[n.ID]; !ok {
			s.comments[n.ID] = api.Comment{ID: n.ID, Issue: id, Body: n.Body, Author: "Rani", Time: time.Unix(s.next(), 0), Change: s.change}
			use(n.Body, id, n.ID)
		}
	case "PUT issues 4 " + parts[len(parts)-1]:
		p := s.comments[parts[3]]
		p.Body, p.Change = in.(api.SaveComment).Body, s.next()
		s.comments[p.ID] = p
	case "DELETE issues 4 " + parts[len(parts)-1]:
		s.comments[parts[3]] = api.Comment{ID: parts[3], Issue: id, Time: s.comments[parts[3]].Time, Change: s.next(), Gone: true}
		for k, p := range s.images {
			if p.Comment == parts[3] {
				s.images[k] = api.Image{ID: k, Issue: id, Change: s.next(), Gone: true}
				delete(s.data, k)
			}
		}
	case "GET images 2 " + id:
		if s.data[id] == nil {
			return nil, missing
		}
		return api.ImageData{Type: "image/png", Data: s.data[id]}, nil
	case "POST boards 2 log":
	default:
		return nil, fmt.Errorf("the test does not know %s %v", method, parts)
	}
	return nil, nil
}

func setup(t *testing.T) (*server, *Service, Config) {
	old := retryAfter
	retryAfter = []time.Duration{10 * time.Millisecond}
	t.Cleanup(func() { retryAfter = old })
	s := newServer()
	cfg := Config{Store: boardfiles.New(t.TempDir()), Folders: boardfiles.Folders{}, Call: s.call, Refuse: func() error { return nil }, NewID: rand.Text}
	b := New(cfg)
	t.Cleanup(b.Close)
	return s, b, cfg
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func ok(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 300 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("never:", what)
}

func titles(b *Service) string {
	var out []string
	for _, c := range must(b.Look("acc", "org", "")).Cards {
		out = append(out, c.Title)
	}
	return strings.Join(out, " ")
}

// shop makes a board, and returns it with its first two columns.
func shop(t *testing.T, b *Service) (id, todo, done string) {
	t.Helper()
	id = must(b.AddBoard(t.Context(), "acc", "org", api.NewBoard{Key: "SHOP", Name: "Shop", Columns: []api.BoardColumn{{Name: "To do", Kind: api.ColumnTodo}, {Name: "Done", Kind: api.ColumnDone}}}))
	k := must(b.Look("acc", "org", "")).Boards[0].Columns
	return id, k[0].ID, k[1].ID
}

func draw(t *testing.T, w int) []byte {
	t.Helper()
	var b bytes.Buffer
	ok(t, png.Encode(&b, image.NewGray(image.Rect(0, 0, w, 5))))
	return b.Bytes()
}

func TestFollows(t *testing.T) {
	s, rani, cfg := setup(t)
	id, todo, _ := shop(t, rani)
	for _, n := range []string{"A", "B", "C", "D"} {
		must(rani.AddIssue(t.Context(), "acc", "org", id, api.NewIssue{Kind: api.Task, Title: n, Column: todo}))
	}
	other := cfg
	other.Store = boardfiles.New(t.TempDir())
	budi := New(other)
	defer budi.Close()
	if v := must(budi.Look("acc", "org", "")); v.Ready || len(v.Boards) != 0 {
		t.Error(v)
	}
	budi.News("acc", s.versions(), nil)
	until(t, "the other computer has it", func() bool { return titles(budi) == "A B C D" })
	if v := must(budi.Look("acc", "org", "")); !v.Ready || v.Board != id || v.Old || v.Silent {
		t.Error(v)
	}

	// Without the server, also after a start, everything is there and can be found.
	s.mu.Lock()
	s.down = errCut
	s.mu.Unlock()
	budi.Close()
	budi = New(other)
	defer budi.Close()
	budi.News("acc", nil, errCut)
	if v := must(budi.Look("acc", "org", "")); titles(budi) != "A B C D" || !v.Silent || !v.Ready {
		t.Error(titles(budi), v)
	}
	if got := must(budi.Search("acc", "org", id, "shop-3")); len(got) != 1 || got[0].Title != "C" {
		t.Error(got)
	}
	if err := budi.Delete(t.Context(), "acc", "org", must(budi.Search("acc", "org", id, "a"))[0].ID); !errors.Is(err, errDown) || titles(budi) != "A B C D" {
		t.Error(err)
	}
	s.mu.Lock()
	s.down = nil
	s.mu.Unlock()

	// An older server has no boards.
	budi.News("acc", nil, nil)
	if v := must(budi.Look("acc", "org", "")); !v.Old || v.Silent {
		t.Error(v)
	}

	// Somebody who was removed has nothing left.
	ok(t, budi.Keep("acc"))
	if v := must(budi.Look("acc", "org", "")); v.Ready || len(v.Boards) != 0 {
		t.Error(v)
	}
}

// Two people change the same. Nobody loses anything without hearing about it.
func TestConflicts(t *testing.T) {
	s, b, _ := setup(t)
	ctx := t.Context()
	id, todo, done := shop(t, b)
	a := must(b.AddIssue(ctx, "acc", "org", id, api.NewIssue{Kind: api.Task, Title: "A", Column: todo, Body: "one"}))
	o := must(b.Open("acc", "org", a))
	// Budi was faster, and this computer has not heard of it.
	s.mu.Lock()
	i := s.issues[a]
	i.Body, i.Revision, i.Column, i.Change = "of Budi", 2, done, s.next()
	s.issues[a] = i
	s.mu.Unlock()
	ok(t, b.KeepDraft("acc", "org", board.Draft{Kind: board.DraftText, On: a, Tag: o.Tag, Base: 1, Title: "A", Body: "mine"}))
	saved := must(b.SaveText(ctx, "acc", "org", a, o.Tag, api.IssueText{Base: 1, Title: "A", Body: "mine"}))
	if saved.Newer == nil || saved.Newer.Issue.Body != "of Budi" || len(saved.Newer.Drafts) != 1 || saved.Newer.Drafts[0].Body != "mine" {
		t.Fatalf("%+v", saved)
	}
	if got := must(b.SaveText(ctx, "acc", "org", a, o.Tag, api.IssueText{Base: 2, Title: "A", Body: "both"})); got.Revision != 3 || len(must(b.Open("acc", "org", a)).Drafts) != 0 {
		t.Error(got)
	}
	err := b.Change(ctx, "acc", "org", a, []api.IssuePart{{Part: api.PartColumn, Old: todo, New: "x"}}, nil, nil)
	if code(err) != api.CodeStale || must(b.Look("acc", "org", "")).Cards[0].Column != done {
		t.Error(err)
	}
}

// Nothing that the user writes is there twice, or not at all, if an answer is lost.
func TestLostAnswers(t *testing.T) {
	s, b, _ := setup(t)
	ctx := t.Context()
	id, todo, done := shop(t, b)
	lose := func(n int) { s.mu.Lock(); s.lost = n; s.mu.Unlock() }
	lose(1)
	n := api.NewIssue{Kind: api.Task, Title: "A", Column: todo}
	if _, err := b.AddIssue(ctx, "acc", "org", id, n); !errors.Is(err, errDown) {
		t.Fatal(err)
	}
	if d := must(b.Look("acc", "org", "")).Draft; d == nil || d.Issue.Title != "A" {
		t.Fatal(d)
	}
	// The user writes a bit more, and sends it again.
	n.Title, n.Body, n.Column = "A2", "more", done
	ok(t, b.KeepDraft("acc", "org", board.Draft{Kind: board.DraftIssue, On: id, Issue: &n}))
	a := must(b.AddIssue(ctx, "acc", "org", id, n))
	if i := must(b.Open("acc", "org", a)).Issue; len(s.issues) != 1 || i.Title != "A2" || i.Body != "more" || i.Column != done || must(b.Look("acc", "org", "")).Draft != nil {
		t.Errorf("%d %+v", len(s.issues), i)
	}

	lose(1)
	if err := b.AddComment(ctx, "acc", "org", a, "Hello"); !errors.Is(err, errDown) {
		t.Fatal(err)
	}
	if o := must(b.Open("acc", "org", a)); len(o.Drafts) != 1 || o.Drafts[0].Body != "Hello" || !must(b.Look("acc", "org", "")).Cards[0].Draft {
		t.Error(o)
	}
	ok(t, b.AddComment(ctx, "acc", "org", a, "Hello again"))
	o := must(b.Open("acc", "org", a))
	if len(o.Comments) != 1 || o.Comments[0].Body != "Hello again" || len(o.Drafts) != 0 {
		t.Errorf("%+v", o)
	}
	// The next one is another one, also with the same words.
	ok(t, b.AddComment(ctx, "acc", "org", a, "Hello again"))
	if o := must(b.Open("acc", "org", a)); len(o.Comments) != 2 {
		t.Error(o.Comments)
	}
	ok(t, b.SaveComment(ctx, "acc", "org", o.Comments[0].ID, "Changed"))
	ok(t, b.DeleteComment(ctx, "acc", "org", must(b.Open("acc", "org", a)).Comments[1].ID))
	if o := must(b.Open("acc", "org", a)); o.Comments[0].Body != "Changed" || !o.Comments[1].Gone {
		t.Error(o.Comments)
	}
	for _, body := range []string{"", "  \n", strings.Repeat("x", api.MaxComment+1)} {
		if b.AddComment(ctx, "acc", "org", a, body) == nil {
			t.Error("it sent", len(body))
		}
	}
}

func TestImages(t *testing.T) {
	s, b, cfg := setup(t)
	ctx := t.Context()
	id, todo, _ := shop(t, b)
	a := must(b.AddIssue(ctx, "acc", "org", id, api.NewIssue{Kind: api.Task, Title: "A", Column: todo}))
	shot := must(b.Prepare("acc", "org", draw(t, 20)))
	if _, err := b.Prepare("acc", "org", []byte("<svg/>")); err == nil {
		t.Error("an SVG")
	}
	if x := must(b.Image(ctx, "acc", "org", shot)); !strings.HasPrefix(x, "data:image/png;base64,") {
		t.Error(x)
	}
	body := "See ![the [cart](image:" + shot + ") ![cart page](image:" + shot + ")"
	s.mu.Lock()
	s.down = errCut
	s.mu.Unlock()
	if err := b.AddComment(ctx, "acc", "org", a, body); !errors.Is(err, errDown) {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.down = nil
	s.mu.Unlock()
	ok(t, b.AddComment(ctx, "acc", "org", a, body))
	o := must(b.Open("acc", "org", a))
	if len(o.Images) != 1 || o.Images[0].Comment != o.Comments[0].ID || o.Images[0].Name == "" || must(b.Look("acc", "org", "")).Cards[0].Images != 1 {
		t.Errorf("%+v", o)
	}
	if left, err := cfg.Store.Waiting(board.Place{Account: "acc", Org: "org"}, shot); left != nil || err != nil {
		t.Error("it still waits", err)
	}

	// Another computer asks once, and has it then. What is no image is never shown.
	other := cfg
	other.Store = boardfiles.New(t.TempDir())
	budi := New(other)
	defer budi.Close()
	budi.News("acc", s.versions(), nil)
	until(t, "Budi has it", func() bool { return titles(budi) == "A" })
	first := must(budi.Image(ctx, "acc", "org", shot))
	s.mu.Lock()
	s.down = errCut
	s.mu.Unlock()
	if again := must(budi.Image(ctx, "acc", "org", shot)); again != first {
		t.Error("another image")
	}
	s.mu.Lock()
	s.down = nil
	bad := rand.Text()
	s.data[bad] = []byte("<svg onload='x'/>")
	s.mu.Unlock()
	if x, err := budi.Image(ctx, "acc", "org", bad); err == nil {
		t.Error("it shows", x)
	}
	// It goes from every computer with its comment.
	ok(t, b.DeleteComment(ctx, "acc", "org", o.Comments[0].ID))
	budi.News("acc", s.versions(), nil)
	until(t, "the image is gone", func() bool {
		_, err := budi.Image(ctx, "acc", "org", shot)
		return err != nil
	})
}

// The server was restored, and has less than this computer.
func TestRestored(t *testing.T) {
	s, b, _ := setup(t)
	ctx := t.Context()
	id, todo, _ := shop(t, b)
	must(b.AddIssue(ctx, "acc", "org", id, api.NewIssue{Kind: api.Task, Title: "A", Column: todo}))
	s.mu.Lock()
	boards, issues, change := maps.Clone(s.boards), maps.Clone(s.issues), s.change
	s.mu.Unlock()
	late := must(b.AddIssue(ctx, "acc", "org", id, api.NewIssue{Kind: api.Task, Title: "Late", Column: todo, Body: "x"}))
	ok(t, b.AddComment(ctx, "acc", "org", late, "Said"))
	s.mu.Lock()
	s.tag, s.boards, s.issues, s.comments, s.change = "two", boards, issues, map[string]api.Comment{}, change
	s.mu.Unlock()
	b.News("acc", s.versions(), nil)
	until(t, "it has what the server has", func() bool { return titles(b) == "A" })
	if v := must(b.Look("acc", "org", "")); v.Older != 1 {
		t.Error(v)
	}
	in := t.TempDir()
	e := must(b.Export(ctx, "acc", "org", "", in, true, func(int, int) {}))
	if body, err := os.ReadFile(filepath.Join(e.Folder, "SHOP.json")); err != nil || !strings.Contains(string(body), "Late") || !strings.Contains(string(body), "Said") || e.Issues != 1 {
		t.Error(e, err, string(body))
	}
	ok(t, b.DropOlder("acc", "org"))
	if v := must(b.Look("acc", "org", "")); v.Older != 0 {
		t.Error(v)
	}
}

func TestExports(t *testing.T) {
	s, b, _ := setup(t)
	ctx := t.Context()
	id, todo, _ := shop(t, b)
	in := t.TempDir()
	if _, err := b.Export(ctx, "acc", "org", id, in, false, nil); err == nil {
		t.Error("an empty board")
	}
	one, two := must(b.Prepare("acc", "org", draw(t, 20))), must(b.Prepare("acc", "org", draw(t, 30)))
	must(b.AddIssue(ctx, "acc", "org", id, api.NewIssue{Kind: api.Task, Title: "=A", Column: todo, Body: "![a](image:" + one + ") ![b](image:" + two + ")"}))
	s.mu.Lock()
	delete(s.data, two)
	s.mu.Unlock()
	ok(t, b.cfg.Store.RemoveImage(board.Place{Account: "acc", Org: "org"}, two))
	var told []string
	e := must(b.Export(ctx, "acc", "org", id, in, false, func(done, all int) { told = append(told, fmt.Sprint(done, all)) }))
	if e.Missing != 1 || e.Issues != 1 || filepath.Base(e.Folder) != "SHOP" || strings.Join(told, ",") != "1 2,2 2" {
		t.Error(e, told)
	}
	if got, err := os.ReadFile(filepath.Join(e.Folder, "images", one+".png")); err != nil || !bytes.HasPrefix(got, []byte("\x89PNG")) {
		t.Error(err)
	}
	if got, err := os.ReadFile(filepath.Join(e.Folder, "SHOP.csv")); err != nil || !strings.Contains(string(got), ",'=A,") {
		t.Error(string(got), err)
	}
	if !slices.Contains(s.calls, "POST boards log") {
		t.Error("nobody has told the organization")
	}
}

// Nothing is readable while FoxTerm is locked, but the last words are kept.
func TestLocked(t *testing.T) {
	_, b, _ := setup(t)
	ctx := t.Context()
	id, todo, _ := shop(t, b)
	a := must(b.AddIssue(ctx, "acc", "org", id, api.NewIssue{Kind: api.Task, Title: "A", Column: todo}))
	locked := errors.New("locked")
	b.cfg.Refuse = func() error { return locked }
	tries := map[string]func() error{
		"Look": func() error { _, err := b.Look("acc", "org", ""); return err }, "Open": func() error { _, err := b.Open("acc", "org", a); return err }, "Search": func() error { _, err := b.Search("acc", "org", id, "a"); return err },
		"Image": func() error { _, err := b.Image(ctx, "acc", "org", a); return err }, "Prepare": func() error { _, err := b.Prepare("acc", "org", draw(t, 1)); return err }, "Trash": func() error { _, err := b.Trash(ctx, "acc", "org"); return err },
		"Events": func() error { _, err := b.Events(ctx, "acc", "org", a, 0); return err }, "Event": func() error { _, err := b.Event(ctx, "acc", "org", a, 1); return err }, "Export": func() error { _, err := b.Export(ctx, "acc", "org", id, t.TempDir(), false, nil); return err },
		"AddComment": func() error { return b.AddComment(ctx, "acc", "org", a, "x") }, "Delete": func() error { return b.Delete(ctx, "acc", "org", a) }, "DropDraft": func() error { return b.DropDraft("acc", "org", board.DraftText, a) },
		"AddIssue": func() error { _, err := b.AddIssue(ctx, "acc", "org", id, api.NewIssue{Title: "x"}); return err }, "DropOlder": func() error { return b.DropOlder("acc", "org") },
	}
	for name, try := range tries {
		if err := try(); !errors.Is(err, locked) {
			t.Error(name, err)
		}
	}
	ok(t, b.KeepDraft("acc", "org", board.Draft{Kind: board.DraftComment, On: a, Body: "last words"}))
}
