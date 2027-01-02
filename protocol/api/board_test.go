package api

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"slices"
	"strings"
	"testing"
)

func TestBoardLimits(t *testing.T) {
	for key, want := range map[string]bool{"SHOP": true, "AB": true, "ABCDEF": true, "A": false, "ABCDEFG": false, "shop": false, "SH-P": false, "SH1": false, "ÉÉ": false, "": false} {
		if BoardKey(key) != want {
			t.Error("key", key)
		}
	}
	for name, want := range map[string]bool{"To do": true, strings.Repeat("é", MaxBoardName): true, strings.Repeat("é", MaxBoardName+1): false, " \n": false, "": false} {
		if _, ok := BoardName(name); ok != want {
			t.Errorf("name %q", name)
		}
	}
	if s, ok := IssueBody("a\r\n" + strings.Repeat("x", MaxIssueBody-2)); !ok || len(s) != MaxIssueBody {
		t.Error("the longest text:", ok, len(s))
	}
	if _, ok := IssueBody(strings.Repeat("x", MaxIssueBody+1)); ok {
		t.Error("a text that is too long")
	}
	for s, want := range map[string]bool{"x": true, " \n ": false, "": false, strings.Repeat("x", MaxComment): true, strings.Repeat("x", MaxComment+1): false, "\x1b[31m": false} {
		if _, ok := CommentBody(s); ok != want {
			t.Errorf("comment %.10q", s)
		}
	}
	for s, want := range map[string]bool{"2027-01-31": true, "2027-02-30": false, "31-01-2027": false, "2027-1-31": false, "": false, "0001-01-01": false} {
		if IssueDue(s) != want {
			t.Error("due", s)
		}
	}
}

func TestBoardColumns(t *testing.T) {
	c := func(kind, name string) BoardColumn { return BoardColumn{ID: rand.Text(), Name: name, Kind: kind} }
	todo, done := c(ColumnTodo, " To\ndo "), c(ColumnDone, "Done")
	if got, ok := BoardColumns([]BoardColumn{todo, done}); !ok || got[0].Name != "To do" {
		t.Error(got, ok)
	}
	most := []BoardColumn{todo, done}
	for len(most) < MaxBoardColumns {
		most = append(most, c(ColumnDoing, "x"))
	}
	if _, ok := BoardColumns(most); !ok {
		t.Error("the most columns")
	}
	for name, list := range map[string][]BoardColumn{"none": nil, "one": {todo}, "no end": {todo, c(ColumnDoing, "x")}, "no start": {done, c(ColumnDoing, "x")}, "the same twice": {todo, done, done},
		"no name": {todo, done, c(ColumnDoing, " ")}, "another kind": {todo, done, c("later", "x")}, "no ID": {todo, done, {Name: "x", Kind: ColumnDoing}},
		"a limit below zero": {todo, done, {ID: rand.Text(), Name: "x", Kind: ColumnDoing, Limit: -1}}, "too many": append(slices.Clone(most), c(ColumnDoing, "x"))} {
		if _, ok := BoardColumns(list); ok {
			t.Error(name)
		}
	}
	if _, ok := BoardLabels([]BoardLabel{{ID: rand.Text(), Name: "x", Color: "url(x)"}}); ok {
		t.Error("a label with another color")
	}
}

func TestImagesIn(t *testing.T) {
	a, b := rand.Text(), rand.Text()
	text := "![one](image:" + a + ") ![two](image:" + b + ") ![again](image:" + a + ") ![no](image:short) ![no](https://x.test/image:" + a + "x)"
	if got := ImagesIn(text); !slices.Equal(got, []string{a, b}) {
		t.Error(got)
	}
}

func TestCheckImage(t *testing.T) {
	small := image.NewRGBA(image.Rect(0, 0, 3, 2))
	var p, j, g bytes.Buffer
	_, _, _ = png.Encode(&p, small), jpeg.Encode(&j, small, nil), gif.Encode(&g, small, nil)
	for want, data := range map[string][]byte{"image/png": p.Bytes(), "image/jpeg": j.Bytes()} {
		if kind, w, h, ok := CheckImage(data); !ok || kind != want || w != 3 || h != 2 {
			t.Error(want, kind, w, h, ok)
		}
	}
	// A few bytes that say that they are an image of 65000 x 65000.
	bomb := slices.Clone(p.Bytes())
	binary.BigEndian.PutUint32(bomb[16:], 65000)
	binary.BigEndian.PutUint32(bomb[20:], 65000)
	binary.BigEndian.PutUint32(bomb[29:], crc32.ChecksumIEEE(bomb[12:29]))
	for name, data := range map[string][]byte{"a bomb": bomb, "GIF": g.Bytes(), "SVG": []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`), "text": []byte("x.png"), "nothing": nil,
		"half": p.Bytes()[:20], "too large": append(slices.Clone(p.Bytes()), make([]byte, MaxImage)...)} {
		if _, _, _, ok := CheckImage(data); ok {
			t.Error(name)
		}
	}
}
