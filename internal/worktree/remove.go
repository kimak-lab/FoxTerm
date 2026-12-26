package worktree

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// maxNames is how many names of a list are shown. The rest is counted.
const maxNames = 20

// List is what a removal would delete, of one kind.
type List struct {
	// Names has the first ones, and Count how many there are.
	Names []string `json:"names"`
	Count int      `json:"count"`
}

func (l *List) add(name string) {
	l.Count++
	if len(l.Names) < maxNames {
		l.Names = append(l.Names, name)
	}
}

// State is what the user is told before a worktree is removed.
type State struct {
	Worktree Worktree `json:"worktree"`
	// Missing means that the folder is not there anymore.
	Missing bool `json:"missing"`
	// Partial means that an earlier removal has failed half way. Left has what is still there.
	Partial bool `json:"partial"`
	// Locked means that "git worktree lock" protects it. It is then not removed.
	Locked bool `json:"locked"`
	// Changed has committed files with changes, Untracked new files, and Ignored what Git ignores.
	Changed   List `json:"changed"`
	Untracked List `json:"untracked"`
	Ignored   List `json:"ignored"`
	// Hidden has files that are marked so that Git does not show their changes.
	Hidden List `json:"hidden"`
	// Detached has commits that are only reachable from here, so that they are lost. Commits has the ones
	// that only the branch has: they stay unless the branch is deleted too.
	Detached List `json:"detached"`
	Commits  List `json:"commits"`
	// Unchecked has submodules and repositories inside, whose work cannot be checked.
	Unchecked List `json:"unchecked"`
	Left      List `json:"left"`
	// Seen identifies all of this. Remove only removes what still is like that.
	Seen string `json:"seen"`
}

// ErrChanged is returned by Remove when the worktree is not as the user saw it.
var ErrChanged = errors.New("The worktree has changed since you looked at it. Nothing was removed. Look again.")

// Check looks at what removing a worktree would delete. It changes nothing.
func (s *Store) Check(ctx context.Context, id string) (State, error) {
	s.changing.Lock()
	defer s.changing.Unlock()
	w, err := s.Get(id)
	if err != nil {
		return State{}, err
	}
	return s.check(ctx, w)
}

