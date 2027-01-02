package board

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"foxterm/protocol/api"
)

func id(s string) string { return (strings.ToUpper(s) + strings.Repeat("A", 26))[:26] }

func sample() Copy {
	c := NewCopy()
	at := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	five := 5
	c.Apply(api.BoardChanges{Tag: "t", Last: 20,
		Boards: []api.Board{{ID: id("shop"), Key: "SHOP", Name: "Shop", Columns: []api.BoardColumn{{ID: id("todo"), Name: "To do", Kind: api.ColumnTodo}, {ID: id("done"), Name: "Done", Kind: api.ColumnDone}}, Labels: []api.BoardLabel{{ID: id("pay"), Name: "Payment"}}}, {ID: id("other"), Key: "OTHER"}},
		Issues: []api.Issue{
			{ID: id("epic"), Board: id("shop"), Number: 1, Kind: api.Epic, Title: "Checkout", Place: 1},
			{ID: id("a"), Board: id("shop"), Number: 2, Kind: api.Task, Title: "Pay as a guest", Body: "Without an account", Column: id("todo"), Epic: id("epic"), Place: 3, Points: &five, Labels: []string{id("pay")}, AssigneeName: "Rani", Created: at},
			{ID: id("b"), Board: id("shop"), Number: 12, Kind: api.Bug, Title: "=cmd|' /C calc'!A0", Column: id("gone"), Epic: id("nobody"), Place: 2, Created: at},
			{ID: id("old"), Board: id("shop"), Number: 3, Kind: api.Task, Title: "Cart", Column: id("done"), Epic: id("epic"), Place: 4, Done: at, Created: at},
			{ID: id("x"), Board: id("other"), Number: 2, Kind: api.Task, Title: "Guest", Place: 1},
		},
		Comments: []api.Comment{{ID: id("ca"), Issue: id("a"), Body: "Look at Größe", Time: at}, {ID: id("cb"), Issue: id("a"), Gone: true, DeletedBy: "Rani", Time: at.Add(-time.Hour)}},
		Images:   []api.Image{{ID: id("im"), Issue: id("a"), Type: "image/png"}}})
	return c
}

func TestCards(t *testing.T) {
	c := sample()
	cards, left := c.Cards(id("shop"), time.Date(2027, 1, 10, 0, 0, 0, 0, time.UTC), nil, map[string]bool{id("a"): true})
	var got []string
	for _, k := range cards {
		got = append(got, fmt.Sprint(k.Number, k.Column == id("todo"), k.Epic != "", k.Comments, k.Images, k.Draft, k.Inside, k.InsideDone))
	}
	if want := "1 false false 0 0 false 2 1, 12 true false 0 0 false 0 0, 2 true true 1 1 true 0 0"; strings.Join(got, ", ") != want || left != 1 {
		t.Error(got, left)
	}
	if k := c.CommentsOf(id("a")); len(k) != 2 || !k[0].Gone {
		t.Error(k)
	}
}

func TestApply(t *testing.T) {
	c := sample()
	c.Apply(api.BoardChanges{Tag: "t", Last: 21, Issues: []api.Issue{{ID: id("a"), Deleted: true}}})
	if len(c.Issues) != 4 || len(c.Comments) != 0 || len(c.Images) != 0 {
		t.Error(c)
	}
	// It came back, with what belongs to it.
	c.Apply(api.BoardChanges{Tag: "t", Last: 22, Issues: []api.Issue{{ID: id("a"), Board: id("shop")}}, Comments: []api.Comment{{ID: id("ca"), Issue: id("a")}}})
	c.Apply(api.BoardChanges{Tag: "t", Last: 23, Boards: []api.Board{{ID: id("shop"), Gone: true}}})
	if len(c.Issues) != 1 || len(c.Boards) != 1 || len(c.Comments) != 0 || c.Last != 23 {
		t.Error(c)
	}
}

