package wiki

import (
	"crypto/rand"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"foxterm/protocol/api"
)

func pagesOf(list ...api.WikiPage) map[string]api.WikiPage {
	out := map[string]api.WikiPage{}
	for i, p := range list {
		if p.Place == 0 {
			p.Place = float64(i + 1)
		}
		out[p.ID] = p
	}
	return out
}

func draw(pages map[string]api.WikiPage) string {
	var b strings.Builder
	for _, e := range Tree(pages) {
		fmt.Fprintf(&b, "%s%s|", strings.Repeat(" ", e.Depth), e.Title)
	}
	return b.String()
}

func TestTree(t *testing.T) {
	pages := pagesOf(api.WikiPage{ID: "b", Title: "B", Place: 2}, api.WikiPage{ID: "a", Title: "A", Place: 1}, api.WikiPage{ID: "c", Title: "C", Parent: "b"}, api.WikiPage{ID: "lost", Title: "Lost", Parent: "gone", Place: 9},
		api.WikiPage{ID: "x", Title: "X", Parent: "y"}, api.WikiPage{ID: "y", Title: "Y", Parent: "x"}, api.WikiPage{ID: "z", Title: "Z", Parent: "z"})
	if got := draw(pages); got != "A|B| C|Lost|X| Y|Z|" {
		t.Error(got)
	}
	if got := Above(pages, "x"); len(got) != api.MaxWikiDepth {
		t.Error("a circle has no end:", got)
	}
	if got := Above(pages, "c"); !slices.Equal(got, []string{"B"}) {
		t.Error(got)
	}
}

func TestSearch(t *testing.T) {
	pages := pagesOf(api.WikiPage{ID: "1", Title: "How to deploy", Body: "Ask first."}, api.WikiPage{ID: "2", Title: "Deploy", Body: "İ " + strings.Repeat("é ", 100) + "Run the MIGRATION first\n\nthen wait."},
		api.WikiPage{ID: "3", Title: "Other", Parent: "2", Body: "deploy the migration"}, api.WikiPage{ID: "4", Title: "Nothing", Body: "here"})
	var x Index
	for _, p := range pages {
		x.Set(p)
	}
	ids := func(q string) (out string) {
		for _, h := range x.Search(pages, q, "", 10) {
			out += h.ID
		}
		return out
	}
	for q, want := range map[string]string{"deploy": "213", "DEPLOY migration": "23", "  ": "", "zebra": "", "to deploy": "1"} {
		if got := ids(q); got != want {
			t.Errorf("%q finds %q instead of %q", q, got, want)
		}
	}
	h := x.Search(pages, "migration", "", 10)
	if i := slices.IndexFunc(h, func(h Hit) bool { return h.ID == "2" }); i < 0 || !strings.Contains(h[i].Text, "Run the MIGRATION first then wait.") || h[i].Text[:len("…")] != "…" {
		t.Error(h)
	}
	if h := x.Search(pages, "the", "", 1); len(h) != 1 {
		t.Error(h)
	}
	x.Remove("1")
	if got := ids("to deploy"); got != "" {
		t.Error("found after it was removed:", got)
	}
}

// PRD WIKI-18: less than 200 ms with 2,000 pages.
func TestSearchIsFast(t *testing.T) {
	pages := map[string]api.WikiPage{}
	var x Index
	body := strings.Repeat("Lorem ipsum dolor sit amet, consectetur. ", 500)
	for i := range 2000 {
		p := api.WikiPage{ID: fmt.Sprint(i), Title: fmt.Sprint("Page ", i), Body: body + fmt.Sprint("number", i)}
		pages[p.ID] = p
		x.Set(p)
	}
	best := time.Hour
	for range 5 {
		start := time.Now()
		if h := x.Search(pages, "ipsum number1999", "", 50); len(h) != 1 {
			t.Fatal(h)
		}
		best = min(best, time.Since(start))
	}
	t.Log(best)
	if best > 200*time.Millisecond {
		t.Error("too slow:", best)
	}
}

