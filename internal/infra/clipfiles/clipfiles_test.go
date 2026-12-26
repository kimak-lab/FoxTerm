package clipfiles

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"foxterm/internal/domain/screen"
)

var _ screen.ClipFileSystem = (*System)(nil)

func list(paths ...string) []byte {
	var b strings.Builder
	for _, p := range paths {
		p = filepath.ToSlash(p)
		if !strings.HasPrefix(p, "/") {
			p = "/" + p
		}
		b.WriteString((&url.URL{Scheme: "file", Path: p}).String() + "\r\n")
	}
	return []byte(b.String())
}

func put(t *testing.T, file, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// tree returns the files in a folder with their contents, and the folders with "/".
func tree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(at string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		in, _ := filepath.Rel(root, at)
		if d.IsDir() {
			out[filepath.ToSlash(in)+"/"] = ""
			return nil
		}
		b, err := os.ReadFile(at)
		out[filepath.ToSlash(in)] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	delete(out, "./")
	return out
}

func left(t *testing.T, s *System) int {
	t.Helper()
	l, err := os.ReadDir(s.folder)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return len(l)
}

func TestRoundTrip(t *testing.T) {
	from, s := t.TempDir(), New(filepath.Join(t.TempDir(), "clipboard"))
	big := strings.Repeat("0123456789", 50_000)
	put(t, filepath.Join(from, "ein Name mit ümlaut.txt"), "hello")
	put(t, filepath.Join(from, "folder", "deep", "er", "big"), big)
	put(t, filepath.Join(from, "folder", "empty"), "")
	put(t, filepath.Join(from, "other", "empty"), "another one")
	if err := os.MkdirAll(filepath.Join(from, "folder", "nothing in it"), 0o755); err != nil {
		t.Fatal(err)
	}
	skipped := 0
	if runtime.GOOS != "windows" {
		if err := os.Symlink("/etc/passwd", filepath.Join(from, "folder", "link")); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(filepath.Join(from, "other", "empty"), 0o755); err != nil {
			t.Fatal(err)
		}
		skipped = 1
	}
	old := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(from, "folder", "empty"), old, old); err != nil {
		t.Fatal(err)
	}
	sent := append([]byte("# a comment\r\nhttps://example.com/x\r\nfile://elsewhere/etc/passwd\r\n"),
		list(filepath.Join(from, "ein Name mit ümlaut.txt"), filepath.Join(from, "folder"), filepath.Join(from, "folder", "empty"), filepath.Join(from, "other", "empty"))...)
	pack, err := s.Pack(t.Context(), sent)
	if err != nil {
		t.Fatal(err)
	}
	if pack.Count != 5 || pack.Size != int64(5+len(big)+11) || pack.Skipped != skipped {
		t.Errorf("%+v", pack)
	}
	var b bytes.Buffer
	if err := pack.Write(t.Context(), &b); err != nil {
		t.Fatal(err)
	}
	got, err := s.Unpack(t.Context(), &b, pack.Size)
	if err != nil {
		t.Fatal(err)
	}
	places := paths(got)
	if len(places) != 4 || !strings.HasPrefix(places[0], s.folder) {
		t.Fatalf("%q", places)
	}
	folder := filepath.Dir(places[0])
	want := map[string]string{"ein Name mit ümlaut.txt": "hello", "folder/": "", "folder/deep/": "", "folder/deep/er/": "", "folder/deep/er/big": big,
		"folder/empty": "", "folder/nothing in it/": "", "empty": "", "empty (2)": "another one"}
	have := tree(t, folder)
	for name, text := range want {
		if got, ok := have[name]; !ok || got != text {
			t.Errorf("%s: %t, %d bytes", name, ok, len(got))
		}
	}
	if len(have) != len(want) {
		t.Errorf("%d files and folders, want %d", len(have), len(want))
	}
	if info, err := os.Stat(filepath.Join(folder, "folder", "empty")); err != nil || !info.ModTime().Equal(old) {
		t.Error(info.ModTime(), err)
	}
	if runtime.GOOS != "windows" {
		for name, mode := range map[string]fs.FileMode{"": 0o700, "folder": 0o700, "folder/empty": 0o600, "empty (2)": 0o700} {
			if info, err := os.Stat(filepath.Join(folder, name)); err != nil || info.Mode().Perm() != mode {
				t.Errorf("%q: %v %v", name, info.Mode(), err)
			}
		}
	}
}

type file struct {
	tar.Header
	text string
}

