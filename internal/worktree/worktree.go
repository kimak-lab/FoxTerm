// Package worktree makes git worktrees for new sessions, and removes them without losing work.
//
// Only the user can do either, in the app window: agents and other computers get nothing of this
// package.
package worktree

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"foxterm/internal/session"
)

// On Windows, git and the programs in the session can fail with paths of more than 260 characters.
// This leaves room for the files in the worktree.
const maxWindowsPath = 140

type Config struct {
	// Store is the file with the list of worktrees, next to the list of projects.
	Store string
	// Folder is where worktrees are made. FoxTerm only ever removes what is in it.
	Folder string
	// Env is the environment of git.
	Env []string
	// Git is the path or name of git; it defaults to the one in PATH.
	Git string
}

// Worktree is one that FoxTerm has made.
type Worktree struct {
	ID        string `json:"id"`
	ProjectID string `json:"projectId"`
	// Repo is the folder of the repository that it was made from.
	Repo   string `json:"repo"`
	Path   string `json:"path"`
	Branch string `json:"branch"`
	// Base is the commit that the branch started at.
	Base    string    `json:"base"`
	Created time.Time `json:"created"`
	// Subfolder is where the folder of the project is in the repository, or "".
	Subfolder string `json:"subfolder,omitempty"`
	// Removing means that FoxTerm has started to remove it. It may then be partly gone.
	Removing bool `json:"removing,omitempty"`
}

// Folder is where a session of the worktree starts.
func (w Worktree) Folder() string {
	if dir := filepath.Join(w.Path, w.Subfolder); w.Subfolder != "" && isFolder(dir) {
		return dir
	}
	return w.Path
}

// Store has the worktrees that FoxTerm has made.
type Store struct {
	cfg Config

	// changing serializes what changes repositories and folders.
	changing sync.Mutex

	// mu guards list and removed. It is never held while git runs: the session.Manager asks At while it
	// holds its own lock.
	mu   sync.Mutex
	list []Worktree
	// removed has the worktrees that were removed just now, whose branch the user can still delete.
	removed map[string]Branch

	finding sync.Mutex
	gitPath string
}

type saved struct {
	Worktrees []Worktree `json:"worktrees"`
}

// Open reads the list of worktrees.
func Open(cfg Config) (*Store, error) {
	if !filepath.IsAbs(cfg.Folder) || !filepath.IsAbs(cfg.Store) {
		return nil, errors.New("The folders of worktrees must be absolute paths.")
	}
	// Git reports paths without links, so the folder is used like that too.
	if err := os.MkdirAll(cfg.Folder, 0o700); err != nil {
		return nil, err
	}
	real, err := filepath.EvalSymlinks(cfg.Folder)
	if err != nil {
		return nil, err
	}
	cfg.Folder = real
	s := &Store{cfg: cfg, removed: map[string]Branch{}}
	body, err := os.ReadFile(cfg.Store)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	} else if err != nil {
		return nil, fmt.Errorf("cannot read the list of worktrees: %w", err)
	}
	var file saved
	if err := json.Unmarshal(body, &file); err != nil {
		// Set aside, not overwritten, so that it can still be repaired. The folders stay.
		log.Printf("list of worktrees is corrupt, moved to %s.corrupt: %v", cfg.Store, err)
		return s, os.Rename(cfg.Store, cfg.Store+".corrupt")
	}
	s.list = file.Worktrees
	return s, nil
}

// put adds a worktree to the list, or replaces the one with its ID, and saves.
func (s *Store) put(w Worktree) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := slices.Clone(s.list)
	if i := slices.IndexFunc(list, func(x Worktree) bool { return x.ID == w.ID }); i >= 0 {
		list[i] = w
	} else {
		list = append(list, w)
	}
	return s.saveLocked(list)
}

func (s *Store) drop(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveLocked(slices.DeleteFunc(slices.Clone(s.list), func(w Worktree) bool { return w.ID == id }))
}