func TestLinks(t *testing.T) {
	for in, want := range map[string]string{
		"[a](x) and [b](<x y>) ![c](x \"title\")":      "[a](X) and [b](<X Y>) ![c](X \"title\")",
		"[a]: x\n[b]: <x> 'title'\n [c]:  x\n":         "[a]: X\n[b]: <X> 'title'\n [c]:  X\n",
		"[a](x_(y)) [b](x\\)y)":                        "[a](X_(Y)) [b](X\\)Y)",
		"`[a](x)` ``[a](x) ` `` [b](x)":                "`[a](x)` ``[a](x) ` `` [b](X)",
		"a ` b [a](x)":                                 "a ` b [a](X)",
		"`a\nb [a](x)` [b](x)":                         "`a\nb [a](x)` [b](X)",
		"```\n[a](x)\n```\n[b](x)":                     "```\n[a](x)\n```\n[b](X)",
		"~~~~ md\n[a](x)\n~~~\n[a](x)\n~~~~\n[b](x)":   "~~~~ md\n[a](x)\n~~~\n[a](x)\n~~~~\n[b](X)",
		"text\n\n    [a](x)\n\n[b](x)":                 "text\n\n    [a](x)\n\n[b](X)",
		"- one\n\n    [a](x)\n":                        "- one\n\n    [a](X)\n",
		"1. one\n   ```\n   [a](x)\n   ```\n2. [b](x)": "1. one\n   ```\n   [a](x)\n   ```\n2. [b](X)",
		"\\[a](x) [a\\](x) [b] (x) [c]() [d](":         "\\[a](X) [a\\](x) [b] (x) [c]() [d](",
		"[^1]: x\n[x] : x":                             "[^1]: x\n[x] : x",
		"[a](x)\r\n":                                   "[a](X)\r\n",
	} {
		if got := Links(in, strings.ToUpper); got != want {
			t.Errorf("%q becomes\n%q instead of\n%q", in, got, want)
		}
		if got := Links(in, func(s string) string { return s }); got != in {
			t.Errorf("%q was changed to %q", in, got)
		}
	}
}

func FuzzLinks(f *testing.F) {
	f.Add("[a](x) `b` \\ ```\n~~~")
	f.Fuzz(func(t *testing.T, s string) {
		if got := Links(s, func(a string) string { return a }); got != s {
			t.Errorf("%q was changed to %q", s, got)
		}
	})
}

func TestFileName(t *testing.T) {
	for in, want := range map[string]string{
		"Deploy": "Deploy", "a/b\\c:d*?": "a-b-c-d--", "..": "_", ".git": "_.git", "Ends. ": "Ends", "con": "con_", "NUL.txt": "NUL_.txt", "Com1": "Com1_", "Company": "Company", "a\x00b": "ab", "\u202eevil": "evil",
		"Bebas é 日本": "Bebas é 日本",
	} {
		if got := FileName(in); got != want {
			t.Errorf("%q becomes %q instead of %q", in, got, want)
		}
	}
	if got := FileName(strings.Repeat("é", 200)); len(got) > maxName || strings.Trim(got, "é") != "" {
		t.Error(got)
	}
}