func (s *Store) check(ctx context.Context, w Worktree) (State, error) {
	st := State{Worktree: w}
	for _, l := range []*List{&st.Changed, &st.Untracked, &st.Ignored, &st.Hidden, &st.Detached, &st.Commits, &st.Unchecked, &st.Left} {
		l.Names = []string{}
	}
	if !s.made(w) {
		return st, errors.New("FoxTerm did not make this folder, so it does not remove it.")
	}
	seen := sha256.New()
	note := func(parts ...string) {
		for _, p := range parts {
			// With the length, so that no two different lists look the same.
			fmt.Fprintf(seen, "%d:%s", len(p), p)
		}
	}
	done := func() State {
		st.Seen = hex.EncodeToString(seen.Sum(nil))
		return st
	}

	// Neither the folder nor the one around it may be a link that leads elsewhere.
	for _, dir := range []string{filepath.Dir(w.Path), w.Path} {
		info, err := os.Lstat(dir)
		if errors.Is(err, fs.ErrNotExist) {
			st.Missing = true
			note("missing")
			if err := s.missing(ctx, w, &st, note); err != nil {
				return st, err
			}
			return done(), nil
		}
		if err != nil {
			return st, err
		}
		if !info.IsDir() {
			return st, fmt.Errorf("%s is not a folder anymore. Look at it yourself: FoxTerm does not remove it.", dir)
		}
	}

	at, err := s.inside(ctx, w)
	if err != nil {
		if w.Removing && s.partial(ctx, w) {
			st.Partial = true
			err := filepath.WalkDir(w.Path, func(path string, d fs.DirEntry, err error) error {
				if err != nil {
					rel, _ := filepath.Rel(w.Path, path)
					st.Left.add(rel)
					note("unreadable", rel)
					return nil
				}
				if d.IsDir() {
					return nil
				}
				rel, _ := filepath.Rel(w.Path, path)
				st.Left.add(filepath.ToSlash(rel))
				note("left", rel, stamp(path))
				return nil
			})
			if err != nil {
				return st, err
			}
			note("partial")
			return done(), nil
		}
		return st, err
	}
	if _, err := os.Lstat(filepath.Join(at.gitDir, "locked")); err == nil {
		st.Locked = true
		note("locked")
	}

	// --ignore-submodules=all: without it, git runs the filters that a submodule names.
	// --ignored=matching lists an ignored folder as one entry, and ignored files elsewhere one by one.
	out, err := s.git(ctx, at, "--no-optional-locks", "status", "--porcelain", "-z",
		"--untracked-files=all", "--ignored=matching", "--ignore-submodules=all")
	if err != nil {
		return st, err
	}
	entries := strings.Split(string(out), "\x00")
	for i := 0; i < len(entries); i++ {
		e := entries[i]
		if len(e) < 4 {
			continue
		}
		code, name := e[:2], e[3:]
		switch code {
		case "??":
			st.Untracked.add(name)
		case "!!":
			st.Ignored.add(name)
		default:
			st.Changed.add(name)
			if strings.ContainsAny(code, "RC") {
				i++ // the old name
			}
		}
		note(code, name, stamp(filepath.Join(w.Path, filepath.FromSlash(name))))
	}

	out, err = s.git(ctx, at, "ls-files", "-v", "-z")
	if err != nil {
		return st, err
	}
	for e := range strings.SplitSeq(string(out), "\x00") {
		if len(e) < 3 {
			continue
		}
		// A lowercase letter marks assume-unchanged, and S skip-worktree.
		tag, name := e[0], e[2:]
		if tag != 'S' && (tag < 'a' || tag > 'z') {
			continue
		}
		path := filepath.Join(w.Path, filepath.FromSlash(name))
		if _, err := os.Lstat(path); err == nil {
			st.Hidden.add(name)
			note("hidden", name, stamp(path))
		}
	}

	if err := s.unchecked(ctx, at, w, &st, note); err != nil {
		return st, err
	}
	if err := s.commits(ctx, at, w, &st, note); err != nil {
		return st, err
	}
	return done(), nil
}

