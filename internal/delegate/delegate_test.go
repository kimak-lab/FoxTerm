package delegate

import (
	"regexp"
	"testing"
)

func TestAddress(t *testing.T) {
	for _, name := range []string{"desktop:shop/api", "my-pc:a/b"} {
		if a, err := ParseAddress(name); err != nil || a.String() != name {
			t.Errorf("%q: %+v %v", name, a, err)
		}
	}
	for _, name := range []string{"", "shop/api", "desktop:shop", "desktop:/api", ":shop/api", "desktop:shop/", "desktop:shop/api/x", "a:b:c/d", "a:b/c:d",
		"Desktop:shop/api", "desktop:shop/api\n", "desktop:../api"} {
		if a, err := ParseAddress(name); err == nil {
			t.Errorf("%q: %+v", name, a)
		}
	}
}

func TestComputerName(t *testing.T) {
	valid := regexp.MustCompile(ComputerPattern)
	for name, want := range map[string]string{
		"Desktop": "desktop", " My PC (2) ": "my-pc-2", "büro": "b-ro", "工作": "computer", "---": "computer", "a:b/c": "a-b-c",
	} {
		if got := ComputerName(name); got != want || !valid.MatchString(got) {
			t.Errorf("%q: %q", name, got)
		}
	}
}

func TestClean(t *testing.T) {
	for text, want := range map[string]string{
		"a\tb\nc é 👩‍💻":               "a\tb\nc é 👩‍💻",
		"a\x1b[31mb\r\x00\x07\u009bc": "a[31mbc",
		"\u202eabc\u2066\u200b\ufeff": "abc",
		"a\U000e0041\U000e007fb":      "ab",
		"a\u2028b\xffc":               "a\nbc",
		"a\u200db\u200cc\ufe0fd":      "abcd",
		"a\u034f\u115f\u3164\ufe00b":  "ab",
		"می\u200cخواهم ❤️\u200d🔥":     "می\u200cخواهم ❤️\u200d🔥",
	} {
		if got := Clean(text); got != want {
			t.Errorf("%q: %q, not %q", text, got, want)
		}
	}
	if text, cut := End("añb", 2); text != "ñb" || !cut {
		t.Error(text, cut)
	}
	if text, cut := End("añ", 2); text != "añ" || cut {
		t.Error(text, cut)
	}
}
