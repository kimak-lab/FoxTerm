package comments

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"foxterm/internal/domain/shared"
	"foxterm/internal/infra/storage"
)

var (
	ownerA = shared.Author{Person: "owner", Device: "a", DeviceName: "Laptop"}
	guest  = shared.Author{Person: "rani", Name: "Rani", Device: "r", DeviceName: "Rani's PC"}
)

func at(project, terminal string) shared.Where {
	return func() (shared.CommentKey, error) { return shared.CommentKey{Project: project, Terminal: terminal}, nil }
}

func list(t *testing.T, c *Store, where shared.Where) []shared.Thread {
	t.Helper()
	threads, err := c.List(where)
	if err != nil {
		t.Fatal(err)
	}
	return threads
}

func add(t *testing.T, c *Store, where shared.Where, thread, quote, text string, by shared.Author) {
	t.Helper()
	if err := c.Add(where, thread, quote, text, by); err != nil {
		t.Fatal(err)
	}
}

func TestCommentsAreKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app", "comments.json")
	c := Open(storage.At(path))
	api, web := at("p", "api"), at("p", "web")
	if got := list(t, c, api); len(got) != 0 {
		t.Fatal(got)
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("a file without comments")
	}
	add(t, c, api, "", "\n  total := 0\n", " <b>Why?</b>\r\nhttps://example.com ", guest)
	first := list(t, c, api)[0]
	if first.Quote != "  total := 0" || first.Comments[0].Text != "<b>Why?</b>\nhttps://example.com" || first.Comments[0].Author != guest {
		t.Fatalf("%+v", first)
	}
	add(t, c, api, first.ID, "a reply has no quote", "Because.", ownerA)
	add(t, c, api, "", "", "About the session.", ownerA)
	add(t, c, web, "", "", "Other terminal.", ownerA)
	open, version := c.Count(shared.CommentKey{Project: "p", Terminal: "api"})
	if open != 2 || version == 0 {
		t.Fatal(open, version)
	}
	if changed, err := c.Resolve(api, first.ID, true, ownerA); err != nil || !changed {
		t.Fatal(changed, err)
	}
	if changed, err := c.Resolve(api, first.ID, true, ownerA); err != nil || changed {
		t.Fatal(changed, err)
	}
	if open, next := c.Count(shared.CommentKey{Project: "p", Terminal: "api"}); open != 1 || next == version {
		t.Fatal(open, next)
	}

	again := Open(storage.At(path))
	got := list(t, again, api)
	if len(got) != 2 || !got[0].Resolved || got[0].ResolvedBy == nil || len(got[0].Comments) != 2 || got[0].Comments[1].Text != "Because." || got[0].Comments[0].At.IsZero() {
		t.Fatalf("%+v", got)
	}
	if open, version := again.Count(shared.CommentKey{Project: "p", Terminal: "web"}); open != 1 || version == 0 {
		t.Fatal(open, version)
	}
	if st, err := os.Stat(path); err != nil || runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Fatal(st.Mode(), err)
	}
	if st, err := os.Stat(filepath.Dir(path)); err != nil || runtime.GOOS != "windows" && st.Mode().Perm() != 0o700 {
		t.Fatal(st.Mode(), err)
	}
}

func TestDeleteComments(t *testing.T) {
	c := Open(nil)
	api := at("p", "api")
	add(t, c, api, "", "quote", "Mine", guest)
	thread := list(t, c, api)[0]
	add(t, c, api, thread.ID, "", "Yours", ownerA)
	thread = list(t, c, api)[0]
	mine, yours := thread.Comments[0].ID, thread.Comments[1].ID

	if err := c.Delete(api, thread.ID, yours, guest, false); !errors.Is(err, shared.ErrNotYours) {
		t.Fatal(err)
	}
	// The first one has a reply, which stays.
	if err := c.Delete(api, thread.ID, mine, guest, false); err != nil {
		t.Fatal(err)
	}
	left := list(t, c, api)[0]
	if left.Quote != "" || !left.Comments[0].Deleted || left.Comments[0].Text != "" || left.Comments[1].Text != "Yours" {
		t.Fatalf("%+v", left)
	}
	if err := c.Delete(api, thread.ID, mine, guest, false); !errors.Is(err, shared.ErrNoComment) {
		t.Fatal(err)
	}
	if err := c.Delete(api, thread.ID, yours, ownerA, true); err != nil {
		t.Fatal(err)
	}
	if got := list(t, c, api); len(got) != 0 {
		t.Fatal(got)
	}
	if _, version := c.Count(shared.CommentKey{Project: "p", Terminal: "api"}); version != 0 {
		t.Fatal(version)
	}

	// The owner can delete the comments of others.
	add(t, c, api, "", "", "Again", guest)
	thread = list(t, c, api)[0]
	if err := c.Delete(api, thread.ID, thread.Comments[0].ID, ownerA, true); err != nil {
		t.Fatal(err)
	}
	for _, err := range []error{
		c.Delete(api, thread.ID, "x", ownerA, true), c.Add(api, thread.ID, "", "late", guest),
	} {
		if !errors.Is(err, shared.ErrNoComment) {
			t.Error(err)
		}
	}
	if _, err := c.Resolve(api, thread.ID, true, ownerA); !errors.Is(err, shared.ErrNoComment) {
		t.Error(err)
	}
}