// missing finds what forgetting a worktree without a folder would lose: git still keeps its HEAD.
func (s *Store) missing(ctx context.Context, w Worktree, st *State, note func(...string)) error {
	if !isFolder(w.Repo) {
		return nil // nothing is done to a repository that is not there
	}
	common, err := s.commonDir(ctx, w.Repo)
	if err != nil {
		return fmt.Errorf("Git cannot read the repository %s: %w", w.Repo, err)
	}
	at := repository(w.Repo)
	entries, err := os.ReadDir(filepath.Join(common, "worktrees"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for _, e := range entries {
		gitDir := filepath.Join(common, "worktrees", e.Name())
		body, err := os.ReadFile(filepath.Join(gitDir, "gitdir"))
		if err != nil || !samePath(filepath.Clean(filepath.FromSlash(strings.TrimRight(string(body), "\r\n"))), filepath.Join(w.Path, ".git")) {
			continue
		}
		at = place{dir: w.Repo, gitDir: gitDir, workTree: w.Repo}
		if inside, err := os.ReadDir(filepath.Join(gitDir, "modules")); err == nil && len(inside) > 0 {
			st.Unchecked.add("commits of submodules")
			note("unchecked", "modules")
		}
	}
	return s.commits(ctx, at, w, st, note)
}

// stamp tells whether a file has changed, without reading it.
func stamp(path string) string {
	info, err := os.Lstat(path)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%d %d %d", info.Size(), info.ModTime().UnixNano(), info.Mode())
}

// unchecked finds submodules and repositories inside the worktree. Git does not tell what would be lost
// in them.
func (s *Store) unchecked(ctx context.Context, at place, w Worktree, st *State, note func(...string)) error {
	found := map[string]bool{}
	add := func(name string) {
		if !found[name] {
			found[name] = true
			st.Unchecked.add(name)
			note("unchecked", name)
		}
	}
	out, err := s.git(ctx, at, "ls-files", "--stage", "-z")
	if err != nil {
		return err
	}
	for e := range strings.SplitSeq(string(out), "\x00") {
		meta, name, ok := strings.Cut(e, "\t")
		if !ok || !strings.HasPrefix(meta, "160000 ") {
			continue
		}
		if inside, err := os.ReadDir(filepath.Join(w.Path, filepath.FromSlash(name))); err == nil && len(inside) > 0 {
			add(name)
		}
	}
	// A submodule that was taken out again keeps its commits here.
	if inside, err := os.ReadDir(filepath.Join(at.gitDir, "modules")); err == nil && len(inside) > 0 {
		add("commits of submodules")
	}
	return filepath.WalkDir(w.Path, func(path string, d fs.DirEntry, err error) error {
		rel, relErr := filepath.Rel(w.Path, path)
		if relErr != nil {
			return relErr
		}
		if err != nil {
			add(filepath.ToSlash(rel) + " (cannot be read)")
			return nil
		}
		if d.Name() != ".git" || rel == ".git" {
			return nil
		}
		add(filepath.ToSlash(filepath.Dir(rel)))
		if d.IsDir() {
			return fs.SkipDir
		}
		return nil
	})
}

// commits finds the commits that would be lost, and those that only the branch has.
func (s *Store) commits(ctx context.Context, at place, w Worktree, st *State, note func(...string)) error {
	list := func(l *List, args ...string) error {
		out, err := s.git(ctx, at, append([]string{"rev-list", "--count"}, args...)...)
		if err != nil {
			return err
		}
		count, err := strconv.Atoi(strings.TrimSpace(string(out)))
		if err != nil || count == 0 {
			return err
		}
		out, err = s.git(ctx, at, append([]string{"rev-list", "--max-count=" + strconv.Itoa(maxNames), "--format=%h %s"}, args...)...)
		if err != nil {
			return err
		}
		lines := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
		for _, line := range lines {
			if !strings.HasPrefix(line, "commit ") {
				l.add(line)
			}
		}
		l.Count = count
		return nil
	}
	if at.gitDir != "" {
		head, err := s.line(ctx, at, "rev-parse", "--verify", "-q", "HEAD")
		if err != nil && !notFound(err) {
			return err
		}
		note("head", head)
		if head != "" {
			if err := list(&st.Detached, "HEAD", "--not", "--branches", "--remotes", "--tags", "--"); err != nil {
				return err
			}
			note("detached", strconv.Itoa(st.Detached.Count))
		}
	}
	exists, tip, err := s.branch(ctx, w.Repo, w.Branch)
	if err != nil || !exists {
		return err
	}
	note("branch", tip)
	// --exclude only takes the branch out of the --branches that follows it.
	err = list(&st.Commits, "refs/heads/"+w.Branch, "--not", "--exclude="+w.Branch, "--branches", "--remotes", "--tags", "--")
	note("commits", strconv.Itoa(st.Commits.Count))
	return err
}

// registered reports whether the repository lists the worktree.
func (s *Store) registered(ctx context.Context, w Worktree) (bool, error) {
	out, err := s.git(ctx, repository(w.Repo), "worktree", "list", "--porcelain")
	if err != nil {
		return false, err
	}
	for line := range strings.Lines(string(out)) {
		if path, ok := strings.CutPrefix(strings.TrimRight(line, "\r\n"), "worktree "); ok && samePath(filepath.Clean(filepath.FromSlash(path)), w.Path) {
			return true, nil
		}
	}
	return false, nil
}

// partial reports whether what is in the folder is what a failed removal has left: its .git file is
// gone, or names a git folder of this repository that is gone. Anything else has taken its place.
func (s *Store) partial(ctx context.Context, w Worktree) bool {
	common, err := s.commonDir(ctx, w.Repo)
	if err != nil {
		return false
	}
	link, err := gitLink(w.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return true
	}
	if err != nil {
		return false
	}
	if _, err := os.Lstat(link); !errors.Is(err, fs.ErrNotExist) {
		return false
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(link))
	return err == nil && same(parent, filepath.Join(common, "worktrees")) ||
		errors.Is(err, fs.ErrNotExist) && samePath(filepath.Dir(link), filepath.Join(common, "worktrees"))
}

// Branch is the branch of a worktree that was removed. It is still there.
type Branch struct {
	// ID is the one of the removed worktree.
	ID   string `json:"id"`
	Repo string `json:"repo"`
	Name string `json:"name"`
	// Tip is its commit when the user was asked, and Commits are the ones that only it has.
	Tip     string `json:"tip"`
	Commits List   `json:"commits"`
}

// Remove deletes a worktree with all that is in it, if it is still as the user saw it: seen is
// State.Seen. It returns the branch, which it keeps, or nil if there is none anymore. The caller makes
// sure that no terminal runs in it.
func (s *Store) Remove(ctx context.Context, id, seen string) (*Branch, error) {
	s.changing.Lock()
	defer s.changing.Unlock()
	// Removing a half removed worktree would leave more behind.
	ctx = context.WithoutCancel(ctx)
	w, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	// Right before removing, not when the question was opened.
	st, err := s.check(ctx, w)
	switch {
	case err != nil:
		return nil, err
	case st.Locked:
		return nil, errors.New("This worktree is locked. Run \"git worktree unlock\" for it first.")
	case st.Seen != seen:
		return nil, ErrChanged
	case st.Missing:
		err = s.forget(ctx, w)
	case st.Partial:
		// Links are removed, not followed.
		if err = os.RemoveAll(w.Path); err != nil {
			return nil, s.leftError(w, err)
		}
		err = s.forget(ctx, w) // if git still lists it
	default:
		err = s.delete(ctx, w)
	}
	if err != nil {
		return nil, err
	}
	os.Remove(filepath.Dir(w.Path)) // only if it is empty
	var branch *Branch
	if exists, tip, err := s.branch(ctx, w.Repo, w.Branch); err == nil && exists {
		branch = &Branch{ID: w.ID, Repo: w.Repo, Name: w.Branch, Tip: tip, Commits: st.Commits}
	}
	if err := s.drop(w.ID); err != nil {
		return nil, err
	}
	if branch != nil {
		s.mu.Lock()
		s.removed[w.ID] = *branch
		s.mu.Unlock()
	}
	return branch, nil
}

// forget unregisters a worktree whose folder is gone.
func (s *Store) forget(ctx context.Context, w Worktree) error {
	if !isFolder(w.Repo) {
		return nil
	}
	registered, err := s.registered(ctx, w)
	if err != nil || !registered {
		return err
	}
	_, err = s.git(ctx, repository(w.Repo), "worktree", "remove", "--force", "--", w.Path)
	return err
}

func (s *Store) delete(ctx context.Context, w Worktree) error {
	// On Windows, a folder with a file that is open cannot be renamed. Then nothing is removed yet.
	other := w.Path + ".removing"
	if _, err := os.Lstat(other); !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("Delete %s first.", other)
	}
	if err := os.Rename(w.Path, other); err != nil {
		return fmt.Errorf("Nothing was removed, because the folder is in use: %w", err)
	}
	if err := os.Rename(other, w.Path); err != nil {
		return fmt.Errorf("Nothing was removed, but the folder is now %s. Rename it back to %s: %w", other, w.Path, err)
	}
	w.Removing = true
	if err := s.put(w); err != nil {
		return err
	}
	// Git must not follow a link or a Windows junction out of the worktree. The links themselves go first.
	if err := removeLinks(w.Path); err != nil {
		return s.leftError(w, err)
	}
	// With --force, git does not look at the files, so it runs no filter.
	if _, err := s.git(ctx, repository(w.Repo), "worktree", "remove", "--force", "--", w.Path); err != nil {
		return s.leftError(w, err)
	}
	return nil
}

func removeLinks(dir string) error {
	return filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // git reports what it cannot delete
		}
		// Go reports junctions as irregular.
		if d.Type()&(fs.ModeSymlink|fs.ModeIrregular) == 0 {
			return nil
		}
		return os.Remove(path)
	})
}

