package httpapi_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"image"
	"image/png"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"foxterm/protocol/api"
	"foxterm/server/internal/testkit"
)

func columns() []api.BoardColumn {
	return []api.BoardColumn{{ID: rand.Text(), Name: "To do", Kind: api.ColumnTodo}, {ID: rand.Text(), Name: "In progress", Kind: api.ColumnDoing, Limit: 3}, {ID: rand.Text(), Name: "Done", Kind: api.ColumnDone}}
}

func newBoard(t *testing.T, a *testkit.App, org, key string) api.NewBoard {
	t.Helper()
	b := api.NewBoard{ID: rand.Text(), Key: key, Name: "Board " + key, Columns: columns()}
	do[any](t, a, "POST", path(api.PathBoards, org), b)
	return b
}

func picture(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// copyOf follows boards as an app does.
type copyOf struct {
	tag      string
	last     int64
	boards   map[string]api.Board
	issues   map[string]api.Issue
	comments map[string]api.Comment
	images   map[string]api.Image
}

func (x *copyOf) follow(t *testing.T, a *testkit.App, org string) *copyOf {
	t.Helper()
	if x.boards == nil {
		x.boards, x.issues, x.comments, x.images = map[string]api.Board{}, map[string]api.Issue{}, map[string]api.Comment{}, map[string]api.Image{}
	}
	for {
		c := do[api.BoardChanges](t, a, "GET", path(api.PathBoards, org)+fmt.Sprint("?after=", x.last), nil)
		if c.Last < x.last || c.More && c.Last == x.last {
			t.Fatal("it does not go on:", x.last, c.Last)
		}
		for _, b := range c.Boards {
			if x.boards[b.ID] = b; b.Gone {
				delete(x.boards, b.ID)
			}
		}
		for _, i := range c.Issues {
			if i.Deleted {
				if i.Title+i.Body+i.Board != "" {
					t.Error("a deleted issue still says something:", i)
				}
				delete(x.issues, i.ID)
				for id, c := range x.comments {
					if c.Issue == i.ID {
						delete(x.comments, id)
					}
				}
				for id, c := range x.images {
					if c.Issue == i.ID {
						delete(x.images, id)
					}
				}
				continue
			}
			x.issues[i.ID] = i
		}
		for _, i := range c.Comments {
			x.comments[i.ID] = i
		}
		for _, i := range c.Images {
			if x.images[i.ID] = i; i.Gone {
				delete(x.images, i.ID)
			}
		}
		if x.tag, x.last = c.Tag, c.Last; !c.More {
			return x
		}
	}
}

// order writes the titles of a board in their order, and those in a column with its name.
func (x *copyOf) order() string {
	var list []api.Issue
	for _, i := range x.issues {
		list = append(list, i)
	}
	slices.SortFunc(list, func(a, b api.Issue) int {
		if a.Place < b.Place || a.Place == b.Place && a.ID < b.ID {
			return -1
		}
		return 1
	})
	var out []string
	for _, i := range list {
		out = append(out, i.Title)
	}
	return strings.Join(out, " ")
}

func TestBoards(t *testing.T) {
	t.Parallel()
	s := testkit.NewServer(t)
	ctx := t.Context()
	org, rani := s.Org(t, s.Operator(t), "A", "rani")
	_, ali := s.Join(t, rani, org, "ali", api.Member)
	raniID, aliID := me(t, rani).Person.ID, me(t, ali).Person.ID

	// Only Owners and Admins make boards, and no two have the same key.
	want(t, "a board by a member", ali.Do(ctx, "POST", path(api.PathBoards, org), api.NewBoard{ID: rand.Text(), Key: "ALI", Name: "x", Columns: columns()}, nil), api.CodeForbidden)
	shop := newBoard(t, rani, org, "SHOP")
	do[any](t, rani, "POST", path(api.PathBoards, org), shop) // sent again
	want(t, "the same key", rani.Do(ctx, "POST", path(api.PathBoards, org), api.NewBoard{ID: rand.Text(), Key: "SHOP", Name: "x", Columns: columns()}, nil), api.CodeConflict)
	todo, doing, finished := shop.Columns[0].ID, shop.Columns[1].ID, shop.Columns[2].ID

	add := func(title string, more func(*api.NewIssue)) string {
		t.Helper()
		i := api.NewIssue{ID: rand.Text(), Kind: api.Task, Title: title, Column: todo}
		if more != nil {
			more(&i)
		}
		do[api.IssueAdded](t, ali, "POST", path(api.PathBoardIssues, org, shop.ID), i)
		return i.ID
	}
	label := api.BoardLabel{ID: rand.Text(), Name: "Payment", Color: "red"}
	do[any](t, ali, "POST", path(api.PathBoardLabels, org, shop.ID), label)
	epic := add("Epic", func(i *api.NewIssue) { i.Kind, i.Column = api.Epic, "" })
	five := 5
	a := add("A", func(i *api.NewIssue) {
		i.Body, i.Assignee, i.Epic, i.Points, i.Due, i.Labels, i.Priority = "one\r\ntwo", raniID, epic, &five, "2027-02-28", []string{label.ID}, "high"
	})
	b, c := add("B", nil), add("C", nil)
	var x copyOf
	x.follow(t, rani, org)
	if i := x.issues[a]; i.Number != 2 || i.Body != "one\ntwo" || i.AssigneeName != "rani" || i.Epic != epic || *i.Points != 5 || i.Due != "2027-02-28" || !slices.Equal(i.Labels, []string{label.ID}) || i.Priority != "high" || i.Creator != "ali" || i.Revision != 1 || !i.Done.IsZero() || i.Board != shop.ID {
		t.Errorf("%+v", i)
	}
	if v := x.boards[shop.ID]; v.Key != "SHOP" || len(v.Columns) != 3 || v.Columns[1] != shop.Columns[1] || !slices.Equal(v.Labels, []api.BoardLabel{label}) {
		t.Errorf("%+v", v)
	}
	again := do[api.IssueAdded](t, ali, "POST", path(api.PathBoardIssues, org, shop.ID), api.NewIssue{ID: a, Kind: api.Task, Title: "Sent again", Column: todo})
	if x.follow(t, rani, org); again.Number != 2 || x.order() != "Epic A B C" {
		t.Error(again, x.order())
	}

	// Two people change the same issue. Only the same part of it is a conflict.
	part := func(who *testkit.App, id, part, old, new string) error {
		return who.Do(ctx, "PATCH", path(api.PathIssue, org, id), api.ChangeIssue{Tag: x.tag, Parts: []api.IssuePart{{Part: part, Old: old, New: new}}}, nil)
	}
	for _, p := range [][3]string{{api.PartPriority, "high", "low"}, {api.PartPoints, "5", "8"}, {api.PartAssignee, raniID, aliID}, {api.PartEpic, epic, ""}, {api.PartDue, "2027-02-28", ""}, {api.PartKind, api.Task, api.Bug}, {api.PartColumn, todo, finished}} {
		want(t, p[0], part(ali, a, p[0], p[1], p[2]), "")
		want(t, p[0]+" sent again", part(ali, a, p[0], p[1], p[2]), "")
		other := map[string]string{api.PartPriority: "urgent", api.PartPoints: "", api.PartAssignee: "", api.PartEpic: epic, api.PartDue: "2027-03-01", api.PartKind: api.Story, api.PartColumn: doing}[p[0]]
		err := part(rani, a, p[0], p[1], other)
		if want(t, p[0]+" by another", err, api.CodeStale); err != nil && err.Error() != "ali has changed this first." {
			t.Error(err)
		}
	}
	text := func(who *testkit.App, base int64, body string) error {
		return who.Do(ctx, "PATCH", path(api.PathIssue, org, a), api.ChangeIssue{Tag: x.tag, Text: &api.IssueText{Base: base, Title: "A", Body: body}}, nil)
	}
	want(t, "text", text(rani, 1, "new"), "")
	want(t, "text sent again", text(rani, 1, "new"), "")
	want(t, "text from before", text(ali, 1, "mine"), api.CodeStale)
	want(t, "another tag", ali.Do(ctx, "PATCH", path(api.PathIssue, org, a), api.ChangeIssue{Tag: "old", Text: &api.IssueText{Base: 2, Title: "A", Body: "mine"}}, nil), api.CodeStale)
	x.follow(t, rani, org)
	if i := x.issues[a]; i.Priority != "low" || *i.Points != 8 || i.AssigneeName != "ali" || i.Epic != "" || i.Due != "" || i.Kind != api.Bug || i.Column != finished || i.Done.IsZero() || i.Body != "new" || i.Revision != 2 || i.Editor != "rani" {
		t.Errorf("%+v", i)
	}
	events := do[[]api.IssueEvent](t, ali, "GET", path(api.PathIssueEvents, org, a), nil)
	if len(events) != 9 || events[0].Part != api.PartText || events[0].Body != "" || events[1].Part != api.PartColumn || events[1].Old != "To do" || events[1].New != "Done" || events[3].Old != "2027-02-28" || events[4].Old != "SHOP-1" || events[5].New != "ali" || events[8].Part != api.PartCreated {
		t.Errorf("%+v", events)
	}
	if first := do[api.IssueEvent](t, ali, "GET", path(api.PathIssueEvent, org, a, "1"), nil); first.Body != "one\ntwo" || first.Title != "A" || first.Revision != 1 {
		t.Errorf("%+v", first)
	}

	// Nothing wrong gets in.
	for what, p := range map[string][3]string{"another kind": {api.PartKind, api.Bug, "subtask"}, "points between": {api.PartPoints, "8", "4"}, "a priority": {api.PartPriority, "low", "max"}, "no day": {api.PartDue, "", "2027-02-30"}, "a part": {"editor", "", "x"}} {
		want(t, what, part(ali, a, p[0], p[1], p[2]), api.CodeInvalid)
	}
	for what, p := range map[string][3]string{"an epic": {api.PartKind, api.Bug, api.Epic}, "a column": {api.PartColumn, finished, rand.Text()}, "a stranger": {api.PartAssignee, aliID, "nobody"}, "an epic that is none": {api.PartEpic, "", b}} {
		want(t, what, part(ali, a, p[0], p[1], p[2]), api.CodeConflict)
	}
	want(t, "an epic in a column", part(ali, epic, api.PartColumn, "", todo), api.CodeInvalid)

	// The order is the same for everybody.
	move := func(to, before, after string, list ...api.MovedIssue) error {
		for {
			err := ali.Do(ctx, "POST", path(api.PathBoardMove, org, shop.ID), api.MoveIssues{Issues: list, To: to, Before: before, After: after}, nil)
			if testkit.Code(err) != api.CodeLimit {
				return err
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	for i, m := range []struct {
		to, before, after string
		list              []api.MovedIssue
		want              string
	}{
		{before: a, list: []api.MovedIssue{{ID: c}}, want: "Epic C A B"}, {after: b, list: []api.MovedIssue{{ID: c}, {ID: a}}, want: "Epic B C A"}, {before: epic, list: []api.MovedIssue{{ID: a}}, want: "A Epic B C"},
		{to: doing, before: b, list: []api.MovedIssue{{ID: c, From: todo}}, want: "A Epic C B"}, {to: todo, list: []api.MovedIssue{{ID: c, From: doing}}, want: "A Epic C B"},
	} {
		want(t, fmt.Sprint("move ", i), move(m.to, m.before, m.after, m.list...), "")
		if x.follow(t, rani, org); x.order() != m.want {
			t.Error(i, x.order(), "instead of", m.want)
		}
	}
	want(t, "a card that somebody has moved", move(finished, "", "", api.MovedIssue{ID: c, From: doing}), api.CodeStale)
	want(t, "half of a move", move(doing, "", "", api.MovedIssue{ID: b, From: todo}, api.MovedIssue{ID: c, From: finished}), api.CodeStale)
	want(t, "before itself", move("", c, "", api.MovedIssue{ID: c}), api.CodeConflict)
	if x.follow(t, rani, org); x.issues[b].Column != todo {
		t.Error("half of a move has stayed")
	}
	// Also if there is no room between two of them anymore.
	owner, err := pgx.Connect(ctx, s.Owner)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close(context.Background())
	squeeze := func(places string) {
		t.Helper()
		if _, err := owner.Exec(ctx, "UPDATE issues SET place = "+places); err != nil {
			t.Fatal(err)
		}
	}
	squeeze("7")
	want(t, "among the same places", move("", "", a, api.MovedIssue{ID: epic}, api.MovedIssue{ID: c}, api.MovedIssue{ID: b}), "")
	if x.follow(t, rani, org); x.order() != "A Epic C B" {
		t.Error(x.order())
	}
	squeeze("CASE title WHEN 'A' THEN 1 WHEN 'B' THEN 1.0000000000000002 WHEN 'C' THEN 5 ELSE 6 END")
	want(t, "between two that are as close as they can be", move("", b, "", api.MovedIssue{ID: epic}, api.MovedIssue{ID: c}), "")
	if x.follow(t, rani, org); x.order() != "A Epic C B" {
		t.Error(x.order())
	}

	// A column goes away with a place for its issues, and a label with what has it.
	save := func(who *testkit.App, base int64, cols []api.BoardColumn, labels []api.BoardLabel, moves map[string]string) error {
		return who.Do(ctx, "PUT", path(api.PathBoard, org, shop.ID), api.SaveBoard{Tag: x.tag, Base: base, Name: "Shop", Columns: cols, Labels: labels, Moves: moves}, nil)
	}
	review := api.BoardColumn{ID: rand.Text(), Name: "Review", Kind: api.ColumnDoing}
	base := x.boards[shop.ID].Change
	less := []api.BoardColumn{review, shop.Columns[1], shop.Columns[2]}
	less[0].Kind, less[1].Kind = api.ColumnTodo, api.ColumnDoing
	want(t, "settings by a member", save(ali, base, less, nil, nil), api.CodeForbidden)
	want(t, "a column with issues", save(rani, base, less, []api.BoardLabel{label}, nil), api.CodeConflict)
	want(t, "into one that goes too", save(rani, base, less, []api.BoardLabel{label}, map[string]string{todo: todo}), api.CodeConflict)
	want(t, "new columns", save(rani, base, less, nil, map[string]string{todo: review.ID}), "")
	want(t, "settings from before", save(rani, base, shop.Columns, nil, nil), api.CodeStale)
	x.follow(t, ali, org)
	if v := x.boards[shop.ID]; len(v.Columns) != 3 || v.Columns[0].Name != "Review" || len(v.Labels) != 0 || v.Name != "Shop" || x.issues[b].Column != review.ID || len(x.issues[a].Labels) != 0 {
		t.Errorf("%+v %+v", v, x.issues[b])
	}

	// An epic in the trash leaves what is in it, and everything comes back with an issue.
	want(t, "into the epic", part(ali, b, api.PartEpic, "", epic), "")
	said := rand.Text()
	do[any](t, ali, "POST", path(api.PathComments, org, b), api.NewComment{ID: said, Body: "Hello"})
	do[any](t, ali, "DELETE", path(api.PathIssue, org, epic), nil)
	do[any](t, ali, "DELETE", path(api.PathIssue, org, b), nil)
	if x.follow(t, rani, org); x.order() != "A C" || len(x.comments) != 0 {
		t.Error(x.order(), x.comments)
	}
	want(t, "a comment in the trash", ali.Do(ctx, "POST", path(api.PathComments, org, b), api.NewComment{ID: rand.Text(), Body: "x"}, nil), api.CodeNotFound)
	trash := do[[]api.IssueTrashed](t, ali, "GET", path(api.PathBoardTrash, org), nil)
	if len(trash) != 2 || trash[0].Title != "B" || trash[0].Number != 3 || trash[0].By != "ali" {
		t.Error(trash)
	}
	do[any](t, ali, "POST", path(api.PathIssueRestore, org, b), nil)
	if x.follow(t, rani, org); x.order() != "A C B" || x.comments[said].Body != "Hello" || x.issues[b].Epic != "" {
		t.Error(x.order(), x.comments)
	}
	want(t, "for good by a member", ali.Do(ctx, "DELETE", path(api.PathIssueForever, org, epic), nil, nil), api.CodeForbidden)
	want(t, "for good, but not in the trash", rani.Do(ctx, "DELETE", path(api.PathIssueForever, org, a), nil, nil), api.CodeNotFound)
	do[any](t, rani, "DELETE", path(api.PathIssueForever, org, epic), nil)
	d := add("D", func(i *api.NewIssue) { i.Column = review.ID })
	if x.follow(t, rani, org); x.issues[d].Number != 5 {
		t.Error("a number came back:", x.issues[d].Number)
	}
	var fresh copyOf
	if fresh.follow(t, ali, org); fresh.order() != x.order() || len(fresh.comments) != len(x.comments) {
		t.Error("somebody new sees", fresh.order(), "instead of", x.order())
	}

	// Without the board, nothing of it is left, and its key is free.
	want(t, "a board by a member", ali.Do(ctx, "DELETE", path(api.PathBoard, org, shop.ID), nil, nil), api.CodeForbidden)
	do[any](t, rani, "DELETE", path(api.PathBoard, org, shop.ID), nil)
	if got := sizes(t, s, org); got != 0 {
		t.Error("an empty organization uses", got)
	}
	newBoard(t, rani, org, "SHOP")
	if fresh = (copyOf{}); len(fresh.follow(t, ali, org).boards) != 1 || len(fresh.issues) != 0 {
		t.Error(fresh.boards, fresh.issues)
	}
	log := do[[]api.LogEntry](t, rani, "GET", path(api.PathLog, org), nil)
	var did []string
	for _, e := range log {
		if strings.HasPrefix(e.Event, "board-") || strings.HasPrefix(e.Event, "issue-") {
			did = append(did, e.Event+" "+e.Subject)
		}
	}
	if got := strings.Join(did, ", "); got != "board-create SHOP, board-delete SHOP, issue-delete-forever SHOP-1, board-create SHOP" {
		t.Error("log:", got)
	}
}

// sizes is what counts for the limit.
func sizes(t *testing.T, s *testkit.Server, org string) (n int64) {
	t.Helper()
	c, err := pgx.Connect(t.Context(), s.Owner)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(context.Background())
	if err := c.QueryRow(t.Context(), "SELECT board_size FROM organizations WHERE id = $1", org).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestComments(t *testing.T) {
	t.Parallel()
	s := testkit.NewServer(t)
	ctx := t.Context()
	org, rani := s.Org(t, s.Operator(t), "A", "rani")
	_, ali := s.Join(t, rani, org, "ali", api.Member)
	_, sari := s.Join(t, rani, org, "sari", api.Member)
	shop := newBoard(t, rani, org, "SHOP")
	issue, mine := rand.Text(), rand.Text()
	do[api.IssueAdded](t, ali, "POST", path(api.PathBoardIssues, org, shop.ID), api.NewIssue{ID: issue, Kind: api.Bug, Title: "x", Column: shop.Columns[0].ID})
	before := sizes(t, s, org)
	shot, other, unused := rand.Text(), rand.Text(), rand.Text()
	for _, id := range []string{shot, other, unused} {
		do[any](t, ali, "POST", path(api.PathBoardImages, org, shop.ID), api.NewImage{ID: id, Name: "a.png", Data: picture(t, 30, 20)})
	}
	show := func(ids ...string) string { return "See ![a.png](image:" + strings.Join(ids, ") ![b](image:") + ")" }
	var x copyOf
	if x.follow(t, rani, org); len(x.images) != 0 {
		t.Error("an image without a text:", x.images)
	}
	want(t, "an image that no text has", ali.Do(ctx, "GET", path(api.PathImage, org, shot), nil, nil), api.CodeNotFound)
	// Another one cannot take it.
	do[any](t, sari, "POST", path(api.PathComments, org, issue), api.NewComment{ID: rand.Text(), Body: show(shot)})
	new := api.NewComment{ID: mine, Body: show(shot, other)}
	do[any](t, ali, "POST", path(api.PathComments, org, issue), new)
	do[any](t, ali, "POST", path(api.PathComments, org, issue), new) // sent again
	x.follow(t, rani, org)
	if c := x.comments[mine]; len(x.comments) != 2 || c.Author != "ali" || c.Issue != issue || !c.Edited.IsZero() || len(x.images) != 2 || x.images[shot].Comment != mine || x.images[shot].Width != 30 || x.images[shot].Type != "image/png" {
		t.Errorf("%+v %+v", x.comments, x.images)
	}
	if got := do[api.ImageData](t, sari, "GET", path(api.PathImage, org, shot), nil); got.Type != "image/png" || !bytes.Equal(got.Data, picture(t, 30, 20)) {
		t.Error(got.Type, len(got.Data))
	}

	// Not even an Owner changes what somebody says.
	for name, a := range map[string]*testkit.App{"the Owner": rani, "a member": sari} {
		want(t, name, a.Do(ctx, "PUT", path(api.PathComment, org, issue, mine), api.SaveComment{Body: "x"}, nil), api.CodeForbidden)
	}
	do[any](t, ali, "PUT", path(api.PathComment, org, issue, mine), api.SaveComment{Body: show(other)})
	if x.follow(t, rani, org); x.comments[mine].Edited.IsZero() || len(x.images) != 1 {
		t.Errorf("%+v %+v", x.comments[mine], x.images)
	}
	want(t, "an image that was taken out", ali.Do(ctx, "GET", path(api.PathImage, org, shot), nil, nil), api.CodeNotFound)
	want(t, "deleted by a member", sari.Do(ctx, "DELETE", path(api.PathComment, org, issue, mine), nil, nil), api.CodeForbidden)
	do[any](t, rani, "DELETE", path(api.PathComment, org, issue, mine), nil)
	if x.follow(t, ali, org); !x.comments[mine].Gone || x.comments[mine].Body != "" || x.comments[mine].DeletedBy != "rani" || len(x.images) != 0 {
		t.Errorf("%+v %+v", x.comments[mine], x.images)
	}
	want(t, "nothing", ali.Do(ctx, "POST", path(api.PathComments, org, issue), api.NewComment{ID: rand.Text(), Body: " \n"}, nil), api.CodeInvalid)

	// What is no image does not get in, whatever it is called.
	for what, data := range map[string][]byte{"SVG": []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>x</script></svg>`), "text": []byte("x"), "nothing": nil} {
		want(t, what, ali.Do(ctx, "POST", path(api.PathBoardImages, org, shop.ID), api.NewImage{ID: rand.Text(), Name: "a.png", Data: data}, nil), api.CodeInvalid)
	}

	// An Owner can take an image out of a description.
	inText := rand.Text()
	do[any](t, ali, "POST", path(api.PathBoardImages, org, shop.ID), api.NewImage{ID: inText, Name: "password.png", Data: picture(t, 1, 1)})
	do[any](t, ali, "PATCH", path(api.PathIssue, org, issue), api.ChangeIssue{Tag: x.tag, Text: &api.IssueText{Base: 1, Title: "x", Body: show(inText)}})
	want(t, "an image by a member", ali.Do(ctx, "DELETE", path(api.PathImage, org, inText), nil, nil), api.CodeForbidden)
	do[any](t, rani, "DELETE", path(api.PathImage, org, inText), nil)
	want(t, "the image", ali.Do(ctx, "GET", path(api.PathImage, org, inText), nil, nil), api.CodeNotFound)
	if x.follow(t, ali, org); len(x.images) != 0 {
		t.Error(x.images)
	}
	if now := sizes(t, s, org); now <= before || now > before+5000 {
		t.Error("size", before, now)
	}
}

// Two people do the same at once.
func TestBoardsAtOnce(t *testing.T) {
	t.Parallel()
	s := testkit.NewServer(t)
	ctx := t.Context()
	org, rani := s.Org(t, s.Operator(t), "A", "rani")
	_, ali := s.Join(t, rani, org, "ali", api.Member)
	shop := newBoard(t, rani, org, "SHOP")
	todo, doing, done := shop.Columns[0].ID, shop.Columns[1].ID, shop.Columns[2].ID
	people := []*testkit.App{rani, ali}
	const many = 100
	ids := make([]string, many)
	var all sync.WaitGroup
	slots := make(chan struct{}, 10)
	for i := range many {
		ids[i] = rand.Text()
		all.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			if err := people[i%2].Do(ctx, "POST", path(api.PathBoardIssues, org, shop.ID), api.NewIssue{ID: ids[i], Kind: api.Task, Title: fmt.Sprint(i), Column: todo}, nil); err != nil {
				t.Error(err)
			}
		})
	}
	all.Wait()
	var x copyOf
	x.follow(t, rani, org)
	numbers := map[int64]bool{}
	for _, i := range x.issues {
		numbers[i.Number] = true
	}
	if len(x.issues) != many || len(numbers) != many || !numbers[1] || !numbers[many] {
		t.Error(len(x.issues), "issues with", len(numbers), "numbers")
	}
	// One of them has moved it first.
	worked := make(chan string, 2)
	for i, to := range []string{doing, done} {
		all.Go(func() {
			if people[i].Do(ctx, "POST", path(api.PathBoardMove, org, shop.ID), api.MoveIssues{Issues: []api.MovedIssue{{ID: ids[0], From: todo}}, To: to}, nil) == nil {
				worked <- to
			}
		})
	}
	// Meanwhile, others are moved around, which never fails.
	for i := range 20 {
		all.Go(func() {
			if err := people[i%2].Do(ctx, "POST", path(api.PathBoardMove, org, shop.ID), api.MoveIssues{Issues: []api.MovedIssue{{ID: ids[1+i%5]}}, Before: ids[10+i]}, nil); err != nil {
				t.Error(err)
			}
		})
	}
	all.Wait()
	close(worked)
	if to := <-worked; len(worked) != 0 || x.follow(t, ali, org).issues[ids[0]].Column != to {
		t.Error("both have moved it, or nobody")
	}
}

// Many changes come in parts, and a limit keeps what is there.
func TestBoardLimits(t *testing.T) {
	t.Parallel()
	s := testkit.NewServer(t)
	ctx := t.Context()
	org, rani := s.Org(t, s.Operator(t), "A", "rani")
	shop := newBoard(t, rani, org, "SHOP")
	c, err := pgx.Connect(ctx, s.Owner)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(context.Background())
	if _, err := c.Exec(ctx, `INSERT INTO issues (org, id, board, number, kind, title, body, col, priority, place, change) SELECT $1, 'I' || n, $2, n, 'task', 'x', repeat('x', 30000), $3, 'low', n, 1 + 2 * n FROM generate_series(1, 700) n`, org, shop.ID, shop.Columns[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Exec(ctx, `INSERT INTO issue_comments (org, id, issue, person, author, body, change) SELECT $1, 'C' || n, 'I' || n, 'x', 'x', 'x', 2 + 2 * n FROM generate_series(1, 700) n`, org); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Exec(ctx, `WITH x AS (UPDATE boards SET next = 701 WHERE org = $1) UPDATE organizations SET board = 2000, board_size = 1000000 WHERE id = $1`, org); err != nil {
		t.Fatal(err)
	}
	var x copyOf
	if x.follow(t, rani, org); len(x.issues) != 700 || len(x.comments) != 700 || x.last != 2000 {
		t.Error(len(x.issues), len(x.comments), x.last)
	}
	s.Orgs.SetBoardSize(1_000_000 + 100)
	issue := "I1"
	want(t, "a full board", rani.Do(ctx, "POST", path(api.PathComments, org, issue), api.NewComment{ID: rand.Text(), Body: "x"}, nil), api.CodeConflict)
	want(t, "deleting in a full board", rani.Do(ctx, "DELETE", path(api.PathIssue, org, issue), nil, nil), "")
	want(t, "for good in a full board", rani.Do(ctx, "DELETE", path(api.PathIssueForever, org, issue), nil, nil), "")
	s.Orgs.SetBoardSize(0)
	// JSON makes these six times as large.
	big := strings.Repeat("<", api.MaxIssueBody)
	want(t, "the longest text", rani.Do(ctx, "POST", path(api.PathBoardIssues, org, shop.ID), api.NewIssue{ID: rand.Text(), Kind: api.Task, Title: "x", Column: shop.Columns[0].ID, Body: big}, nil), "")
	want(t, "a longer one", rani.Do(ctx, "POST", path(api.PathBoardIssues, org, shop.ID), api.NewIssue{ID: rand.Text(), Kind: api.Task, Title: "x", Column: shop.Columns[0].ID, Body: big + "x"}, nil), api.CodeInvalid)
	most := append(picture(t, 1, 1), make([]byte, api.MaxImage)...)[:api.MaxImage]
	want(t, "the largest image", rani.Do(ctx, "POST", path(api.PathBoardImages, org, shop.ID), api.NewImage{ID: rand.Text(), Name: "x", Data: most}, nil), "")
	want(t, "a larger one", rani.Do(ctx, "POST", path(api.PathBoardImages, org, shop.ID), api.NewImage{ID: rand.Text(), Name: "x", Data: append(most, 0)}, nil), api.CodeInvalid)
}

func TestBoardWatch(t *testing.T) {
	t.Parallel()
	s := testkit.NewServer(t)
	org, rani := s.Org(t, s.Operator(t), "A", "rani")
	seen := do[api.Versions](t, rani, "POST", api.PathWatch, api.Versions{Boards: map[string]string{}})
	old := do[api.Versions](t, rani, "POST", api.PathWatch, api.Versions{})
	if seen.Boards[org] == "" || seen.Wiki != nil || old.Boards != nil {
		t.Fatal(seen, old)
	}
	go func() { time.Sleep(200 * time.Millisecond); newBoard(t, rani, org, "SHOP") }()
	start := time.Now()
	if v := do[api.Versions](t, rani, "POST", api.PathWatch, seen); v.Boards[org] == seen.Boards[org] || v.Organizations[org] != seen.Organizations[org] || time.Since(start) > 5*time.Second {
		t.Error(v, time.Since(start))
	}
}
