package screen

import (
	"slices"
	"testing"
)

func TestKindsOf(t *testing.T) {
	yes, no := func() bool { return true }, func() bool { return false }
	for _, c := range []struct {
		types []string
		files func() bool
		want  []ClipKind
	}{
		{[]string{"text/html", "text/plain", "text/plain;charset=utf-8", "UTF8_STRING"}, no, []ClipKind{ClipText}},
		{[]string{"image/png", "image/bmp", "text/html"}, no, []ClipKind{ClipImage}},
		{[]string{"text/uri-list", "text/plain;charset=utf-8"}, yes, []ClipKind{ClipFiles}},
		{[]string{"text/uri-list", "text/plain;charset=UTF-8"}, no, []ClipKind{ClipText}},
		{[]string{"text/plain", secretType}, no, []ClipKind{}},
		{[]string{"application/x-thing"}, no, []ClipKind{}},
		{nil, no, []ClipKind{}},
	} {
		if got := KindsOf(c.types, c.files); !slices.Equal(got, c.want) || got == nil {
			t.Errorf("%q: %q, want %q", c.types, got, c.want)
		}
	}
	if got := CleanKinds([]string{"image", "video", "text", "text"}); !slices.Equal(got, []ClipKind{ClipText, ClipImage}) {
		t.Errorf("%q", got)
	}
	if got := TypeOf(ClipText, []string{"text/plain", "text/plain;charset=UTF-8"}); got != "text/plain;charset=UTF-8" {
		t.Error(got)
	}
	if TypeOf(ClipImage, []string{"text/plain"}) != "" || KindOf("text/html") != "" {
		t.Error("a type that is not there")
	}
	if !HasFiles([]byte("# x\r\nfile:///a\r\n")) || HasFiles([]byte("https://example.com\r\n")) || HasFiles(nil) {
		t.Error("HasFiles")
	}
}