func TestCheck(t *testing.T) {
	good := func() api.BoardChanges {
		return api.BoardChanges{Tag: "t", Last: 25, Boards: []api.Board{{ID: id("new"), Key: "NEW", Name: "a\nb", Change: 21, Columns: []api.BoardColumn{{Name: strings.Repeat("x", 99)}}}}, Issues: []api.Issue{{ID: id("a"), Title: "\x1b[31m", Change: 22}},
			Comments: []api.Comment{{ID: id("c"), Change: 23}}, Images: []api.Image{{ID: id("d"), Change: 25}}}
	}
	c, next := sample(), good()
	if err := c.Check(&next); err != nil || next.Boards[0].Columns[0].Name != "?" || strings.Contains(next.Issues[0].Title, "\x1b") || strings.Contains(next.Boards[0].Name, "\n") {
		t.Error(err, next)
	}
	for what, change := range map[string]func(*api.BoardChanges){
		"no tag": func(b *api.BoardChanges) { b.Tag = "" }, "back": func(b *api.BoardChanges) { *b = api.BoardChanges{Tag: "t", Last: 19} }, "more of nothing": func(b *api.BoardChanges) { *b = api.BoardChanges{Tag: "t", Last: 20, More: true} },
		"a path": func(b *api.BoardChanges) { b.Issues[0].ID = "../../../../../../../x" }, "an old one": func(b *api.BoardChanges) { b.Comments[0].Change = 20 }, "later than the last": func(b *api.BoardChanges) { b.Images[0].Change = 26 },
		"no key": func(b *api.BoardChanges) { b.Boards[0].Key = "../x" },
	} {
		next := good()
		if change(&next); c.Check(&next) == nil {
			t.Error(what, "is fine")
		}
	}
}

func TestSearch(t *testing.T) {
	c := sample()
	x := NewIndex(c)
	for query, want := range map[string]string{"": "", "guest": "2", "GUEST account": "2", "größe": "2", "guest größe": "2", "account cart": "", "shop-12": "12", "12": "12", "2": "2", "cart": "3", "SHOP-2 guest": "2", "a": "12 2 3"} {
		var got []string
		for _, id := range x.Search(c, id("shop"), query, 10) {
			got = append(got, fmt.Sprint(c.Issues[id].Number))
		}
		if query == "a" {
			slices.Sort(got)
			want = "12 2 3"
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%q: %v instead of %s", query, got, want)
		}
	}
	next := api.BoardChanges{Tag: "t", Last: 21, Issues: []api.Issue{{ID: id("a"), Deleted: true}, {ID: id("old"), Board: id("shop"), Title: "Basket"}}}
	c.Apply(next)
	x.Update(c, next)
	if a, b, d := x.Search(c, id("shop"), "guest", 10), x.Search(c, id("shop"), "basket", 10), x.Search(c, id("shop"), "größe", 10); len(a) != 0 || len(b) != 1 || len(d) != 0 || len(x.comments) != 0 {
		t.Error(a, b, d, x.comments)
	}
}

func TestExport(t *testing.T) {
	c := sample()
	e := c.Export(id("shop"))
	body, err := e.JSON()
	if err != nil {
		t.Fatal(err)
	}
	var back Exported
	if err := json.Unmarshal(body, &back); err != nil || len(back.Issues) != 4 || back.Issues[2].Key != "SHOP-2" || back.Issues[2].EpicKey != "SHOP-1" || back.Issues[2].Body == "" || len(back.Issues[2].Comments) != 2 || back.Issues[2].Images[0].File != "images/"+id("im")+".png" {
		t.Error(err, string(body))
	}
	lines, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(string(e.CSV()), "\ufeff"))).ReadAll()
	if err != nil || len(lines) != 5 {
		t.Fatal(lines, err)
	}
	if got := strings.Join(lines[3], "|"); got != "SHOP-2|task|Pay as a guest|To do|Rani||5|SHOP-1|Payment||2027-01-01T00:00:00Z|||1|Without an account" {
		t.Error(got)
	}
	if lines[2][2] != "'=cmd|' /C calc'!A0" {
		t.Error("a formula:", lines[2][2])
	}
}

func TestNewer(t *testing.T) {
	old, now := sample(), sample()
	if n := Newer(old, now); len(n.Issues)+len(n.Comments) != 0 {
		t.Error(n)
	}
	delete(now.Comments, id("ca"))
	delete(now.Issues, id("old"))
	if n := Newer(old, now); len(n.Issues) != 2 || len(n.Comments) != 1 || len(n.Boards) != 1 {
		t.Error(n)
	}
}

// BOARD-16: a search stays fast.
func BenchmarkSearch(b *testing.B) {
	c := NewCopy()
	c.Boards[id("shop")] = api.Board{ID: id("shop"), Key: "SHOP"}
	body := strings.Repeat("The quick brown fox jumps over the lazy dog. ", 40)
	for n := range 20_000 {
		i := fmt.Sprintf("I%025d", n)
		c.Issues[i] = api.Issue{ID: i, Board: id("shop"), Number: int64(n), Title: "Something to do", Body: body}
		for k := range 2 {
			p := fmt.Sprintf("C%024d%d", n, k)
			c.Comments[p] = api.Comment{ID: p, Issue: i, Body: body[:400]}
		}
	}
	x := NewIndex(c)
	for b.Loop() {
		x.Search(c, id("shop"), "needle haystack", 100)
	}
}
