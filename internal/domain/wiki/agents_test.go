package wiki

import (
	"fmt"
	"strings"
	"testing"

	"foxterm/protocol/api"
)

func outline(lines []Line, all int) string {
	out := fmt.Sprint(all, ":")
	for _, l := range lines {
		out += " " + strings.Repeat("-", l.Depth) + l.Title
		if l.Hidden > 0 {
			out += fmt.Sprintf("(%d)", l.Hidden)
		}
	}
	return out
}

func TestOutline(t *testing.T) {
	pages := map[string]api.WikiPage{}
	add := func(id, parent string) {
		pages[id] = api.WikiPage{ID: id, Parent: parent, Title: id, Place: float64(len(pages))}
	}
	for _, x := range [][2]string{{"a", ""}, {"a1", "a"}, {"a11", "a1"}, {"a12", "a1"}, {"a2", "a"}, {"b", ""}, {"c", ""}, {"c1", "c"}} {
		add(x[0], x[1])
	}
	for _, c := range []struct {
		below string
		most  int
		want  string
	}{
		{"", 8, "8: a -a1 --a11 --a12 -a2 b c -c1"},
		{"", 7, "8: a -a1(2) -a2 b c -c1"},
		{"", 5, "8: a(4) b c(1)"},
		{"", 2, "8: a(4) b"},
		{"a", 9, "4: a1 -a11 -a12 a2"},
		{"a", 2, "4: a1(2) a2"},
		{"b", 9, "0:"},
		{"x", 9, "0:"},
	} {
		if got := outline(Outline(pages, c.below, c.most)); got != c.want {
			t.Errorf("below %q, at most %d: %s, not %s", c.below, c.most, got, c.want)
		}
	}
	// A server that is broken can send a circle.
	pages["a"] = api.WikiPage{ID: "a", Parent: "a11", Title: "a"}
	if lines, all := Outline(pages, "", 20); all != 8 || len(lines) != 8 {
		t.Error(outline(lines, all))
	}
}

func TestSearchBelow(t *testing.T) {
	var x Index
	pages := map[string]api.WikiPage{}
	for id, parent := range map[string]string{"a": "", "a1": "a", "a11": "a1", "b": ""} {
		pages[id] = api.WikiPage{ID: id, Parent: parent, Title: id, Body: "deploy"}
		x.Set(pages[id])
	}
	var got []string
	for _, h := range x.Search(pages, "deploy", "a", 10) {
		got = append(got, h.ID)
	}
	if fmt.Sprint(got) != "[a1 a11]" {
		t.Error(got)
	}
}

func TestPart(t *testing.T) {
	text := "first line\nsecond ü line\nthird"
	for _, most := range []int{4, 8, 12, 20, 100} {
		var got string
		for at, n := 0, 0; ; n++ {
			part, next := Part(text, at, most)
			if len(part) > most || n > 20 {
				t.Fatal(most, part)
			}
			got += part
			if at = next; next == 0 {
				break
			}
		}
		if got != text {
			t.Errorf("%d: %q", most, got)
		}
	}
	if part, next := Part(text, 0, 15); part != "first line\n" || next != 11 {
		t.Errorf("%q %d", part, next)
	}
	if part, _ := Part(text, 999, 15); part != "" {
		t.Errorf("%q", part)
	}
}

func TestApply(t *testing.T) {
	for _, c := range []struct {
		edits []Edit
		want  string
	}{
		{[]Edit{{"two", "2"}, {"2\nthree", "3"}}, "one\n3\none"},
		{[]Edit{{"one\r\ntwo", "x"}}, "x\nthree\none"},
		{[]Edit{{"two\n", ""}}, "one\nthree\none"},
		{[]Edit{{"one", "x"}}, "more than once"},
		{[]Edit{{"four", "x"}}, "not in the page"},
		{[]Edit{{"", "x"}}, "no old text"},
		{nil, "nothing to change"},
	} {
		got, err := Apply("one\ntwo\nthree\none", c.edits)
		if err != nil {
			got = err.Error()
		}
		if got != c.want && (err == nil || !strings.Contains(got, c.want)) {
			t.Errorf("%q: %q", c.edits, got)
		}
	}
}

func TestAgentName(t *testing.T) {
	for program, want := range map[string]string{
		"claude-code": "claude", "codex-mcp-client": "codex", "Some Tool v2!": "some-tool-v2", "": "", "日本": "", strings.Repeat("ab ", 30): "ab-ab-ab-ab-ab-ab-ab-ab-ab-ab-ab-ab-ab-a",
	} {
		if got := AgentName(program); got != want || got != "" && !api.WikiAgent(got) {
			t.Errorf("%q: %q", program, got)
		}
	}
}
