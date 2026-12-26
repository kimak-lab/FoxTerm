package worktree_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// trap makes programs that record that they ran. A repository that FoxTerm opens must run none.
type trap struct {
	t         *testing.T
	dir, file string
}

func newTrap(t *testing.T) *trap {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the programs of the test are shell scripts")
	}
	dir := folder(t)
	return &trap{t, filepath.Join(dir, "programs"), filepath.Join(dir, "ran")}
}

// program writes a program that records tag. body is what it does after that.
func (p *trap) program(path, tag, body string) string {
	p.t.Helper()
	if path == "" {
		path = filepath.Join(p.dir, tag)
	}
	write(p.t, path, fmt.Sprintf("#!/bin/sh\necho '%s' >> '%s'\n%s\n", tag, p.file, body))
	if err := os.Chmod(path, 0o700); err != nil {
		p.t.Fatal(err)
	}
	return path
}

// ran returns what ran since the last call.
func (p *trap) ran() []string {
	body, _ := os.ReadFile(p.file)
	os.Remove(p.file)
	out := strings.Fields(string(body))
	slices.Sort(out)
	return slices.Compact(out)
}

func (p *trap) none(step string) {
	p.t.Helper()
	if got := p.ran(); len(got) != 0 {
		p.t.Errorf("%s ran %v", step, got)
	}
}

var hooks = []string{"post-checkout", "reference-transaction", "post-index-change", "pre-auto-gc", "post-rewrite", "fsmonitor-watchman"}

// hostile makes a repository whose config names a program wherever it can.
func (f *fixture) hostile(p *trap) string {
	t := f.t
	t.Helper()
	sub := f.repo(folder(t))
	repo := folder(t)
	write(t, filepath.Join(repo, ".gitattributes"), "*.dat filter=evil\n*.inc filter=included\n*.lfs filter=own\n*.cnd filter=conditional\n*.wt filter=inworktree\n*.sp filter=a=b\n")
	for _, name := range []string{"b.dat", "c.inc", "d.lfs", "e.cnd", "f.wt", "g.sp"} {
		write(t, filepath.Join(repo, name), name+"\n")
	}
	p.program(filepath.Join(repo, ".husky", "post-checkout"), "tracked-hook", "")
	f.repo(repo)
	f.git(repo, "submodule", "add", "-q", sub, "lib")
	f.git(repo, "commit", "-qm", "submodule")

	// A filter that the user has set up, as git lfs install does: it does run.
	f.git(repo, "config", "--global", "filter.own.smudge", p.program("", "global-filter", "cat"))
	for _, name := range hooks {
		p.program(filepath.Join(repo, ".git", "hooks", name), "hook:"+name, "")
	}
	set := func(key, value string) { f.git(repo, "config", key, value) }
	set("core.fsmonitor", p.program("", "core.fsmonitor", "printf '/\\0'"))
	set("core.sshCommand", p.program("", "core.sshCommand", ""))
	set("core.pager", p.program("", "core.pager", "cat"))
	set("diff.external", p.program("", "diff.external", ""))
	set("gpg.program", p.program("", "gpg.program", "exit 1"))
	set("log.showSignature", "true")
	for name, keys := range map[string][]string{"evil": {"smudge", "clean"}, "a=b": {"smudge", "clean"}, "own": {"smudge", "clean"}} {
		for _, key := range keys {
			set("filter."+name+"."+key, p.program("", "filter:"+name+"."+key, "cat"))
		}
	}
	set("filter.evil.required", "true")
	set("filter.evil.process", p.program("", "filter:evil.process", "exit 1"))

	// Config from a file that is included, also only in the new worktree.
	include := func(name, filter string) {
		write(t, filepath.Join(repo, ".git", name), fmt.Sprintf("[filter %q]\n\tsmudge = %s\n\tclean = %s\n", filter,
			p.program("", "filter:"+filter+".smudge", "cat"), p.program("", "filter:"+filter+".clean", "cat")))
	}
	include("plain-inc", "included")
	include("branch-inc", "conditional")
	include("dir-inc", "inworktree")
	set("include.path", "plain-inc")
	set("includeIf.onbranch:work*.path", "branch-inc")
	set("includeIf.gitdir:**/.git/worktrees/**.path", "dir-inc")

	// Hooks in config, which Git 2.54 and newer run.
	for i, event := range []string{"post-checkout", "reference-transaction", "post-index-change"} {
		name := []string{"a", "x=y z", "c.d"}[i]
		set("hook."+name+".command", p.program("", "config-hook:"+event, ""))
		set("hook."+name+".event", event)
	}
	// A submodule that names programs.
	lib := filepath.Join(repo, "lib")
	f.git(lib, "config", "core.fsmonitor", p.program("", "submodule-fsmonitor", "printf '/\\0'"))
	f.git(lib, "config", "filter.evil.clean", p.program("", "submodule-clean", "cat"))
	p.ran()
	return repo
}