// PRD WIKI-14: nothing is lost on the way through a folder.
func TestExportImport(t *testing.T) {
	a, b, c, d, e := rand.Text(), rand.Text(), rand.Text(), rand.Text(), rand.Text()
	pages := pagesOf(
		api.WikiPage{ID: a, Title: "Zebra: first?", Body: "See [prod](wiki:" + b + "#top), [me](wiki:" + a + "), [gone](wiki:" + rand.Text() + ")\n\n```\n[x](wiki:" + b + ")\n```\n"},
		api.WikiPage{ID: b, Parent: a, Title: "Server (prod) 100%", Body: "Up: [a](wiki:" + a + ") [c](<wiki:" + c + ">)\n[d]: wiki:" + d + "\n"},
		api.WikiPage{ID: c, Title: "deploy", Body: ""},
		api.WikiPage{ID: d, Title: "Deploy", Parent: "", Body: "- [e](wiki:" + e + ")\n"},
		api.WikiPage{ID: e, Parent: d, Title: "con", Body: "[b](wiki:" + b + ")"},
	)
	files := Export(pages)
	var names []string
	seen := map[string]bool{}
	for _, f := range files {
		names = append(names, f.Path)
		if low := strings.ToLower(f.Path); seen[low] {
			t.Error("two files with the same name:", f.Path)
		} else {
			seen[low] = true
		}
	}
	if got := strings.Join(names, "|"); got != "Zebra- first-.md|Zebra- first-/Server (prod) 100%.md|deploy.md|Deploy (2).md|Deploy (2)/con_.md|foxterm-wiki.json" {
		t.Error(got)
	}
	if want := "See [prod](Zebra-%20first-/Server%20%28prod%29%20100%25.md#top), [me](Zebra-%20first-.md), "; !strings.HasPrefix(files[0].Body, want) || !strings.Contains(files[0].Body, "[x](wiki:"+b+")") {
		t.Error(files[0].Body)
	}
	if want := "Up: [a](../Zebra-%20first-.md) [c](<../deploy.md>)\n[d]: ../Deploy%20%282%29.md\n"; files[1].Body != want {
		t.Error(files[1].Body)
	}
	slices.Reverse(files) // a folder has no order
	in := ReadFiles(files, 0, rand.Text)
	if len(in.Skipped) > 0 || len(in.Pages) != 5 {
		t.Fatal(in)
	}
	again := map[string]api.WikiPage{}
	ids := map[string]string{"": ""} // new to old
	for i, p := range in.Pages {
		if _, ok := ids[p.Parent]; !ok {
			t.Error("a page comes before its parent:", p.Title)
		}
		old := Tree(pages)[i]
		ids[p.ID] = old.ID
		again[p.ID] = api.WikiPage{ID: p.ID, Parent: p.Parent, Title: p.Title, Body: p.Body, Place: float64(i)}
	}
	if draw(again) != draw(pages) {
		t.Error(draw(again))
	}
	for id, p := range again {
		body := p.Body
		for next, old := range ids {
			if next != "" {
				body = strings.ReplaceAll(body, next, old)
			}
		}
		if old := pages[ids[id]]; body != old.Body || ids[p.Parent] != old.Parent {
			t.Errorf("%s says\n%q instead of\n%q", p.Title, body, old.Body)
		}
	}
}

func TestReadFiles(t *testing.T) {
	file := func(path, body string) File { return File{Path: path, Body: body} }
	in := ReadFiles([]File{
		file("docs/setup/linux.md", "\ufeff# Linux\r\n[win](windows.md) [web](https://x.md) [no](missing.md) [abs](/etc/x.md) [up](../../b.md) [out](../../../b.md)"),
		file("docs/setup/windows.MD", "x"), file("b.md", "[dir](docs) [l](docs/setup/linux.md#a)"), file("B.markdown", ""), file("b.markdown", "twice"),
		file("1/2/3/4/5/6/7.md", ""), file("1/2/3/4/5/6/7/8.md", "deep"), file("bin.md", "a\x00"), file("big.md", strings.Repeat("x", api.MaxWikiBody+1)),
		{Path: "link.md", Problem: IsLink}, file("foxterm-wiki.json", `{"version":1,"pages":[{"path":"b.md","title":"Bee"},{"path":"docs/setup/windows.MD","title":"\n"}]}`),
	}, 1, rand.Text)
	var got []string
	titles := map[string]string{}
	for _, p := range in.Pages {
		titles[p.ID] = p.Title
		got = append(got, titles[p.Parent]+">"+p.Title)
	}
	if s := strings.Join(got, "|"); s != ">Bee|>1|1>2|2>3|3>4|4>5|5>6|6>7|>B|>docs|docs>setup|setup>windows|setup>linux" {
		t.Error(s)
	}
	var skipped []string
	for _, f := range in.Skipped {
		skipped = append(skipped, f.Path+" "+string(f.Problem))
	}
	if s := strings.Join(skipped, "|"); s != "1/2/3/4/5/6/7/8.md deep|b.markdown name|big.md large|bin.md text|link.md link" {
		t.Error(s)
	}
	for _, p := range in.Pages {
		if p.Title == "linux" {
			body := p.Body
			for id, title := range titles {
				body = strings.ReplaceAll(body, id, title)
			}
			if body != "# Linux\n[win](wiki:windows) [web](https://x.md) [no](missing.md) [abs](/etc/x.md) [up](wiki:Bee) [out](../../../b.md)" {
				t.Error(body)
			}
		}
	}
}

func TestNewer(t *testing.T) {
	got := Newer(pagesOf(api.WikiPage{ID: "1", Body: "same"}, api.WikiPage{ID: "2", Body: "new"}, api.WikiPage{ID: "3"}), pagesOf(api.WikiPage{ID: "1", Body: "same", Place: 9}, api.WikiPage{ID: "2", Body: "old"}))
	if len(got) != 2 || got["2"].Body != "new" {
		t.Error(got)
	}
}