func (s *Store) saveLocked(list []Worktree) error {
	body, err := json.MarshalIndent(saved{list}, "", "  ")
	if err == nil {
		err = session.WriteFile(s.cfg.Store, body)
	}
	if err != nil {
		return fmt.Errorf("Cannot save the list of worktrees: %w", err)
	}
	s.list = list
	return nil
}

// List returns all worktrees, the oldest first.
func (s *Store) List() []Worktree {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.list)
}

// Get returns the worktree with an ID.
func (s *Store) Get(id string) (Worktree, error) {
	for _, w := range s.List() {
		if w.ID == id {
			return w, nil
		}
	}
	return Worktree{}, errors.New("The worktree is not there anymore.")
}

// Lookup is session.Config.Worktree. It only compares paths, because it is called often.
func (s *Store) Lookup(path string) (session.Worktree, bool) {
	path = filepath.Clean(path)
	if !inFolder(path, s.cfg.Folder) {
		return session.Worktree{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, w := range s.list {
		if inFolder(path, w.Path) {
			return session.Worktree{ID: w.ID, ProjectID: w.ProjectID, Path: w.Path, Branch: w.Branch}, true
		}
	}
	return session.Worktree{}, true
}

// Repo is a repository of a project that a worktree can be made from.
type Repo struct {
	// Path is the top folder of the repository.
	Path string `json:"path"`
	Name string `json:"name"`
	// Subfolder is where the folder of the project is in it, or "".
	Subfolder string `json:"subfolder"`
}

// Repos is what a project offers for a new worktree.
type Repos struct {
	Repos []Repo `json:"repos"`
	// Problem says why none can be made although the folder has a repository, or "".
	Problem string `json:"problem"`
}

// Repos finds the repositories of a project: the one that its folder is in, or else those directly in
// its folder. A repository without a commit is left out.
func (s *Store) Repos(ctx context.Context, folder string) (Repos, error) {
	out := Repos{Repos: []Repo{}}
	real, err := filepath.EvalSymlinks(folder)
	if err != nil {
		return out, err
	}
	var candidates []string
	if hasGit(real) {
		candidates = []string{real}
	} else {
		entries, err := os.ReadDir(real)
		if err != nil {
			return out, err
		}
		for _, e := range entries {
			if dir := filepath.Join(real, e.Name()); e.IsDir() && hasGit(dir) {
				candidates = append(candidates, dir)
			}
		}
	}
	parent := false
	if len(candidates) == 0 {
		// A subfolder of a repository.
		for dir := real; dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
			if hasGit(dir) {
				candidates, parent = []string{real}, true
				break
			}
		}
	}
	if len(candidates) == 0 {
		return out, nil
	}
	if _, err := s.program(ctx); err != nil {
		out.Problem = err.Error()
		return out, nil
	}
	for _, dir := range candidates {
		text, err := s.line(ctx, repository(dir), "rev-parse", "--verify", "--show-toplevel", "--show-prefix", "HEAD^{commit}")
		if err != nil {
			// Such as a repository of another user, which git refuses, or one without a commit.
			if len(candidates) == 1 && !notFound(err) && !strings.Contains(err.Error(), "Needed a single revision") {
				out.Problem = err.Error()
			}
			continue
		}
		lines := strings.Split(text, "\n")
		if len(lines) != 3 {
			continue
		}
		top := filepath.Clean(filepath.FromSlash(lines[0]))
		r := Repo{Path: top, Name: filepath.Base(top), Subfolder: filepath.FromSlash(strings.TrimSuffix(lines[1], "/"))}
		if parent || same(top, dir) {
			out.Repos = append(out.Repos, r)
		}
	}
	return out, nil
}

func hasGit(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, ".git"))
	return err == nil
}

func isFolder(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}

// DefaultBranch returns a branch for a terminal that does not exist yet.
func (s *Store) DefaultBranch(ctx context.Context, repo, terminal string) (string, error) {
	base := "foxterm/" + terminal
	name := base
	for n := 2; ; n++ {
		exists, _, err := s.branch(ctx, repo, name)
		if err != nil || !exists {
			return name, err
		}
		if n > 1000 {
			return "", errors.New("There are too many branches with this name. Choose another one.")
		}
		name = base + "-" + strconv.Itoa(n)
	}
}

