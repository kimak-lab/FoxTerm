package checks

import (
	"strings"
	"testing"
)

func TestTidy(t *testing.T) {
	for _, c := range []struct {
		in, want Settings
		ok       bool
	}{
		{Settings{}, Settings{}, true},
		{Settings{Command: "  ", Minutes: 9}, Settings{}, true},
		{Settings{Command: " npm test "}, Settings{"npm test", DefaultMinutes}, true},
		{Settings{Command: "npm test", Minutes: 60}, Settings{"npm test", 60}, true},
		{Settings{Command: "npm test", Minutes: 61}, Settings{}, false},
		{Settings{Command: "npm test", Minutes: -1}, Settings{}, false},
		{Settings{Command: "npm test\nrm x"}, Settings{}, false},
		{Settings{Command: "npm \u202etest"}, Settings{}, false},
	} {
		got, err := c.in.Tidy()
		if (err == nil) != c.ok || c.ok && got != c.want {
			t.Errorf("%+v: %+v, %v", c.in, got, err)
		}
	}
}

func TestClean(t *testing.T) {
	for in, want := range map[string]string{
		"a\r\nb\n":           "a\nb\n",
		"\x1b[31mred\x1b[0m": "red",
		"\x1b]0;title\x07ok": "ok",
		"\x1b]8;;http://x\x1b\\link\x1b]8;;\x1b\\": "link",
		" 1%\r 50%\r100%\ndone":                    "100%\ndone",
		"tab\there\x00\x08":                        "tab\there",
		"bad \xff byte":                            "bad \ufffd byte",
		"a\u202eb":                                 "ab",
	} {
		if got := Clean([]byte(in)); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
	if got := Clean([]byte(strings.Repeat("é", 3))[1:]); !strings.HasSuffix(got, "éé") {
		t.Errorf("a character that is cut in two: %q", got)
	}
}