func TestCommentsFollowTheirTerminalAndProject(t *testing.T) {
	path := filepath.Join(t.TempDir(), "comments.json")
	c := Open(storage.At(path))
	add(t, c, at("p", "old"), "", "", "of a closed terminal", ownerA)
	add(t, c, at("p", "api"), "", "", "first", ownerA)
	add(t, c, at("other", "api"), "", "", "elsewhere", ownerA)
	if err := c.Rename("p", "api", "web"); err != nil {
		t.Fatal(err)
	}
	if len(list(t, c, at("p", "api"))) != 0 || len(list(t, c, at("p", "web"))) != 1 {
		t.Fatal("not renamed")
	}
	// Onto a name with comments, both are shown, the oldest first.
	if err := c.Rename("p", "web", "old"); err != nil {
		t.Fatal(err)
	}
	got := list(t, c, at("p", "old"))
	if len(got) != 2 || got[0].Comments[0].Text != "of a closed terminal" || got[1].Comments[0].Text != "first" {
		t.Fatalf("%+v", got)
	}
	terminals, err := c.RemoveProject("p")
	if err != nil || len(terminals) != 1 || terminals[0] != "old" {
		t.Fatal(terminals, err)
	}
	again := Open(storage.At(path))
	if len(list(t, again, at("p", "old"))) != 0 || len(list(t, again, at("other", "api"))) != 1 {
		t.Fatal("wrong comments are left")
	}
}

func TestCommentLimits(t *testing.T) {
	c := Open(nil)
	where := at("p", "api")
	long := strings.Repeat("é", shared.MaxCommentRunes)
	add(t, c, where, "", strings.Repeat("q", shared.MaxQuoteRunes), long, guest)
	for _, bad := range [][2]string{{"", ""}, {"", " \n "}, {"", long + "x"}, {strings.Repeat("q", shared.MaxQuoteRunes+1), "x"}} {
		if err := c.Add(where, "", bad[0], bad[1], guest); !errors.Is(err, shared.ErrCommentSize) {
			t.Error(len(bad[0]), len(bad[1]), err)
		}
	}

	c = Open(nil)
	for i := range maxPerPerson {
		add(t, c, at("p", string(rune('a'+i/maxPerTerminal))), "", "", "x", guest)
	}
	if err := c.Add(at("p", "z"), "", "", "x", guest); !errors.Is(err, errManyOfPerson) {
		t.Fatal(err)
	}
	add(t, c, at("p", "z"), "", "", "x", ownerA) // the limit is per person
	for range maxPerTerminal - 1 {
		add(t, c, at("p", "z"), "", "", "x", ownerA)
	}
	if err := c.Add(at("p", "z"), "", "", "x", ownerA); !errors.Is(err, errManyOfTerminal) {
		t.Fatal(err)
	}

	c = Open(nil)
	var err error
	for range maxPerTerminal {
		if err = c.Add(where, "", "", long, guest); err != nil {
			break
		}
	}
	if !errors.Is(err, errManyOfTerminal) {
		t.Fatal(err)
	}
	for i := 1; ; i++ {
		if err = c.Add(at("p", string(rune('a'+i/10))), "", "", long, shared.Author{Person: string(rune('a' + i%5))}); errors.Is(err, errManyComments) {
			break
		}
		if i > 2000 {
			t.Fatal("no limit for all", err)
		}
	}
}

func TestCommentFileThatCannotBeUsed(t *testing.T) {
	folder := t.TempDir()
	path := filepath.Join(folder, "comments.json")
	if err := os.WriteFile(path, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := Open(storage.At(path))
	add(t, c, at("p", "api"), "", "", "new", ownerA)
	if body, err := os.ReadFile(path + ".corrupt"); err != nil || string(body) != "{broken" {
		t.Fatal(string(body), err)
	}
	// Nothing is kept that could not be saved.
	blocked := filepath.Join(folder, "blocked")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	c = Open(nil)
	c.file, c.loaded = storage.At(filepath.Join(blocked, "comments.json")), true
	if err := c.Add(at("p", "api"), "", "", "lost", ownerA); err == nil {
		t.Fatal("saved")
	}
	if len(list(t, c, at("p", "api"))) != 0 {
		t.Fatal("kept without being saved")
	}
}
