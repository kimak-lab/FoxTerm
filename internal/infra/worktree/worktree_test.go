package worktree_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"foxterm/internal/adapter/control"
	"foxterm/internal/domain/session"
	"foxterm/internal/domain/worktree"
	"foxterm/internal/fakecli"
	"foxterm/internal/infra/agentcli"
	"foxterm/internal/infra/local"
	"foxterm/internal/infra/socket"
	"foxterm/internal/infra/storage"
	localworktree "foxterm/internal/infra/worktree"
	"foxterm/internal/usecase/sessions"
	"foxterm/internal/usecase/worktrees"
)

// This test binary is also the CLIs and their hooks.
func TestMain(m *testing.M) {
	if fakecli.Run() {
		return
	}
	os.Exit(m.Run())
}

var ctx = context.Background()

// gitProgram is the git that the tests use. FOXTERM_TEST_GIT can name another one, such as a newer
// version that also has hooks in config.
func gitProgram() string {
	if g := os.Getenv("FOXTERM_TEST_GIT"); g != "" {
		return g
	}
	return "git"
}

// env is an environment with its own home, so that the config of the user does not count.
func env(t *testing.T) []string {
	t.Helper()
	if _, err := exec.LookPath(gitProgram()); err != nil {
		t.Skip("git is not installed")
	}
	home := t.TempDir()
	body := "[user]\n\tname = Test\n\temail = test@example.invalid\n[init]\n\tdefaultBranch = main\n" +
		"[protocol \"file\"]\n\tallow = always\n"
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	out := slices.DeleteFunc(os.Environ(), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return strings.HasPrefix(name, "GIT_") || name == "HOME" || name == "XDG_CONFIG_HOME" || name == "USERPROFILE"
	})
	return append(out, "HOME="+home, "USERPROFILE="+home, "XDG_CONFIG_HOME="+home)
}

type fixture struct {
	t    *testing.T
	env  []string
	data string
	*localworktree.Store
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{t: t, env: env(t), data: folder(t)}
	f.reopen()
	return f
}

// reopen reads the list again, as after a restart.
func (f *fixture) reopen() {
	f.t.Helper()
	s, err := localworktree.Open(localworktree.Config{
		Store: filepath.Join(f.data, "worktrees.json"), Folder: filepath.Join(f.data, "worktrees"),
		Env: f.env, Git: gitProgram(),
	})
	if err != nil {
		f.t.Fatal(err)
	}
	f.Store = s
}