// branch returns whether a branch exists, and its commit.
func (s *Store) branch(ctx context.Context, repo, name string) (bool, string, error) {
	oid, err := s.line(ctx, repository(repo), "rev-parse", "--verify", "-q", "refs/heads/"+name)
	if notFound(err) {
		return false, "", nil
	}
	return err == nil, oid, err
}

// checkBranch rejects a name that git would not take as it is, or could take as an option.
func (s *Store) checkBranch(ctx context.Context, repo, name string) error {
	invalid := fmt.Errorf("%q is not a branch name that Git accepts.", name)
	if name == "" || strings.HasPrefix(name, "-") || strings.ContainsAny(name, "\x00\r\n") {
		return invalid
	}
	// With --branch, git also expands names such as @{-1}, so the answer must be the same.
	out, err := s.line(ctx, repository(repo), "check-ref-format", "--branch", name)
	if _, failed := errors.AsType[*gitError](err); failed || err == nil && out != name {
		return invalid
	} else if err != nil {
		return err
	}
	exists, _, err := s.branch(ctx, repo, name)
	if err == nil && exists {
		return fmt.Errorf("The branch %q already exists. Choose another name.", name)
	}
	return err
}

var notPortable = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// folderName is the name of the folder of a worktree, after the one of its repository.
func folderName(repo string) string {
	name := strings.Trim(notPortable.ReplaceAllString(filepath.Base(repo), "-"), ".-")
	name = strings.TrimRight(name[:min(len(name), 40)], ".-")
	return cmp.Or(name, "repo")
}

var idRE = regexp.MustCompile(`^[a-z2-7]{8}$`)

// Create makes a worktree on a new branch, from the commit that the repository is at. Only committed
// files are in it. If it fails, no worktree and no branch stay behind.
func (s *Store) Create(ctx context.Context, projectID, projectFolder, repo, branch string) (Worktree, error) {
	s.changing.Lock()
	defer s.changing.Unlock()
	found, err := s.Repos(ctx, projectFolder)
	if err != nil {
		return Worktree{}, err
	}
	if found.Problem != "" {
		return Worktree{}, errors.New(found.Problem)
	}
	i := slices.IndexFunc(found.Repos, func(r Repo) bool { return r.Path == repo })
	if i < 0 {
		return Worktree{}, errors.New("The project has no such repository with a commit.")
	}
	r := found.Repos[i]
	if err := s.checkBranch(ctx, r.Path, branch); err != nil {
		return Worktree{}, err
	}
	head, err := s.line(ctx, repository(r.Path), "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return Worktree{}, err
	}
	id := strings.ToLower(rand.Text()[:8])
	parent := filepath.Join(s.cfg.Folder, id)
	w := Worktree{
		ID: id, ProjectID: projectID, Repo: r.Path, Path: filepath.Join(parent, folderName(r.Path)),
		Branch: branch, Base: head, Subfolder: r.Subfolder, Created: time.Now().UTC().Truncate(time.Second),
	}
	if runtime.GOOS == "windows" && len(w.Path) > maxWindowsPath {
		return Worktree{}, fmt.Errorf("The path of the worktree would be too long for Windows: %s", w.Path)
	}
	// Mkdir fails if the folder exists, so what is cleaned up below is only ever what was made here.
	if err := os.Mkdir(parent, 0o700); err != nil {
		return Worktree{}, err
	}
	// Listed before git starts, so that a crash leaves nothing that the user cannot see.
	if err := s.put(w); err != nil {
		os.Remove(parent)
		return Worktree{}, err
	}
	_, err = s.git(ctx, repository(r.Path), "worktree", "add", "--no-checkout", "-b", branch, "--", w.Path, head)
	if err == nil {
		err = s.fill(ctx, w)
	}
	if err != nil {
		// Also if the caller has given up meanwhile.
		s.discard(context.WithoutCancel(ctx), w)
		return Worktree{}, createError(err)
	}
	return w, nil
}

