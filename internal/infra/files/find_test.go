package files

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"foxterm/internal/domain/files"
)

// home gives the test its own home folder, so that the settings of the user do not count.
func home(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	t.Setenv("XDG_CONFIG_HOME", "")
	return dir
}

func find(t *testing.T, dir string) files.Found {
	t.Helper()
	found, err := Find(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// expect checks the files that Find returns, in any order.
func expect(t *testing.T, dir string, want ...string) {
	t.Helper()
	found := find(t, dir)
	got := slices.Sorted(slices.Values(found.Files))
	slices.Sort(want)
	if !slices.Equal(got, want) || found.Truncated {
		t.Errorf("got  %q (truncated: %v)\nwant %q", got, found.Truncated, want)
	}
}

func TestFind(t *testing.T) {
	home(t)
	dir := t.TempDir()
	for _, name := range []string{"src/lib/deep.ts", "src/cart.ts", "b.txt", "a.txt", ".env", ".github/ci.yml",
		".git/HEAD", ".git/objects/ab/cd", ".hg/store", "sub/.git", "sub/x", "empty-git/.svn/entries"} {
		write(t, dir, name, "")
	}
	if err := os.Mkdir(filepath.Join(dir, "empty"), 0o700); err != nil {
		t.Fatal(err)
	}
	// Level by level, and by name within a folder.
	want := []string{".env", "a.txt", "b.txt", ".github/ci.yml", "src/cart.ts", "sub/x", "src/lib/deep.ts"}
	found := find(t, dir)
	if !slices.Equal(found.Files, want) || found.Truncated {
		t.Errorf("%q %v", found.Files, found.Truncated)
	}

	empty := find(t, filepath.Join(dir, "empty"))
	if empty.Files == nil || len(empty.Files) != 0 {
		t.Errorf("%#v", empty)
	}
	if _, err := Find(t.Context(), filepath.Join(dir, "gone")); !errors.Is(err, fs.ErrNotExist) {
		t.Error(err)
	}
	if _, err := Find(t.Context(), ""); err == nil {
		t.Error("found in a project without a folder")
	}
}

func TestFindIgnores(t *testing.T) {
	home(t)
	dir := t.TempDir()
	write(t, dir, ".gitignore", strings.Join([]string{
		"# a comment", "", "*.log", "!keep.log", "/root-only", "build/", "docs/*.pdf", "**/cache", "out/**", "!out/kept",
		`\#literal`, `\!bang`, "[0-9].tmp", "[!a].bak", "trail  ", "x?z", "deep/**/end", "node_modules", ""}, "\r\n"))
	all := []string{"a.log", "keep.log", "root-only", "sub/root-only", "build/a", "sub/build/a", "notbuild/build", "docs/a.pdf",
		"docs/sub/a.pdf", "sub/docs/a.pdf", "cache/a", "a/b/cache/c", "out/a", "out/b/c", "out/kept", "#literal", "!bang",
		"1.tmp", "a.tmp", "a.bak", "b.bak", "trail", "xyz", "xz", "deep/end", "deep/a/b/end", "deep/a/other",
		"node_modules/m/index.js", "web/node_modules/m.js"}
	for _, name := range all {
		write(t, dir, name, "")
	}
	// The files of a folder count for more than those of the folders around it.
	write(t, dir, "sub/.gitignore", "!a.log\nsecret\n")
	write(t, dir, "sub/a.log", "")
	write(t, dir, "sub/secret", "")
	write(t, dir, "secret", "")

	expect(t, dir, ".gitignore", "keep.log", "sub/root-only", "notbuild/build", "docs/sub/a.pdf", "sub/docs/a.pdf", "out/kept",
		"a.tmp", "a.bak", "xz", "deep/a/other", "sub/.gitignore", "sub/a.log", "secret")
}

func TestFindExcludeFiles(t *testing.T) {
	user := home(t)
	write(t, user, ".config/git/ignore", "*.swp\n/top\n")
	dir := t.TempDir()
	write(t, dir, ".git/info/exclude", "mine\n")
	write(t, dir, ".gitignore", "*.log\n!important.swp\n")
	for _, name := range []string{"a", "a.swp", "important.swp", "top", "sub/top", "mine", "sub/mine", "a.log"} {
		write(t, dir, name, "")
	}
	expect(t, dir, ".gitignore", "a", "important.swp", "sub/top")

	// The folder that XDG_CONFIG_HOME names takes the place of the one in the home folder.
	config := t.TempDir()
	write(t, config, "git/ignore", "a\n")
	t.Setenv("XDG_CONFIG_HOME", config)
	expect(t, dir, ".gitignore", "a.swp", "important.swp", "top", "sub/top")
}

// A repository inside the project has its own patterns, and those around it do not apply to it.
func TestFindNestedRepositories(t *testing.T) {
	user := home(t)
	write(t, user, ".config/git/ignore", "/top\n")
	dir := t.TempDir()
	write(t, dir, ".gitignore", "*.log\nvendor/\n")
	write(t, dir, "tools/.git/info/exclude", "/mine\n")
	write(t, dir, "tools/.gitignore", "/own\n")
	write(t, dir, "module/.git", "gitdir: ../.git/modules/module\n")
	for _, name := range []string{"a.log", "tools/a.log", "tools/mine", "tools/own", "tools/top", "tools/sub/own", "top",
		"module/a.log", "module/top", "vendor/lib/.git/x", "vendor/lib/a"} {
		write(t, dir, name, "")
	}
	expect(t, dir, ".gitignore", "tools/.gitignore", "tools/a.log", "tools/sub/own", "module/a.log")
}

// A project can be a folder of a repository.
func TestFindInPartOfRepository(t *testing.T) {
	user := home(t)
	repo := t.TempDir()
	write(t, repo, ".git/info/exclude", "excluded\n/packages/web/dist/\n")
	write(t, repo, ".gitignore", "node_modules\n/top\npackages/*/generated\n*.log\n")
	write(t, repo, "packages/.gitignore", "/web/local\n!web/keep.log\n")
	project := filepath.Join(repo, "packages", "web")
	for _, name := range []string{"node_modules/a", "top", "generated/a", "dist/a", "excluded", "local", "keep.log", "other.log",
		"sub/local", "sub/dist/a", "src/a"} {
		write(t, project, name, "")
	}
	expect(t, project, "top", "keep.log", "sub/local", "sub/dist/a", "src/a")

	// Not those of a repository that the home folder is, which can ignore everything.
	write(t, user, ".git/HEAD", "")
	write(t, user, ".gitignore", "*\n")
	write(t, user, "code/a", "")
	expect(t, filepath.Join(user, "code"), "a")
}

func TestFindLinks(t *testing.T) {
	home(t)
	outside := t.TempDir()
	write(t, outside, "file", "")
	write(t, outside, "folder/file", "")
	dir := t.TempDir()
	write(t, dir, "src/cart.ts", "")
	write(t, dir, ".gitignore", "ignored\nlinks-to-folders-only/\n")
	link(t, dir, "to-file", "src/cart.ts")
	link(t, dir, "links-to-folders-only", "src/cart.ts")
	link(t, dir, "ignored", "src/cart.ts")
	link(t, dir, "to-folder", "src")
	link(t, dir, "to-itself", ".")
	link(t, dir, "src/up", "..")
	link(t, dir, "nowhere", "missing")
	link(t, dir, "loop", "loop")
	link(t, dir, "out-file", filepath.ToSlash(filepath.Join(outside, "file")))
	link(t, dir, "out-folder", filepath.ToSlash(filepath.Join(outside, "folder")))
	relative, err := filepath.Rel(dir, filepath.Join(outside, "file"))
	if err != nil {
		t.Fatal(err)
	}
	link(t, dir, "out-relative", filepath.ToSlash(relative))
	// A link to a file of patterns is not followed, as Git does not.
	write(t, dir, "sub/patterns", "a\n")
	write(t, dir, "sub/a", "")
	link(t, dir, "sub/.gitignore", "patterns")
	// A dot file is found under the name of the link too.
	want := []string{".gitignore", "src/cart.ts", "to-file", "links-to-folders-only", "sub/a", "sub/patterns", "sub/.gitignore"}
	expect(t, dir, want...)
}

func TestFindSkipsHidden(t *testing.T) {
	user := home(t)
	folder := filepath.Join(user, ".config", "app", "browser")
	before := hidden
	t.Cleanup(func() { hidden = before })
	Hide(folder)
	write(t, folder, "profiles.json", "")
	write(t, folder, "profiles/0123/Cookies", "")
	write(t, user, ".config/app/settings.json", "")
	write(t, user, ".config/app/browser-notes/a", "")

	expect(t, user, ".config/app/settings.json", ".config/app/browser-notes/a")
	for _, project := range []string{folder, filepath.Join(folder, "profiles")} {
		if got, err := Find(t.Context(), project); !errors.Is(err, files.ErrHidden) {
			t.Errorf("%+v %v", got, err)
		}
	}
}

func TestFindLimits(t *testing.T) {
	home(t)
	dir := t.TempDir()
	for i := range 20 {
		write(t, dir, fmt.Sprintf("d/f%02d", i), "")
		write(t, dir, fmt.Sprintf("top%02d", i), "")
	}
	set := func(v *int, n int) {
		before := *v
		t.Cleanup(func() { *v = before })
		*v = n
	}
	check := func(what string, files int, truncated bool) {
		t.Helper()
		got := find(t, dir)
		if len(got.Files) != files || got.Truncated != truncated {
			t.Errorf("%s: %d files, truncated %v: %q", what, len(got.Files), got.Truncated, got.Files)
		}
	}
	check("all", 40, false)
	set(&maxFound, 40)
	check("just enough", 40, false)
	maxFound = 25
	// What is higher up comes first.
	check("too many", 25, true)
	if got := find(t, dir); got.Files[19] != "top19" || got.Files[20] != "d/f00" {
		t.Errorf("%q", got.Files)
	}
	maxFound = 100_000
	set(&maxFoundBytes, 50)
	check("too long", 10, true)
	maxFoundBytes = 8 << 20
	set(&maxWalked, 41)
	check("just all looked at", 40, false)
	maxWalked = 31
	check("too much to look at", 30, true)
	maxWalked = 500_000
	before := findTime
	t.Cleanup(func() { findTime = before })
	// A clock can be so coarse that no time has passed yet, as on Windows.
	findTime = -time.Second
	check("no time", 0, true)
}

// Patterns made to be slow must not hold up the search for longer than its time.
func TestFindSlowPatterns(t *testing.T) {
	home(t)
	dir := t.TempDir()
	long := strings.Repeat("a", 200)
	var rules strings.Builder
	for range maxRules * 2 {
		rules.WriteString(strings.Repeat("*a", 100) + "*b\n**/a/**/a/**/a/**/b\n")
	}
	write(t, dir, ".gitignore", rules.String())
	for i := range 3000 {
		write(t, dir, fmt.Sprintf("a/a/a/a/a/a/a/a/%s%d", long, i), "")
	}
	before := findTime
	t.Cleanup(func() { findTime = before })
	findTime = 300 * time.Millisecond
	start := time.Now()
	got := find(t, dir)
	if took := time.Since(start); took > 2*time.Second || !got.Truncated {
		t.Errorf("took %v, truncated %v, %d files", took, got.Truncated, len(got.Files))
	}
}

// done is a context that is cancelled after it was asked a number of times.
type done struct {
	context.Context
	after int
}

func (d *done) Err() error {
	if d.after--; d.after < 0 {
		return context.Canceled
	}
	return nil
}

func TestFindCancel(t *testing.T) {
	home(t)
	dir := t.TempDir()
	for i := range 100 {
		write(t, dir, fmt.Sprintf("d%d/f", i), "")
	}
	for _, after := range []int{0, 1, 5, 50, 250} {
		got, err := Find(&done{t.Context(), after}, dir)
		if !errors.Is(err, context.Canceled) || got.Files != nil {
			t.Errorf("after %d: %d files, %v", after, len(got.Files), err)
		}
	}
}

// The patterns mean what they mean to Git, which runs here on repositories that the test made.
func TestFindAsGit(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	user := home(t)
	words := []string{"a", "b", "ab", "x.log", "A"}
	patterns := []string{"a", "b", "ab", "A", "*", "**", "*.log", "a*", "?b", "[ab]", "[!a]", "[^a]*", "a/b", "/a", "a/", "a/*",
		"*/a", "**/a", "a/**", "a/**/b", "**/b/", "**/a/**", "!a", "!a/", "!*.log", "!/a", "!a/b", "!**/b", "!a/**", "b/**/*.log"}
	random := rand.New(rand.NewPCG(1, 2))
	pick := func(list []string) string { return list[random.IntN(len(list))] }
	for round := range 60 {
		dir := t.TempDir()
		for range 25 {
			parts := []string{pick(words)}
			for random.IntN(2) == 0 && len(parts) < 4 {
				parts = append(parts, pick(words))
			}
			// A name can already be a folder or a file of another one.
			p := filepath.Join(dir, filepath.Join(parts...))
			if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
				continue
			}
			if f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL, 0o600); err == nil {
				f.Close()
			}
		}
		written := map[string]string{}
		for _, folder := range []string{"", "a", "a/b", "b"} {
			if info, err := os.Stat(filepath.Join(dir, folder)); err != nil || !info.IsDir() || folder != "" && random.IntN(2) == 0 {
				continue
			}
			var lines []string
			for range 1 + random.IntN(4) {
				lines = append(lines, pick(patterns))
			}
			name := filepath.ToSlash(filepath.Join(folder, ".gitignore"))
			written[name] = strings.Join(lines, "\n")
			write(t, dir, name, written[name])
		}
		env := append(os.Environ(), "HOME="+user, "XDG_CONFIG_HOME=", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
		run := func(args ...string) string {
			cmd := exec.Command(git, args...)
			cmd.Dir, cmd.Env = dir, env
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("git %v: %v", args, err)
			}
			return string(out)
		}
		run("init", "-q")
		if foldIgnore {
			run("config", "core.ignorecase", "true")
		}
		want := strings.FieldsFunc(run("ls-files", "-z", "--others", "--exclude-standard"), func(r rune) bool { return r == 0 })
		slices.Sort(want)
		got := slices.Sorted(slices.Values(find(t, dir).Files))
		if !slices.Equal(got, want) {
			t.Fatalf("round %d, patterns %q:\ngot  %q\nwant %q", round, written, got, want)
		}
	}
}

func BenchmarkFind(b *testing.B) {
	dir := b.TempDir()
	for i := range 50_000 {
		p := filepath.Join(dir, fmt.Sprintf("src/pkg%03d/mod%d/file%05d.ts", i%250, i%4, i))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0o600); err != nil {
			b.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("node_modules\ndist/\n*.log\n.env\nbuild\n/coverage\n**/tmp/*\n"), 0o600); err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		found, err := Find(context.Background(), dir)
		if err != nil || len(found.Files) != 50_001 || found.Truncated {
			b.Fatal(len(found.Files), found.Truncated, err)
		}
	}
}