// folder is a temporary folder without links in its path.
func folder(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// git runs git as the user would, in a throwaway repository.
func (f *fixture) git(dir string, args ...string) string {
	f.t.Helper()
	cmd := exec.Command(gitProgram(), args...)
	cmd.Dir, cmd.Env = dir, f.env
	out, err := cmd.CombinedOutput()
	if err != nil {
		f.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func there(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// repo makes a repository with one commit in dir.
func (f *fixture) repo(dir string) string {
	f.t.Helper()
	write(f.t, filepath.Join(dir, "a.txt"), "a\n")
	write(f.t, filepath.Join(dir, ".gitignore"), ".env\nnode_modules/\n*.log\n")
	f.git(dir, "init", "-q")
	f.git(dir, "add", "-A")
	f.git(dir, "commit", "-qm", "one")
	return dir
}

func (f *fixture) create(repo, branch string) worktree.Worktree {
	f.t.Helper()
	w, err := f.Create(ctx, "p1", repo, repo, branch)
	if err != nil {
		f.t.Fatal(err)
	}
	return w
}

func (f *fixture) check(id string) worktree.State {
	f.t.Helper()
	st, err := f.Check(ctx, id)
	if err != nil {
		f.t.Fatal(err)
	}
	return st
}

func (f *fixture) remove(id string) *worktree.Branch {
	f.t.Helper()
	b, err := f.Remove(ctx, id, f.check(id).Seen)
	if err != nil {
		f.t.Fatal(err)
	}
	return b
}

// nothingLeft checks that there is no worktree, no branch, and no folder but the repository.
func (f *fixture) nothingLeft(repo string) {
	f.t.Helper()
	if list := f.List(); len(list) != 0 {
		f.t.Errorf("listed: %+v", list)
	}
	if got := f.git(repo, "worktree", "list", "--porcelain"); strings.Count(got, "worktree ") != 1 {
		f.t.Errorf("worktrees:\n%s", got)
	}
	if got := f.git(repo, "branch", "--format=%(refname:short)"); got != "main" {
		f.t.Errorf("branches: %s", got)
	}
	if entries, err := os.ReadDir(filepath.Join(f.data, "worktrees")); err != nil || len(entries) != 0 {
		f.t.Errorf("folders: %v %v", entries, err)
	}
}

func TestOnlyTheFilesAreSeparate(t *testing.T) {
	f := newFixture(t)
	repo := f.repo(folder(t))
	write(t, filepath.Join(repo, "a.txt"), "uncommitted\n")
	write(t, filepath.Join(repo, "new.txt"), "new\n")
	write(t, filepath.Join(repo, ".env"), "SECRET=1\n")

	w := f.create(repo, "foxterm/claude")
	if !strings.HasPrefix(w.Path, filepath.Join(f.data, "worktrees")+string(filepath.Separator)) {
		t.Fatalf("path: %s", w.Path)
	}
	if got := read(t, filepath.Join(w.Path, "a.txt")); strings.TrimSpace(got) != "a" {
		t.Errorf("a.txt: %q", got)
	}
	for _, name := range []string{"new.txt", ".env"} {
		if there(filepath.Join(w.Path, name)) {
			t.Errorf("%s was copied", name)
		}
	}
	write(t, filepath.Join(w.Path, "a.txt"), "in the worktree\n")
	write(t, filepath.Join(w.Path, "other.txt"), "other\n")
	if read(t, filepath.Join(repo, "a.txt")) != "uncommitted\n" || there(filepath.Join(repo, "other.txt")) {
		t.Error("a change in the worktree shows in the original folder")
	}
	write(t, filepath.Join(repo, "a.txt"), "changed again\n")
	if read(t, filepath.Join(w.Path, "a.txt")) != "in the worktree\n" {
		t.Error("a change in the original folder shows in the worktree")
	}
	if got := f.git(repo, "status", "--porcelain"); got != "M a.txt\n?? new.txt" {
		t.Errorf("status of the original folder: %q", got)
	}
}

func TestRepos(t *testing.T) {
	f := newFixture(t)
	names := func(dir string) []string {
		t.Helper()
		found, err := f.Repos(ctx, dir)
		if err != nil || found.Problem != "" {
			t.Fatal(err, found.Problem)
		}
		var out []string
		for _, r := range found.Repos {
			out = append(out, r.Name+"|"+filepath.ToSlash(r.Subfolder))
		}
		return out
	}

	plain := folder(t)
	write(t, filepath.Join(plain, "a.txt"), "a")
	if got := names(plain); got != nil {
		t.Errorf("without git: %v", got)
	}

	several := folder(t)
	f.repo(filepath.Join(several, "api"))
	f.repo(filepath.Join(several, "web"))
	write(t, filepath.Join(several, "notes", "x"), "x")
	f.git(several, "init", "-q", "empty") // no commit yet
	if got := names(several); !slices.Equal(got, []string{"api|", "web|"}) {
		t.Errorf("several: %v", got)
	}

	whole := f.repo(folder(t))
	write(t, filepath.Join(whole, "sub", "deep", "b.txt"), "b")
	f.git(whole, "add", "-A")
	f.git(whole, "commit", "-qm", "sub")
	if got := names(filepath.Join(whole, "sub", "deep")); !slices.Equal(got, []string{filepath.Base(whole) + "|sub/deep"}) {
		t.Errorf("subfolder: %v", got)
	}
	w, err := f.Create(ctx, "p", filepath.Join(whole, "sub", "deep"), whole, "x")
	if err != nil || f.SessionFolder(w) != filepath.Join(w.Path, "sub", "deep") {
		t.Errorf("folder of a session: %v %s", err, f.SessionFolder(w))
	}
}

func TestBranchNames(t *testing.T) {
	f := newFixture(t)
	repo := f.repo(folder(t))
	for _, name := range []string{"-x", "--detach", "-f", "", "a b", "a..b", "@{-1}", "HEAD", "x.lock", "a\nb", "main", "a~1", "a^", "a:b", "a?", "*"} {
		if w, err := f.Create(ctx, "p", repo, repo, name); err == nil {
			t.Errorf("%q was taken: %+v", name, w)
		}
	}
	f.nothingLeft(repo)
	// A name that only a shell would read something into is taken as it is.
	for _, name := range []string{"$(touch${IFS}pwned)", "a;b", "x=y"} {
		w := f.create(repo, name)
		if got := f.git(w.Path, "symbolic-ref", "HEAD"); got != "refs/heads/"+name {
			t.Errorf("%q: %s", name, got)
		}
	}
	if there(filepath.Join(repo, "pwned")) {
		t.Error("a branch name ran a command")
	}
}

func TestOtherRepositoriesAreRefused(t *testing.T) {
	f := newFixture(t)
	project, other := f.repo(folder(t)), f.repo(folder(t))
	if _, err := f.Create(ctx, "p", project, other, "x"); err == nil {
		t.Fatal("a repository outside the project was used")
	}
	f.nothingLeft(other)
}

func TestNoGit(t *testing.T) {
	f := newFixture(t)
	repo := f.repo(folder(t))
	s, err := localworktree.Open(localworktree.Config{
		Store: filepath.Join(f.data, "worktrees.json"), Folder: filepath.Join(f.data, "worktrees"),
		Env: f.env, Git: "no-such-git",
	})
	if err != nil {
		t.Fatal(err)
	}
	found, err := s.Repos(ctx, repo)
	if err != nil || found.Problem != "Git is not installed." || len(found.Repos) != 0 {
		t.Fatal(found, err)
	}
	if _, err := s.Create(ctx, "p", repo, repo, "x"); err == nil || err.Error() != "Git is not installed." {
		t.Fatal(err)
	}
	f.nothingLeft(repo)
}

// A checkout that fails half way leaves nothing behind.
func TestFailedCreate(t *testing.T) {
	f := newFixture(t)
	repo := f.repo(folder(t))
	blob := f.git(repo, "rev-parse", "HEAD:a.txt")
	if err := os.Remove(filepath.Join(repo, ".git", "objects", blob[:2], blob[2:])); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Create(ctx, "p", repo, repo, "x"); err == nil {
		t.Fatal("it was made without the file")
	}
	f.nothingLeft(repo)
}

func TestRemovalNamesWhatIsLost(t *testing.T) {
	f := newFixture(t)
	repo := f.repo(folder(t))
	write(t, filepath.Join(repo, "hidden.txt"), "h\n")
	f.git(repo, "add", "-A")
	f.git(repo, "commit", "-qm", "two")
	w := f.create(repo, "work")

	clean := f.check(w.ID)
	if clean.Changed.Count+clean.Untracked.Count+clean.Ignored.Count+clean.Hidden.Count+clean.Commits.Count+clean.Detached.Count+clean.Unchecked.Count != 0 {
		t.Fatalf("new worktree: %+v", clean)
	}

	write(t, filepath.Join(w.Path, "committed.txt"), "c\n")
	f.git(w.Path, "add", "-A")
	f.git(w.Path, "commit", "-qm", "only on the branch")
	write(t, filepath.Join(w.Path, "a.txt"), "changed\n")
	write(t, filepath.Join(w.Path, "new file.txt"), "n\n")
	write(t, filepath.Join(w.Path, ".env"), "S=1\n")
	write(t, filepath.Join(w.Path, "node_modules", "x", "i.js"), "x\n")
	write(t, filepath.Join(w.Path, "sub", "debug.log"), "l\n")
	f.git(w.Path, "update-index", "--assume-unchanged", "hidden.txt")
	write(t, filepath.Join(w.Path, "hidden.txt"), "not shown by status\n")
	f.repo(filepath.Join(w.Path, "nested"))

	st := f.check(w.ID)
	for name, got := range map[string][]string{
		"changed": st.Changed.Names, "untracked": st.Untracked.Names, "ignored": st.Ignored.Names,
		"hidden": st.Hidden.Names, "commits": st.Commits.Names, "unchecked": st.Unchecked.Names,
	} {
		t.Log(name, got)
	}
	has := func(l worktree.List, part string) bool {
		return slices.ContainsFunc(l.Names, func(n string) bool { return strings.Contains(n, part) })
	}
	if !has(st.Changed, "a.txt") || !has(st.Untracked, "new file.txt") || !has(st.Ignored, ".env") ||
		!has(st.Ignored, "node_modules/") || !has(st.Ignored, "sub/debug.log") || !has(st.Hidden, "hidden.txt") ||
		!has(st.Commits, "only on the branch") || st.Commits.Count != 1 || !has(st.Unchecked, "nested") {
		t.Fatalf("state: %+v", st)
	}
	if st.Seen == clean.Seen {
		t.Error("the same identification for different states")
	}

	// Nothing is removed that the user did not see.
	for _, seen := range []string{"", clean.Seen} {
		if _, err := f.Remove(ctx, w.ID, seen); err != worktree.ErrChanged {
			t.Fatalf("removed or other error: %v", err)
		}
	}
	// Also a change to a file that was already listed.
	write(t, filepath.Join(w.Path, "a.txt"), "changed once more, and longer\n")
	if _, err := f.Remove(ctx, w.ID, st.Seen); err != worktree.ErrChanged {
		t.Fatalf("removed or other error: %v", err)
	}
	if !there(filepath.Join(w.Path, ".env")) {
		t.Fatal("removed")
	}

	b := f.remove(w.ID)
	if there(w.Path) || there(filepath.Dir(w.Path)) {
		t.Fatal("the folder is still there")
	}
	// The branch is kept, with its commit.
	if b == nil || b.Name != "work" || b.Commits.Count != 1 || f.git(repo, "rev-parse", "work") != b.Tip {
		t.Fatalf("branch: %+v", b)
	}
	if err := f.DeleteBranch(ctx, b.ID, "0000000000000000000000000000000000000000"); err == nil {
		t.Fatal("deleted a branch with another commit than the one asked about")
	}
	if err := f.DeleteBranch(ctx, b.ID, b.Tip); err != nil {
		t.Fatal(err)
	}
	f.nothingLeft(repo)
}

func TestDetachedCommitsAndChangedBranch(t *testing.T) {
	f := newFixture(t)
	repo := f.repo(folder(t))
	w := f.create(repo, "work")
	f.git(w.Path, "checkout", "-q", "--detach")
	write(t, filepath.Join(w.Path, "d.txt"), "d\n")
	f.git(w.Path, "add", "-A")
	f.git(w.Path, "commit", "-qm", "only detached")
	st := f.check(w.ID)
	if st.Detached.Count != 1 || !strings.HasSuffix(st.Detached.Names[0], "only detached") || st.Commits.Count != 0 {
		t.Fatalf("state: %+v", st)
	}
	// Also when the folder is gone: git still knows the commit until the worktree is forgotten.
	if err := os.RemoveAll(w.Path); err != nil {
		t.Fatal(err)
	}
	gone := f.check(w.ID)
	if !gone.Missing || gone.Detached.Count != 1 {
		t.Fatalf("missing: %+v", gone)
	}
	b := f.remove(w.ID)

	// The branch moves after the user was asked.
	f.git(repo, "checkout", "-q", "work")
	write(t, filepath.Join(repo, "e.txt"), "e\n")
	f.git(repo, "add", "-A")
	f.git(repo, "commit", "-qm", "more")
	f.git(repo, "checkout", "-q", "main")
	if err := f.DeleteBranch(ctx, b.ID, b.Tip); err == nil {
		t.Fatal("deleted a branch that has changed")
	}
}

func TestLockedMissingAndRestored(t *testing.T) {
	f := newFixture(t)
	repo := f.repo(folder(t))
	w := f.create(repo, "work")

	f.git(repo, "worktree", "lock", w.Path)
	st := f.check(w.ID)
	if !st.Locked {
		t.Fatal("not locked")
	}
	if _, err := f.Remove(ctx, w.ID, st.Seen); err == nil || !strings.Contains(err.Error(), "locked") {
		t.Fatal(err)
	}
	if !there(w.Path) {
		t.Fatal("removed")
	}
	f.git(repo, "worktree", "unlock", w.Path)

	if err := f.Restore(ctx, w.ID); err == nil {
		t.Fatal("restored a folder that is there")
	}
	if err := os.RemoveAll(filepath.Dir(w.Path)); err != nil {
		t.Fatal(err)
	}
	if err := f.Restore(ctx, w.ID); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(read(t, filepath.Join(w.Path, "a.txt"))) != "a" || f.git(w.Path, "symbolic-ref", "HEAD") != "refs/heads/work" {
		t.Fatal("not the same worktree")
	}
	if err := os.RemoveAll(w.Path); err != nil {
		t.Fatal(err)
	}
	f.remove(w.ID)
	if got := f.git(repo, "worktree", "list", "--porcelain"); strings.Count(got, "worktree ") != 1 {
		t.Errorf("still listed:\n%s", got)
	}
}

// Stands for a file that is locked on Windows.
func TestRemovalThatFailsHalfWay(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a folder that cannot be emptied")
	}
	f := newFixture(t)
	repo := f.repo(folder(t))
	w := f.create(repo, "work")
	held := filepath.Join(w.Path, "held")
	write(t, filepath.Join(held, "open.log"), "x")
	if err := os.Chmod(held, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(held, 0o700) })

	_, err := f.Remove(ctx, w.ID, f.check(w.ID).Seen)
	if err == nil || !strings.Contains(err.Error(), "held") || !strings.Contains(err.Error(), w.Path) {
		t.Fatalf("what is left is not said: %v", err)
	}
	t.Log(err)
	f.reopen()
	st := f.check(w.ID)
	if !st.Partial || !slices.Contains(st.Left.Names, "held/open.log") {
		t.Fatalf("state: %+v", st)
	}
	if _, err := f.Remove(ctx, w.ID, st.Seen); err == nil {
		t.Fatal("removed a folder that cannot be emptied")
	}
	os.Chmod(held, 0o700)
	b := f.remove(w.ID)
	if b == nil || there(w.Path) || len(f.List()) != 0 {
		t.Fatal("not removed", b)
	}
}

// Nothing outside the worktrees that FoxTerm made is ever removed.
func TestNothingElseIsRemoved(t *testing.T) {
	f := newFixture(t)
	repo := f.repo(folder(t))
	precious := folder(t)
	write(t, filepath.Join(precious, "keep.txt"), "keep")

	t.Run("links inside", func(t *testing.T) {
		w := f.create(repo, "links")
		if err := os.Symlink(precious, filepath.Join(w.Path, "to-folder")); err != nil {
			t.Skip(err)
		}
		os.Symlink(filepath.Join(precious, "keep.txt"), filepath.Join(w.Path, "to-file"))
		f.remove(w.ID)
		if read(t, filepath.Join(precious, "keep.txt")) != "keep" || there(w.Path) {
			t.Fatal("a link was followed")
		}
	})

	t.Run("replaced by a link", func(t *testing.T) {
		w := f.create(repo, "replaced")
		seen := f.check(w.ID).Seen
		os.Rename(w.Path, w.Path+"-moved")
		if err := os.Symlink(precious, w.Path); err != nil {
			t.Skip(err)
		}
		if _, err := f.Remove(ctx, w.ID, seen); err == nil {
			t.Fatal("removed")
		}
		if read(t, filepath.Join(precious, "keep.txt")) != "keep" {
			t.Fatal("removed")
		}
	})

	t.Run("replaced by another repository", func(t *testing.T) {
		w := f.create(repo, "other")
		if err := os.RemoveAll(w.Path); err != nil {
			t.Fatal(err)
		}
		f.repo(w.Path)
		if _, err := f.Check(ctx, w.ID); err == nil {
			t.Fatal("taken for the worktree")
		}
		if _, err := f.Remove(ctx, w.ID, ""); err == nil || !there(filepath.Join(w.Path, "a.txt")) {
			t.Fatal("removed", err)
		}
		// Also after a removal that had started.
		f.edit(t, func(list string) string {
			return strings.Replace(list, `"branch": "other",`, `"branch": "other", "removing": true,`, 1)
		})
		if _, err := f.Remove(ctx, w.ID, ""); err == nil || !there(filepath.Join(w.Path, "a.txt")) {
			t.Fatal("removed", err)
		}
	})

	t.Run("a list that was edited", func(t *testing.T) {
		w := f.create(repo, "edited")
		victim := f.repo(folder(t))
		for _, path := range []string{victim, filepath.Join(f.data, "worktrees", w.ID), filepath.Join(w.Path, ".."), f.data, repo} {
			old := f.List()
			i := slices.IndexFunc(old, func(x worktree.Worktree) bool { return x.ID == w.ID })
			current := old[i].Path
			f.edit(t, func(list string) string {
				return strings.Replace(list, `"path": `+quote(current), `"path": `+quote(path), 1)
			})
			if _, err := f.Check(ctx, w.ID); err == nil {
				t.Errorf("checked %s", path)
			}
			if _, err := f.Remove(ctx, w.ID, ""); err == nil {
				t.Errorf("removed %s", path)
			}
			f.edit(t, func(list string) string {
				return strings.Replace(list, `"path": `+quote(path), `"path": `+quote(current), 1)
			})
		}
		if !there(filepath.Join(victim, "a.txt")) || !there(filepath.Join(repo, "a.txt")) || !there(w.Path) {
			t.Fatal("something was removed")
		}
	})

	if _, err := f.Remove(ctx, "nothing", ""); err == nil {
		t.Error("removed a worktree that is not listed")
	}
}

func quote(s string) string { return `"` + strings.ReplaceAll(s, `\`, `\\`) + `"` }

func (f *fixture) edit(t *testing.T, change func(string) string) {
	t.Helper()
	file := filepath.Join(f.data, "worktrees.json")
	body := read(t, file)
	next := change(body)
	if next == body {
		t.Fatal("the list was not changed:\n" + body)
	}
	write(t, file, next)
	f.reopen()
}

type app struct {
	worktrees.Sessions
	manager *sessions.Manager
	client  *control.Client
}

// app starts sessions with the fake CLIs, as the real app does.
func (f *fixture) app(t *testing.T, change ...func(*sessions.Config)) *app {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("", "wt")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	address := filepath.Join(dir, "s")
	l, ok, err := socket.Listen(address)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	cfg := sessions.Config{
		Ports:    local.Ports(agentcli.Config{Hook: []string{exe, "hook"}, Socket: address, Env: append(slices.Clone(f.env), fakecli.FastExit, fakecli.Shell)}),
		Options:  session.Options{Claude: exe, Codex: exe, Shell: exe},
		Store:    storage.At(filepath.Join(f.data, "projects.json")),
		Worktree: f.Lookup,
		OnMoved:  func(id, from, to string) { f.Moved(ctx, id, from, to) },
	}
	for _, c := range change {
		c(&cfg)
	}
	m, err := sessions.NewManager(cfg)
	if err != nil {
		t.Fatal(err)
	}
	go control.Serve(l, m, nil, nil, nil, nil, nil, func() {})
	t.Cleanup(func() { m.Shutdown(); l.Close() })
	return &app{Sessions: worktrees.Sessions{Store: f.Store, Manager: m}, manager: m, client: control.NewClient(address)}
}

func (a *app) terminals() (out []session.Info) {
	for _, p := range a.manager.Projects() {
		out = append(out, p.Terminals...)
	}
	return out
}

func (a *app) ready(t *testing.T, address string) session.Info {
	t.Helper()
	wait, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	i, err := a.manager.WaitReady(wait, address)
	if err != nil || i.Status == session.Starting || i.Status == session.Ended {
		t.Fatal(i.Status, i.Error, err)
	}
	return i
}

func TestSessionsInWorktrees(t *testing.T) {
	f := newFixture(t)
	repo := f.repo(folder(t))
	a := f.app(t)
	p, err := a.manager.CreateProject("shop", repo)
	if err != nil {
		t.Fatal(err)
	}
	info, err := a.Start(ctx, session.StartOptions{ProjectID: p.ID}, repo, "")
	if err != nil {
		t.Fatal(err)
	}
	a.ready(t, "shop/claude")
	if info.Worktree == nil || info.Worktree.Branch != "foxterm/claude" || info.Cwd != info.Worktree.Path {
		t.Fatalf("info: %+v", info)
	}

	// A second one with the same default name gets another branch.
	if _, err := a.Start(ctx, session.StartOptions{ProjectID: p.ID, Kind: session.Shell, Name: "x"}, repo, "foxterm/claude"); err == nil {
		t.Fatal("used a branch that exists")
	}

	// Over MCP, the folder of the worktree joins the project. No new one is made.
	got, err := a.client.Start(ctx, session.StartOptions{Name: "helper", Cwd: info.Cwd}, "")
	if err != nil {
		t.Fatal(err)
	}
	if got.ProjectID != p.ID || len(a.manager.Projects()) != 1 {
		t.Fatalf("MCP made another project: %+v", a.manager.Projects())
	}
	if _, err := a.client.Stop(ctx, got.Address()); err != nil {
		t.Fatal(err)
	}
	// Also through a link to it.
	link := filepath.Join(folder(t), "link")
	if os.Symlink(info.Cwd, link) == nil {
		got, err := a.client.Start(ctx, session.StartOptions{Name: "linked", Cwd: link}, "")
		if err != nil || got.ProjectID != p.ID || len(a.manager.Projects()) != 1 {
			t.Fatal("through a link:", err, a.manager.Projects())
		}
		// It runs in the worktree too, so it keeps the worktree from being removed.
		if _, err := a.Remove(ctx, info.Worktree.ID, ""); err == nil || !strings.Contains(err.Error(), "shop/linked") {
			t.Fatal(err)
		}
		a.client.Stop(ctx, got.Address())
	}
	// A folder among the worktrees that is of none of them makes no project either.
	stray := filepath.Join(f.data, "worktrees", "stray")
	os.MkdirAll(stray, 0o700)
	if _, err := a.client.Start(ctx, session.StartOptions{Name: "stray", Cwd: stray}, ""); err == nil || len(a.manager.Projects()) != 1 {
		t.Fatal("a stray folder:", err)
	}
	os.Remove(stray)

	// Refused while a terminal runs in it.
	check, err := a.Check(ctx, info.Worktree.ID)
	if err != nil || !slices.Equal(check.Running, []string{"shop/claude"}) {
		t.Fatal(check.Running, err)
	}
	if _, err := a.Remove(ctx, info.Worktree.ID, check.Seen); err == nil || !strings.Contains(err.Error(), "shop/claude") {
		t.Fatal("removed with a terminal in it:", err)
	}

	// After a restart, the terminal opens in the worktree again.
	a.manager.Shutdown()
	f.reopen()
	b := f.app(t)
	saved := b.terminals()
	if len(saved) != 1 || saved[0].Status != session.Saved || saved[0].Worktree == nil {
		t.Fatalf("after a restart: %+v", saved)
	}
	opened, err := b.manager.Open(saved[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	b.ready(t, "shop/claude")
	if opened.Cwd != info.Cwd {
		t.Fatal("opened in", opened.Cwd)
	}

	// Closing removes nothing.
	if err := b.manager.Remove(opened.ID); err != nil || !there(info.Cwd) {
		t.Fatal(err)
	}

	// A folder that is gone says what to do.
	shell, err := b.manager.Start(session.StartOptions{ProjectID: p.ID, Kind: session.Shell, Name: "sh", Cwd: info.Cwd})
	if err != nil {
		t.Fatal(err)
	}
	b.manager.Shutdown()
	f.reopen()
	c := f.app(t)
	os.RemoveAll(info.Cwd)
	_ = shell
	if _, err := c.manager.Open(c.terminals()[0].ID); err == nil || !strings.Contains(err.Error(), "Worktrees") {
		t.Fatal(err)
	}
	if list := c.List(p.ID); len(list) != 1 || !list[0].Missing || len(list[0].Terminals) != 1 {
		t.Fatalf("list: %+v", list)
	}
	if err := c.Restore(ctx, info.Worktree.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := c.manager.Open(c.terminals()[0].ID); err != nil {
		t.Fatal(err)
	}
	c.manager.Shutdown()

	// Removing moves the terminals that stay to the folder of the repository.
	f.reopen()
	d := f.app(t)
	check, err = d.Check(ctx, info.Worktree.ID)
	if err != nil || !slices.Equal(check.Closed, []string{"shop/sh"}) {
		t.Fatal(check.Closed, err)
	}
	if _, err := d.Remove(ctx, info.Worktree.ID, check.Seen); err != nil {
		t.Fatal(err)
	}
	if i := d.terminals()[0]; i.Cwd != repo || i.Worktree != nil {
		t.Fatalf("terminal: %+v", i)
	}
}

// If the terminal cannot be opened, the new worktree and branch go again.
func TestFailedStartLeavesNothing(t *testing.T) {
	f := newFixture(t)
	repo := f.repo(folder(t))
	a := f.app(t, func(c *sessions.Config) { c.Claude = filepath.Join(f.data, "no-such-program") })
	p, err := a.manager.CreateProject("shop", repo)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Start(ctx, session.StartOptions{ProjectID: p.ID}, repo, ""); err == nil {
		t.Fatal("started")
	}
	f.nothingLeft(repo)
	for _, o := range []session.StartOptions{
		{ProjectID: p.ID, Name: "Not Valid"},
		{ProjectID: p.ID, PermissionMode: "nonsense"},
		{ProjectID: "gone"},
	} {
		if _, err := a.Start(ctx, o, repo, ""); err == nil {
			t.Errorf("started %+v", o)
		}
	}
	f.nothingLeft(repo)
}

func TestProjectRemovedAndRepositoryMoved(t *testing.T) {
	f := newFixture(t)
	root := folder(t)
	repo := f.repo(filepath.Join(root, "old", "api"))
	a := f.app(t)
	p, err := a.manager.CreateProject("shop", filepath.Join(root, "old"))
	if err != nil {
		t.Fatal(err)
	}
	info, err := a.Start(ctx, session.StartOptions{ProjectID: p.ID, Kind: session.Shell}, repo, "")
	if err != nil {
		t.Fatal(err)
	}
	a.manager.Remove(info.ID)

	// The repository moves along with the project.
	if err := os.Rename(filepath.Join(root, "old"), filepath.Join(root, "new")); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Check(ctx, info.Worktree.ID); err == nil {
		t.Fatal("checked without its repository")
	}
	if _, err := a.manager.ChangeProjectFolder(p.ID, filepath.Join(root, "new")); err != nil {
		t.Fatal(err)
	}
	moved := filepath.Join(root, "new", "api")
	if got := f.git(info.Cwd, "status", "--porcelain"); got != "" {
		t.Error("status:", got)
	}
	if w, err := f.Get(info.Worktree.ID); err != nil || w.Repo != moved {
		t.Fatal(w.Repo, err)
	}

	// Without its project, it is still listed, under any project, and can be removed.
	if err := a.manager.RemoveProject(p.ID); err != nil {
		t.Fatal(err)
	}
	other, _ := a.manager.CreateProject("other", folder(t))
	list := a.List(other.ID)
	if len(list) != 1 || list[0].Project != "" {
		t.Fatalf("list: %+v", list)
	}
	// And its folder does not make a project over MCP.
	if _, err := a.client.Start(ctx, session.StartOptions{Name: "x", Cwd: info.Cwd}, ""); err == nil || len(a.manager.Projects()) != 1 {
		t.Fatal(err, a.manager.Projects())
	}
	f.remove(info.Worktree.ID)
}