func archive(t *testing.T, files ...file) []byte {
	t.Helper()
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	for _, f := range files {
		h := f.Header
		if h.Typeflag == 0 {
			h.Typeflag = tar.TypeReg
		}
		h.Size, h.Mode = int64(len(f.text)), 0o777
		if err := w.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(f.text))
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestHostileArchives(t *testing.T) {
	outside := t.TempDir()
	put(t, filepath.Join(outside, "x"), "safe")
	named := func(name string) file { return file{tar.Header{Name: name}, "evil"} }
	for name, files := range map[string][]file{
		"up":             {named("../x")},
		"up later":       {named("a/../../x")},
		"absolute":       {named(filepath.ToSlash(filepath.Join(outside, "x")))},
		"dots":           {named("a/./x")},
		"control":        {named("a\nb")},
		"escape":         {named("a\x1b[31mb")},
		"backslash":      {named(`..\x`)},
		"empty":          {file{tar.Header{Name: "/", Typeflag: tar.TypeDir}, ""}},
		"link":           {file{tar.Header{Name: "l", Typeflag: tar.TypeSymlink, Linkname: outside}, ""}, named("l/x")},
		"hard link":      {file{tar.Header{Name: "l", Typeflag: tar.TypeLink, Linkname: filepath.Join(outside, "x")}, ""}},
		"pipe":           {file{tar.Header{Name: "p", Typeflag: tar.TypeFifo}, ""}},
		"device":         {file{tar.Header{Name: "p", Typeflag: tar.TypeChar}, ""}},
		"twice":          {named("a"), named("a")},
		"file as folder": {named("a"), named("a/b")},
		"more than said": {file{tar.Header{Name: "a"}, strings.Repeat("x", 101)}},
		"nothing":        {},
	} {
		t.Run(name, func(t *testing.T) {
			s := New(filepath.Join(t.TempDir(), "clipboard"))
			if got, err := s.Unpack(t.Context(), bytes.NewReader(archive(t, files...)), 100); err == nil {
				t.Errorf("it was taken: %q", got)
			}
			if n := left(t, s); n != 0 {
				t.Error(n, "folders are left")
			}
			if b, _ := os.ReadFile(filepath.Join(outside, "x")); string(b) != "safe" {
				t.Errorf("another file was changed: %q", b)
			}
		})
	}
}

// breaks ends with an error after some bytes.
type breaks struct {
	r   io.Reader
	err error
}

func (b breaks) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	if errors.Is(err, io.EOF) {
		err = b.err
	}
	return n, err
}

func TestNothingIsLeft(t *testing.T) {
	whole := archive(t, file{tar.Header{Name: "a"}, strings.Repeat("x", 10_000)}, file{tar.Header{Name: "b"}, "b"})
	lost := errors.New("lost")
	s := New(filepath.Join(t.TempDir(), "clipboard"))
	for _, n := range []int{0, 100, 5000, 11_000, len(whole) - 1, len(whole)} {
		if _, err := s.Unpack(t.Context(), breaks{bytes.NewReader(whole[:n]), lost}, 1<<20); err == nil {
			t.Error(n, "bytes were enough")
		}
		if n := left(t, s); n != 0 {
			t.Error(n, "folders are left")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.Unpack(ctx, bytes.NewReader(whole), 1<<20); !errors.Is(err, context.Canceled) || left(t, s) != 0 {
		t.Error(err, left(t, s))
	}
}

func TestSpace(t *testing.T) {
	s := New(filepath.Join(t.TempDir(), "clipboard"))
	if err := s.HasSpace(1000); err != nil {
		t.Error(err)
	}
	if err := s.HasSpace(1 << 62); !errors.Is(err, screen.ErrNoSpace) {
		t.Error(err)
	}
	if err := s.HasSpace(-1); err == nil {
		t.Error("a size below 0")
	}
	// It gets full meanwhile.
	size, asked := int64(checkEvery+1000), 0
	s.free = func(string) (int64, error) {
		if asked++; asked > 1 {
			return reserve - 1, nil
		}
		return size + reserve, nil
	}
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	_ = w.WriteHeader(&tar.Header{Name: "a", Typeflag: tar.TypeReg, Size: size, Mode: 0o600})
	_, _ = w.Write(make([]byte, size))
	_ = w.Close()
	if _, err := s.Unpack(t.Context(), &b, size); !errors.Is(err, screen.ErrNoSpace) || left(t, s) != 0 {
		t.Error(err, left(t, s))
	}
}

func TestPackRefuses(t *testing.T) {
	s, dir := New(t.TempDir()), t.TempDir()
	if _, err := s.Pack(t.Context(), []byte("https://example.com/\r\n")); err == nil {
		t.Error("a list without files")
	}
	if _, err := s.Pack(t.Context(), list(filepath.Join(dir, "gone.txt"))); err == nil || !strings.Contains(err.Error(), "gone.txt") || strings.Contains(err.Error(), dir) {
		t.Error(err)
	}
	if runtime.GOOS != "windows" && os.Getuid() != 0 {
		put(t, filepath.Join(dir, "folder", "secret"), "x")
		if err := os.Chmod(filepath.Join(dir, "folder", "secret"), 0); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Pack(t.Context(), list(filepath.Join(dir, "folder"))); err == nil || !strings.Contains(err.Error(), "secret") {
			t.Error(err)
		}
	}
	// A file that gets shorter must not arrive as if it were whole.
	put(t, filepath.Join(dir, "short"), "0123456789")
	pack, err := s.Pack(t.Context(), list(filepath.Join(dir, "short")))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(filepath.Join(dir, "short"), 3); err != nil {
		t.Fatal(err)
	}
	if err := pack.Write(t.Context(), io.Discard); err == nil {
		t.Error("a file that has changed")
	}
}

func TestClean(t *testing.T) {
	s := New(filepath.Join(t.TempDir(), "clipboard"))
	s.Clean() // before there is anything
	for _, name := range []string{"copy-old", "copy-new", "else"} {
		put(t, filepath.Join(s.folder, name, "a"), "x")
	}
	old := time.Now().Add(-keepFor - time.Hour)
	for _, name := range []string{"copy-old", "else"} {
		if err := os.Chtimes(filepath.Join(s.folder, name), old, old); err != nil {
			t.Fatal(err)
		}
	}
	s.Clean()
	var names []string
	l, _ := os.ReadDir(s.folder)
	for _, d := range l {
		names = append(names, d.Name())
	}
	if !slices.Equal(names, []string{"copy-new", "else"}) {
		t.Errorf("%q", names)
	}
}