func TestRepositoryProgramsDoNotRun(t *testing.T) {
	p := newTrap(t)
	f := newFixture(t)
	repo := f.hostile(p)

	found, err := f.Repos(ctx, repo)
	if err != nil || len(found.Repos) != 1 {
		t.Fatal(found, err)
	}
	p.none("finding repositories")
	w := f.create(repo, "work")
	if got := p.ran(); !slices.Equal(got, []string{"global-filter"}) {
		t.Errorf("making a worktree ran %v", got)
	}
	// The files are there as they are committed.
	for _, name := range []string{"b.dat", "c.inc", "e.cnd", "f.wt", "g.sp"} {
		if got := strings.TrimSpace(read(t, filepath.Join(w.Path, name))); got != name {
			t.Errorf("%s: %q", name, got)
		}
	}

	// Changed files make git run clean filters, unless they are off.
	for _, name := range []string{"b.dat", "c.inc", "e.cnd", "f.wt", "g.sp", "a.txt"} {
		write(t, filepath.Join(w.Path, name), "other\n")
	}
	st := f.check(w.ID)
	p.none("checking")
	if st.Changed.Count != 6 {
		t.Errorf("changed: %+v", st.Changed)
	}

	// Also with a submodule that was filled in the worktree, with programs of its own.
	f.git(w.Path, "-c", "core.hooksPath="+folder(t), "-c", "hook.post-checkout.enabled=false",
		"-c", "hook.reference-transaction.enabled=false", "-c", "hook.post-index-change.enabled=false",
		"-c", "core.fsmonitor=false", "-c", "filter.evil.smudge=", "-c", "filter.evil.process=", "-c", "filter.evil.required=false",
		"submodule", "update", "-q", "--init", "lib")
	lib := filepath.Join(w.Path, "lib")
	f.git(lib, "config", "core.fsmonitor", p.program("", "submodule-fsmonitor", "printf '/\\0'"))
	f.git(lib, "config", "filter.evil.clean", p.program("", "submodule-clean", "cat"))
	write(t, filepath.Join(lib, "a.txt"), "other\n")
	p.ran()
	st = f.check(w.ID)
	p.none("checking with a submodule")
	if !slices.Contains(st.Unchecked.Names, "lib") {
		t.Errorf("unchecked: %+v", st.Unchecked)
	}

	b := f.remove(w.ID)
	p.none("removing")
	if err := f.DeleteBranch(ctx, b.ID, b.Tip); err != nil {
		t.Fatal(err)
	}
	p.none("deleting the branch")

	w = f.create(repo, "work2")
	p.ran()
	if err := os.RemoveAll(w.Path); err != nil {
		t.Fatal(err)
	}
	f.check(w.ID)
	if err := f.Restore(ctx, w.ID); err != nil {
		t.Fatal(err)
	}
	if got := p.ran(); !slices.Equal(got, []string{"global-filter"}) {
		t.Errorf("restoring ran %v", got)
	}
	f.remove(w.ID)
	p.none("removing again")

	// The test would mean nothing if plain git ran nothing here.
	cmd := exec.Command(gitProgram(), "worktree", "add", "-q", filepath.Join(folder(t), "plain"), "-b", "work-plain")
	cmd.Dir, cmd.Env = repo, f.env
	out, _ := cmd.CombinedOutput()
	got := p.ran()
	t.Log("plain git ran", got, string(out))
	if !slices.Contains(got, "core.fsmonitor") || !slices.ContainsFunc(got, func(s string) bool { return strings.HasPrefix(s, "filter:") }) {
		t.Error("the repository of the test names nothing that runs")
	}
}

// A hooks folder of committed files, as husky sets one up.
func TestCommittedHooksDoNotRun(t *testing.T) {
	p := newTrap(t)
	f := newFixture(t)
	repo := folder(t)
	p.program(filepath.Join(repo, ".husky", "post-checkout"), "tracked-hook", "")
	f.repo(repo)
	f.git(repo, "config", "core.hooksPath", ".husky")
	p.ran()
	w := f.create(repo, "work")
	p.none("making a worktree")
	f.remove(w.ID)
	p.none("removing")
}

// A partial clone fetches what is missing, over a transport that the repository names.
func TestNoTransport(t *testing.T) {
	p := newTrap(t)
	f := newFixture(t)
	repo := f.repo(folder(t))
	blob := f.git(repo, "rev-parse", "HEAD:a.txt")
	if err := os.Remove(filepath.Join(repo, ".git", "objects", blob[:2], blob[2:])); err != nil {
		t.Fatal(err)
	}
	for _, kv := range [][2]string{
		{"core.repositoryformatversion", "1"}, {"extensions.partialclone", "origin"}, {"remote.origin.promisor", "true"},
		{"remote.origin.url", "ext::" + p.program("", "transport", "exit 1")}, {"protocol.ext.allow", "always"},
	} {
		f.git(repo, "config", kv[0], kv[1])
	}
	if _, err := f.Create(ctx, "p", repo, repo, "x"); err == nil {
		t.Fatal("made without the file")
	}
	p.none("a checkout that misses a file")
	f.nothingLeft(repo)
}

// core.worktree of a repository must not lead what FoxTerm does to another folder.
func TestWorkTreeElsewhere(t *testing.T) {
	f := newFixture(t)
	repo := f.repo(folder(t))
	victim := folder(t)
	write(t, filepath.Join(victim, "a.txt"), "precious\n")

	w := f.create(repo, "work")
	f.git(repo, "config", "core.worktree", victim)
	write(t, filepath.Join(w.Path, "mine.txt"), "m\n")
	st, err := f.Check(ctx, w.ID)
	if err != nil || !slices.Equal(st.Untracked.Names, []string{"mine.txt"}) || st.Changed.Count != 0 {
		t.Fatal(st, err)
	}
	f.remove(w.ID)

	w2, err := f.Create(ctx, "p", repo, repo, "work2")
	if err == nil {
		// If it is made, then in the worktree, not in the other folder.
		if strings.TrimSpace(read(t, filepath.Join(w2.Path, "a.txt"))) != "a" {
			t.Error("not filled")
		}
	}
	if entries, _ := os.ReadDir(victim); len(entries) != 1 || read(t, filepath.Join(victim, "a.txt")) != "precious\n" {
		t.Fatal("the other folder has changed")
	}
}