func createError(err error) error {
	text := err.Error()
	switch {
	case strings.Contains(text, "Filename too long"):
		return fmt.Errorf("Git could not make the worktree, because a path is too long: %w", err)
	case strings.Contains(text, "Could not reset index file") || strings.Contains(text, "unable to read"):
		return fmt.Errorf("Git could not fill the worktree. A partial clone must already have all files of the current commit: %w", err)
	}
	return fmt.Errorf("Git could not make the worktree: %w", err)
}

// fill checks out the files of a worktree that was made without them. The config is read inside it
// first, because an includeIf can be true only there.
func (s *Store) fill(ctx context.Context, w Worktree) error {
	at, err := s.inside(ctx, w)
	if err != nil {
		return err
	}
	_, err = s.git(ctx, at, "reset", "-q", "--hard", "--no-recurse-submodules")
	return err
}

// Discard removes a worktree and its branch right after Create, when nothing has run in it yet.
func (s *Store) Discard(ctx context.Context, w Worktree) {
	s.changing.Lock()
	defer s.changing.Unlock()
	s.discard(ctx, w)
}

func (s *Store) discard(ctx context.Context, w Worktree) {
	parent := filepath.Dir(w.Path)
	if !s.made(w) {
		return
	}
	if err := os.RemoveAll(parent); err != nil {
		log.Printf("cannot remove a worktree that was not made: %v", err)
		return // it stays in the list, so that the user can remove it
	}
	// Also works for a folder that is gone, unlike prune it touches no other worktree.
	if _, err := s.git(ctx, repository(w.Repo), "worktree", "remove", "--force", "--", w.Path); err != nil {
		log.Printf("no worktree to unregister: %v", err)
	}
	// Only a branch that has no commit of its own, so that nothing can be lost.
	if exists, oid, err := s.branch(ctx, w.Repo, w.Branch); err == nil && exists && oid == w.Base {
		if _, err := s.git(ctx, repository(w.Repo), "branch", "-D", "--", w.Branch); err != nil {
			log.Printf("cannot delete the branch of a worktree that was not made: %v", err)
		}
	}
	if err := s.drop(w.ID); err != nil {
		log.Print(err)
	}
}

// made reports whether the path of a worktree is one that FoxTerm makes. A list that was edited by
// hand can have any path.
func (s *Store) made(w Worktree) bool {
	parent := filepath.Dir(w.Path)
	name := filepath.Base(w.Path)
	return idRE.MatchString(w.ID) && filepath.Base(parent) == w.ID && filepath.Dir(parent) == s.cfg.Folder &&
		filepath.Clean(w.Path) == w.Path && name != ".." && name != "."
}

// commonDir is the git folder of a repository.
func (s *Store) commonDir(ctx context.Context, repo string) (string, error) {
	dir, err := s.line(ctx, repository(repo), "rev-parse", "--git-common-dir")
	if err != nil {
		return "", err
	}
	return resolve(repo, dir)
}

// resolve returns the folder of a path that is relative to base or absolute, without links.
func resolve(base, path string) (string, error) {
	path = filepath.FromSlash(path)
	if !filepath.IsAbs(path) {
		path = filepath.Join(base, path)
	}
	return filepath.EvalSymlinks(path)
}

// gitLink returns the git folder that the .git file of a worktree names. It may not exist.
func gitLink(worktree string) (string, error) {
	file := filepath.Join(worktree, ".git")
	st, err := os.Lstat(file)
	if err != nil {
		return "", err
	}
	if !st.Mode().IsRegular() || st.Size() > 64<<10 {
		return "", errors.New("Its .git file is not the one of a worktree.")
	}
	body, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	dir, ok := strings.CutPrefix(strings.TrimRight(string(body), "\r\n"), "gitdir: ")
	if !ok {
		return "", errors.New("Its .git file is not the one of a worktree.")
	}
	dir = filepath.FromSlash(dir)
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(worktree, dir)
	}
	return filepath.Clean(dir), nil
}