// leftError says what a failed removal has left.
func (s *Store) leftError(w Worktree, cause error) error {
	entries, err := readNames(w.Path, maxNames+1)
	if err != nil || len(entries) == 0 {
		return fmt.Errorf("The worktree could not be removed: %w", cause)
	}
	slices.Sort(entries)
	left := strings.Join(entries[:min(len(entries), maxNames)], ", ")
	if len(entries) > maxNames {
		left += ", and more"
	}
	return fmt.Errorf("The worktree could not be removed completely. Still in %s: %s. Close what uses these files, then remove it again. (%w)", w.Path, left, cause)
}

func readNames(dir string, n int) ([]string, error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	names, err := f.Readdirnames(n)
	if errors.Is(err, io.EOF) {
		err = nil
	}
	return names, err
}

// DeleteBranch deletes the branch of a worktree that was just removed, if the user chose that and it has
// not changed since. tip is Branch.Tip.
func (s *Store) DeleteBranch(ctx context.Context, id, tip string) error {
	s.changing.Lock()
	defer s.changing.Unlock()
	s.mu.Lock()
	b, ok := s.removed[id]
	s.mu.Unlock()
	if !ok || b.Tip != tip {
		return errors.New("FoxTerm does not know this branch anymore. Delete it with git.")
	}
	exists, now, err := s.branch(ctx, b.Repo, b.Name)
	switch {
	case err != nil:
		return err
	case exists && now != tip:
		return fmt.Errorf("The branch %q has changed since you were asked. It was not deleted.", b.Name)
	case exists:
		// Git refuses if the branch is checked out somewhere.
		if _, err := s.git(ctx, repository(b.Repo), "branch", "-D", "--", b.Name); err != nil {
			return fmt.Errorf("Git did not delete the branch: %w", err)
		}
	}
	s.mu.Lock()
	delete(s.removed, id)
	s.mu.Unlock()
	return nil
}

