package wikifiles

import (
	"crypto/rand"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"foxterm/internal/domain/wiki"
	"foxterm/protocol/api"
)

var (
	_ wiki.Store   = Store("")
	_ wiki.Folders = Folders{}
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func load(t *testing.T, s Store, p wiki.Place) wiki.Copy {
	t.Helper()
	c, err := s.Load(p)
	must(t, err)
	return c
}

func TestStore(t *testing.T) {
	s := Store(filepath.Join(t.TempDir(), "wiki"))
	p := wiki.Place{Account: "../me", Org: "/acme"}
	other := wiki.Place{Account: "../me", Org: "b"}
	one, two := api.WikiPage{ID: rand.Text(), Title: "One", Body: "é", Change: 1}, api.WikiPage{ID: rand.Text(), Title: "Two", Change: 2}
	if c := load(t, s, p); len(c.Pages) != 0 || c.Tag != "" {
		t.Error(c)
	}
	c := wiki.Copy{Tag: "t", Last: 2, Checked: time.Now().Round(0).UTC(), Pages: map[string]api.WikiPage{one.ID: one, two.ID: two}}
	must(t, s.Write(p, c, []api.WikiPage{one, two}))
	must(t, s.Write(other, wiki.Copy{Pages: map[string]api.WikiPage{one.ID: one}}, []api.WikiPage{one}))
	if got := load(t, s, p); !reflect.DeepEqual(got, c) {
		t.Errorf("%v instead of %v", got, c)
	}
	if runtime.GOOS != "windows" {
		must(t, filepath.WalkDir(string(s), func(path string, d os.DirEntry, err error) error {
			if info, err := os.Stat(path); err != nil || info.Mode().Perm()&0o077 != 0 {
				t.Error("others can read", path, err)
			}
			return err
		}))
	}
	delete(c.Pages, one.ID)
	c.Last = 3
	must(t, s.Write(p, c, []api.WikiPage{{ID: one.ID, Deleted: true}}))
	if got := load(t, s, p); !reflect.DeepEqual(got, c) {
		t.Error(got)
	}
	if err := s.Write(p, c, []api.WikiPage{{ID: "../../../../x"}}); err == nil {
		t.Error("a page can be anywhere")
	}

	must(t, s.WriteDraft(p, wiki.Draft{Page: two.ID, Base: 1, Body: "mine"}))
	if err := s.WriteDraft(p, wiki.Draft{Page: "../x"}); err == nil {
		t.Error("a draft can be anywhere")
	}
	if d, err := s.Drafts(p); err != nil || len(d) != 1 || d[two.ID].Body != "mine" {
		t.Error(d, err)
	}

	// The server was restored, twice.
	for range 2 {
		must(t, s.SetAside(p))
		if got := load(t, s, p); len(got.Pages) != 0 || got.Tag != "" {
			t.Error(got)
		}
		must(t, s.Write(p, wiki.Copy{Tag: "u", Pages: map[string]api.WikiPage{one.ID: one}}, []api.WikiPage{one}))
	}
	if old, err := s.Old(p); err != nil || len(old) != 2 {
		t.Error(old, err)
	}
	must(t, s.DropOld(p))
	if old, err := s.Old(p); err != nil || len(old) != 0 {
		t.Error(old, err)
	}

	must(t, s.Rename("../me", "next"))
	p.Account, other.Account = "next", "next"
	if d, err := s.Drafts(p); err != nil || len(d) != 1 || len(load(t, s, p).Pages) != 1 {
		t.Error(d, err)
	}
	must(t, s.Keep("next", p.Org))
	if len(load(t, s, p).Pages) != 1 || len(load(t, s, other).Pages) != 0 {
		t.Error("the wrong one was kept")
	}
	must(t, s.RemoveDraft(p, two.ID))
	must(t, s.RemoveDraft(p, two.ID))
	must(t, s.Only("somebody else"))
	if list, err := os.ReadDir(string(s)); err != nil || len(list) != 0 {
		t.Error(list, err)
	}
}

// A copy that is broken is asked for again as a whole, so that no deleted page comes back.
func TestBrokenCopy(t *testing.T) {
	for name, damage := range map[string]func(dir, page string) error{
		"an empty page":  func(dir, page string) error { return os.WriteFile(filepath.Join(dir, "pages", page), nil, 0o600) },
		"a missing page": func(dir, page string) error { return os.Remove(filepath.Join(dir, "pages", page)) },
		"a page more": func(dir, page string) error {
			id := rand.Text()
			return os.WriteFile(filepath.Join(dir, "pages", id), []byte(`{"id":"`+id+`"}`), 0o600)
		},
		"no index": func(dir, _ string) error { return os.Remove(filepath.Join(dir, "index.json")) },
		"half an index": func(dir, _ string) error {
			return os.WriteFile(filepath.Join(dir, "index.json"), []byte(`{"tag`), 0o600)
		},
	} {
		s, p := Store(t.TempDir()), wiki.Place{Account: "a", Org: "b"}
		one := api.WikiPage{ID: rand.Text()}
		must(t, s.Write(p, wiki.Copy{Tag: "t", Last: 1, Pages: map[string]api.WikiPage{one.ID: one}}, []api.WikiPage{one}))
		must(t, damage(s.dir(p), one.ID))
		if c := load(t, s, p); c.Tag != "" || c.Last != 0 || len(c.Pages) != 0 {
			t.Error(name, c)
		}
		if list, _ := os.ReadDir(s.dir(p, "pages")); len(list) != 0 {
			t.Error(name, "left something")
		}
	}
}

func TestFolders(t *testing.T) {
	dir := t.TempDir()
	files := []wiki.File{{Path: "A.md", Body: "a"}, {Path: "A/B.md", Body: "b"}, {Path: wiki.Manifest, Body: "{}"}}
	first, err := Folders{}.Write(dir, "Wiki: Acme", files)
	must(t, err)
	second, err := Folders{}.Write(dir, "Wiki: Acme", files)
	must(t, err)
	if filepath.Base(first) != "Wiki- Acme" || filepath.Base(second) != "Wiki- Acme (2)" {
		t.Error(first, second)
	}
	if _, err := (Folders{}).Write(dir, "x", []wiki.File{{Path: "../evil.md"}}); err == nil {
		t.Error("a file can be anywhere")
	}
	for name, body := range map[string]string{".git/x.md": "", ".hidden.md": "", "photo.png": "", "big.md": strings.Repeat("x", api.MaxWikiBody+9), "UPPER.MD": "u"} {
		must(t, os.MkdirAll(filepath.Dir(filepath.Join(first, name)), 0o755))
		must(t, os.WriteFile(filepath.Join(first, name), []byte(body), 0o644))
	}
	want := []string{"A.md  a", "A/B.md  b", "UPPER.MD  u", "big.md large ", "foxterm-wiki.json  {}"}
	if runtime.GOOS != "windows" {
		must(t, os.WriteFile(filepath.Join(dir, "secret"), []byte("secret"), 0o644))
		must(t, os.Symlink(filepath.Join(dir, "secret"), filepath.Join(first, "link.md")))
		must(t, os.Symlink(dir, filepath.Join(first, "up")))
		want = append(want, "link.md link ")
	}
	got, others, err := Folders{}.Read(first)
	must(t, err)
	var list []string
	for _, f := range got {
		list = append(list, f.Path+" "+string(f.Problem)+" "+f.Body)
	}
	slices.Sort(list)
	slices.Sort(want)
	if !slices.Equal(list, want) || others < 2 {
		t.Errorf("%q, %d", list, others)
	}
}
