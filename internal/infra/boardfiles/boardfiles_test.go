package boardfiles

import (
	"crypto/rand"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"foxterm/internal/domain/board"
	"foxterm/protocol/api"
)

var place = board.Place{Account: "../account", Org: "../../org"}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func text(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestCopy(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	c, err := s.Load(place)
	must(t, err)
	at := time.Date(2027, 1, 2, 3, 4, 5, 6, time.UTC)
	five := 5
	shop, a, b, said, shot := rand.Text(), rand.Text(), rand.Text(), rand.Text(), rand.Text()
	write := func(last int64, ch api.BoardChanges) {
		t.Helper()
		ch.Tag, ch.Last = "tag", last
		c.Apply(ch)
		c.Checked = at
		must(t, s.Write(place, &c, ch))
	}
	write(5, api.BoardChanges{
		Boards: []api.Board{{ID: shop, Key: "SHOP", Name: "Shop", Change: 1}}, Comments: []api.Comment{{ID: said, Issue: a, Body: "x\n\"<é", Change: 4}}, Images: []api.Image{{ID: shot, Issue: a, Change: 5}},
		Issues: []api.Issue{{ID: a, Board: shop, Number: 1, Title: "A", Points: &five, Labels: []string{"x"}, Change: 2, Created: at}, {ID: b, Board: shop, Number: 2, Title: "B", Change: 3}}})
	write(6, api.BoardChanges{Issues: []api.Issue{{ID: b, Change: 6, Deleted: true}}})
	same := func(what string, last int64) {
		t.Helper()
		got, err := New(dir).Load(place)
		if err != nil || text(got) != text(c) || got.Last != last || !got.Checked.Equal(at) {
			t.Errorf("%s: %v\n%s\n%s", what, err, text(got), text(c))
		}
	}
	same("read again", 6)
	if len(c.Issues) != 1 || len(c.Comments) != 1 || !reflect.DeepEqual(c.Issues[a].Points, &five) {
		t.Error(text(c))
	}

	// The computer was turned off in the middle of a line. The server is asked for that again.
	file := s.dir(place, "copy")
	whole, err := os.ReadFile(file)
	must(t, err)
	must(t, os.WriteFile(file, append(whole, `{"format":1,"changes":{"last":9,"iss`...), 0o600))
	same("half of a line", 6)
	if now, _ := os.ReadFile(file); len(now) != len(whole) {
		t.Error("the half is still there")
	}
	c, err = s.Load(place)
	must(t, err)
	write(7, api.BoardChanges{Issues: []api.Issue{{ID: b, Board: shop, Title: "Back", Change: 7}}})
	same("after that", 7)

	// It does not grow for ever.
	long := strings.Repeat("x", 30_000)
	for n := range int64(100) {
		write(8+n, api.BoardChanges{Issues: []api.Issue{{ID: b, Board: shop, Title: "Back", Body: long, Change: 8 + n}}})
	}
	if f, err := os.Stat(file); err != nil || f.Size() > 2<<20 {
		t.Error("it has", f.Size(), err)
	}
	same("written anew", 107)

	// Nonsense, and a copy of another version, are as good as none.
	for what, body := range map[string]string{"nonsense": "x", "another version": strings.Replace(string(whole), `"format":1`, `"format":0`, 1)} {
		must(t, os.WriteFile(file, []byte(body), 0o600))
		if got, err := New(dir).Load(place); err != nil || got.Last != 0 || got.Tag != "" || len(got.Issues) != 0 {
			t.Error(what, text(got), err)
		}
	}

	// What was set aside comes together.
	must(t, os.WriteFile(file, whole, 0o600))
	must(t, s.SetAside(place))
	must(t, s.SetAside(place)) // there is none
	if got, err := s.Load(place); err != nil || len(got.Issues) != 0 {
		t.Error(text(got), err)
	}
	if old, err := s.Old(place); err != nil || old.Issues[a].Title != "A" || old.Comments[said].Body == "" {
		t.Error(text(old), err)
	}
	must(t, s.DropOld(place))
	if old, err := s.Old(place); err != nil || len(old.Issues) != 0 {
		t.Error(text(old), err)
	}
}

func TestDraftsAndImages(t *testing.T) {
	dir := t.TempDir()
	s := New(filepath.Join(dir, "boards"))
	issue, a, b := rand.Text(), rand.Text(), rand.Text()
	d := board.Draft{Kind: board.DraftComment, On: issue, Body: "x"}
	must(t, s.WriteDraft(place, d))
	for _, bad := range []board.Draft{{Kind: "x", On: issue}, {Kind: board.DraftText, On: "../../x"}} {
		if s.WriteDraft(place, bad) == nil {
			t.Error("it wrote", bad)
		}
	}
	if got, err := s.Drafts(place); err != nil || len(got) != 1 || got[d.Name()] != d {
		t.Error(got, err)
	}
	must(t, s.RemoveDraft(place, d.Name()))
	must(t, s.RemoveDraft(place, d.Name()))
	if got, err := s.Drafts(place); err != nil || len(got) != 0 {
		t.Error(got, err)
	}

	must(t, s.Wait(place, a, []byte("a")))
	must(t, s.Wait(place, b, []byte("b")))
	if s.Wait(place, "../x", nil) == nil || s.WriteImage(place, "../x", nil) == nil {
		t.Error("it wrote somewhere else")
	}
	must(t, s.Arrived(place, a))
	must(t, s.Arrived(place, a))
	must(t, s.Tidy(place, time.Now().Add(time.Hour), func(id string) bool { return id == b }))
	if x, err := s.Waiting(place, a); x != nil || err != nil {
		t.Error(x, err)
	}
	for id, want := range map[string]string{a: "a", b: "b", rand.Text(): "", "../copy": ""} {
		if x, err := s.Image(place, id); string(x) != want || err != nil {
			t.Error(id, x, err)
		}
	}
	must(t, s.Tidy(place, time.Now().Add(time.Hour), func(id string) bool { return false }))
	must(t, s.RemoveImage(place, a))
	for _, id := range []string{a, b} {
		if x, _ := s.Image(place, id); x != nil {
			t.Error(id, "is still there")
		}
	}

	// The oldest go first.
	old := t.TempDir()
	for n, name := range []string{"old", "new", "keep"} {
		must(t, os.WriteFile(filepath.Join(old, name), make([]byte, 10), 0o600))
		must(t, os.Chtimes(filepath.Join(old, name), time.Time{}, time.Unix(int64(100-n%2*50), 0))) // keep is as old as old
	}
	must(t, shorten(old, "keep", 20))
	if _, err := os.Stat(filepath.Join(old, "new")); !missing(err) {
		t.Error("the oldest is there", err)
	}
	must(t, shorten(old, "keep", 1))
	if _, err := os.Stat(filepath.Join(old, "keep")); err != nil {
		t.Error(err)
	}

	// Somebody who leaves leaves nothing.
	other := board.Place{Account: place.Account, Org: "other"}
	must(t, s.WriteDraft(place, d))
	must(t, s.WriteDraft(other, d))
	must(t, s.Keep(place.Account, other.Org))
	if got, _ := s.Drafts(place); len(got) != 0 {
		t.Error("it is still there")
	}
	must(t, s.Rename(place.Account, "next"))
	if got, _ := s.Drafts(board.Place{Account: "next", Org: "other"}); len(got) != 1 {
		t.Error("it did not move")
	}
	must(t, s.Only())
	if list, _ := os.ReadDir(filepath.Join(dir, "boards")); len(list) != 0 {
		t.Error(list)
	}
}

func TestFolders(t *testing.T) {
	in := t.TempDir()
	for _, want := range []string{"SHOP", "SHOP (2)"} {
		f, err := Folders{}.Make(in, "SHOP")
		must(t, err)
		must(t, f.Write("images/a.png", []byte("x")))
		if f.Write("../x", nil) == nil || f.Write("images/a.png", nil) == nil {
			t.Error("it wrote something that it should not")
		}
		must(t, f.Close())
		if f.Path() != filepath.Join(in, want) {
			t.Error(f.Path())
		}
	}
}