// Restore makes the folder of a worktree again after someone has deleted it, on the same branch and in
// the same place, so that conversations can continue there.
func (s *Store) Restore(ctx context.Context, id string) error {
	s.changing.Lock()
	defer s.changing.Unlock()
	w, err := s.Get(id)
	if err != nil {
		return err
	}
	if !s.made(w) {
		return errors.New("FoxTerm did not make this folder.")
	}
	if _, err := os.Lstat(w.Path); !errors.Is(err, fs.ErrNotExist) {
		return errors.New("The folder of the worktree is there.")
	}
	exists, _, err := s.branch(ctx, w.Repo, w.Branch)
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("The branch %q does not exist anymore.", w.Branch)
	}
	// Git refuses a path that it still lists. A locked worktree stays listed.
	if err := s.forget(ctx, w); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(w.Path), 0o700); err != nil {
		return err
	}
	_, err = s.git(ctx, repository(w.Repo), "worktree", "add", "--no-checkout", "--", w.Path, w.Branch)
	if err == nil {
		err = s.fill(ctx, w)
	}
	if err != nil {
		// The branch stays.
		if removeErr := os.RemoveAll(w.Path); removeErr == nil {
			removeErr = s.forget(context.WithoutCancel(ctx), w)
			err = errors.Join(err, removeErr)
		}
		return createError(err)
	}
	w.Removing = false
	return s.put(w)
}