// linksBack reports whether a git folder of a worktree belongs to the worktree in path.
func linksBack(gitDir, path string) bool {
	body, err := os.ReadFile(filepath.Join(gitDir, "gitdir"))
	if err != nil {
		return false
	}
	file := filepath.FromSlash(strings.TrimRight(string(body), "\r\n"))
	if !filepath.IsAbs(file) {
		file = filepath.Join(gitDir, file)
	}
	a, errA := os.Stat(file)
	b, errB := os.Stat(filepath.Join(path, ".git"))
	return errA == nil && errB == nil && os.SameFile(a, b)
}

// inside returns the place of a worktree, after checking that its folder is still the worktree of its
// repository.
func (s *Store) inside(ctx context.Context, w Worktree) (place, error) {
	common, err := s.commonDir(ctx, w.Repo)
	if err != nil {
		return place{}, fmt.Errorf("Git cannot read the repository %s: %w", w.Repo, err)
	}
	link, err := gitLink(w.Path)
	if err != nil {
		return place{}, fmt.Errorf("The folder is not a worktree anymore: %w", err)
	}
	gitDir, err := filepath.EvalSymlinks(link)
	if err != nil || !same(filepath.Dir(gitDir), filepath.Join(common, "worktrees")) || !linksBack(gitDir, w.Path) {
		return place{}, fmt.Errorf("The folder is not a worktree of %s anymore. If you moved the repository, run \"git worktree repair\" in it.", w.Repo)
	}
	return place{dir: w.Path, gitDir: gitDir, workTree: w.Path}, nil
}

// Moved is called when a project has got another folder. If the repository of a worktree has moved
// with it, the worktree is told where it is now.
func (s *Store) Moved(ctx context.Context, projectID, from, to string) {
	// Without waiting for a checkout that runs, if there is nothing to repair.
	broken := slices.DeleteFunc(s.List(), func(w Worktree) bool { return w.ProjectID != projectID || isFolder(w.Repo) || !s.made(w) })
	if len(broken) == 0 {
		return
	}
	s.changing.Lock()
	defer s.changing.Unlock()
	to, err := filepath.EvalSymlinks(to)
	if err != nil {
		return
	}
	for _, w := range broken {
		repo := ""
		if w.Subfolder == "" {
			// The folder of the project was the repository, or had it in it.
			if rel, err := filepath.Rel(from, w.Repo); err == nil && filepath.IsLocal(rel) {
				repo = filepath.Join(to, rel)
			} else if samePath(filepath.Base(from), filepath.Base(w.Repo)) {
				repo = to
			}
		} else if top, ok := strings.CutSuffix(to, string(filepath.Separator)+w.Subfolder); ok {
			repo = top
		}
		if repo == "" || !hasGit(repo) {
			continue
		}
		// Only the same repository knows this worktree by the name that it had.
		common, err := s.commonDir(ctx, repo)
		if err != nil {
			continue
		}
		link, err := gitLink(w.Path)
		if err != nil || !linksBack(filepath.Join(common, "worktrees", filepath.Base(link)), w.Path) {
			continue
		}
		if _, err := s.git(ctx, repository(repo), "worktree", "repair", w.Path); err != nil {
			log.Printf("cannot repair a worktree: %v", err)
			continue
		}
		w.Repo = repo
		if err := s.put(w); err != nil {
			log.Print(err)
		}
	}
}

// samePath compares clean paths. Windows ignores the case of letters.
func samePath(a, b string) bool {
	return a == b || runtime.GOOS == "windows" && strings.EqualFold(a, b)
}

// same is samePath for folders that exist, which can have more than one name.
func same(a, b string) bool {
	if samePath(a, b) {
		return true
	}
	x, errX := os.Stat(a)
	y, errY := os.Stat(b)
	return errX == nil && errY == nil && os.SameFile(x, y)
}

// inFolder reports whether path is folder or something in it.
func inFolder(path, folder string) bool {
	rel, err := filepath.Rel(folder, path)
	return err == nil && (rel == "." || filepath.IsLocal(rel))
}
