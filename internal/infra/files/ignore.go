package files

// The patterns of .gitignore and exclude files, as "git help ignore" describes them. They only
// decide what Find leaves out: a pattern cannot run anything, or make anything else be read.

import (
	"bytes"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"foxterm/internal/infra/realpath"
)

const (
	// Only the start of a longer file of patterns is used.
	maxIgnoreSize = 256 << 10
	maxPattern    = 1024
	// maxRules is how many patterns are used in one search. Every file is checked against all that
	// apply to it, so more would take too long.
	maxRules = 10_000
)

// Git does not tell the case of letters apart on these systems, unless a repository says otherwise.
var foldIgnore = runtime.GOOS == "windows" || runtime.GOOS == "darwin"

// ignores are the patterns that apply in a folder: those that it adds, and those from around it.
type ignores struct {
	rules []ignoreRule
	// The patterns with a slash are matched against above, followed by the parts of the path from
	// skip on: that is the path from the folder that has the patterns.
	above []string
	skip  int
	outer *ignores
}

type ignoreRule struct {
	// parts is the pattern, split at "/".
	parts []string
	// name tells that only the name of a file has to match, wherever it is.
	name, negate, dirOnly bool
}

// ignorer collects the patterns of one search.
type ignorer struct {
	dir    string
	global []ignoreRule
	count  int
}

func newIgnorer(dir string) *ignorer { return &ignorer{dir: dir} }

// above returns the patterns that apply in the project folder before its own files are read: those
// of the user, and, if the project is a part of a repository, those of the folders around it.
func (g *ignorer) above() *ignores {
	g.global = g.parse(globalExcludes())
	rules := &ignores{rules: g.global}

	dir, err := realpath.Resolve(g.dir)
	if err != nil {
		return rules
	}
	repo, ok := repositoryAround(dir)
	if !ok {
		return rules
	}
	rel, err := filepath.Rel(repo, dir)
	if err != nil {
		return rules
	}
	// Lowest first: the patterns of a folder count for more than those of the folders around it.
	parts := strings.Split(filepath.ToSlash(rel), "/")
	add := func(folder, name string, above []string) {
		root, err := openRoot(folder)
		if err != nil {
			return
		}
		defer root.Close()
		if found := g.parse(readIgnore(root, name)); len(found) > 0 {
			rules = &ignores{rules: found, above: above, outer: rules}
		}
	}
	add(repo, ".git/info/exclude", parts)
	for i := range parts {
		add(filepath.Join(repo, filepath.Join(parts[:i]...)), ".gitignore", parts[i:])
	}
	return rules
}

// repositoryAround returns the folder of the repository that dir is inside of, if it is not one
// itself. It does not look at the home folder or above it: a repository there, as some keep their
// settings in, can ignore everything.
func repositoryAround(dir string) (string, bool) {
	isRepository := func(folder string) bool {
		_, err := os.Lstat(filepath.Join(folder, ".git"))
		return err == nil
	}
	var home fs.FileInfo
	if h, err := os.UserHomeDir(); err == nil {
		home, _ = os.Stat(h)
	}
	for at := dir; !isRepository(at); {
		parent := filepath.Dir(at)
		if parent == at {
			break
		}
		info, err := os.Stat(parent)
		if err != nil || home != nil && os.SameFile(info, home) {
			break
		}
		at = parent
		if isRepository(at) {
			return at, true
		}
	}
	return "", false
}

// globalExcludes returns the patterns of the user for all repositories, from where Git looks for
// them by default.
func globalExcludes() []byte {
	config := os.Getenv("XDG_CONFIG_HOME")
	if config == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil
		}
		config = filepath.Join(home, ".config")
	}
	// Not a project file: a link is followed, as people keep their settings elsewhere.
	name := filepath.Join(config, "git", "ignore")
	if info, err := os.Stat(name); err != nil || !info.Mode().IsRegular() {
		return nil
	}
	f, err := os.Open(name)
	if err != nil {
		return nil
	}
	defer f.Close()
	return readPatterns(f)
}

// readIgnore returns a file of patterns in root, or nothing if it cannot be read. Like Git, it does
// not follow a link.
func readIgnore(root *os.Root, name string) []byte {
	// Also checked here, because openResolved follows links on Windows.
	if info, err := root.Lstat(name); err != nil || info.Mode()&fs.ModeSymlink != 0 {
		return nil
	}
	f, _, err := openResolved(root, name, false)
	if err != nil {
		return nil
	}
	defer f.Close()
	return readPatterns(f)
}

func readPatterns(r io.Reader) []byte {
	data, err := io.ReadAll(io.LimitReader(r, maxIgnoreSize+1))
	if err != nil {
		return nil
	}
	if len(data) > maxIgnoreSize {
		// Without the line that was cut off, which could say something else.
		data = data[:max(bytes.LastIndexByte(data[:maxIgnoreSize], '\n'), 0)]
	}
	return data
}

// enter returns the patterns that apply to what is in a folder of the project, with those of its own.
func (g *ignorer) enter(root *os.Root, folder string, entries []fs.DirEntry, rules *ignores) *ignores {
	has := func(name string) bool {
		_, ok := slices.BinarySearchFunc(entries, name, func(d fs.DirEntry, name string) int { return strings.Compare(d.Name(), name) })
		return ok
	}
	skip := 0
	if folder != "." {
		skip = strings.Count(folder, "/") + 1
	}
	add := func(found []ignoreRule, outer *ignores) {
		if len(found) > 0 {
			rules = &ignores{rules: found, skip: skip, outer: outer}
		}
	}
	if has(".git") {
		// Another repository starts here, and what is around it does not apply to it.
		rules = &ignores{rules: g.global, skip: skip}
		add(g.parse(readIgnore(root, path.Join(folder, ".git/info/exclude"))), rules)
	}
	if has(".gitignore") {
		add(g.parse(readIgnore(root, path.Join(folder, ".gitignore"))), rules)
	}
	return rules
}

// parse returns the patterns of a file, in its order.
func (g *ignorer) parse(data []byte) []ignoreRule {
	var rules []ignoreRule
	for line := range strings.Lines(strings.TrimPrefix(string(data), "\uFEFF")) {
		if g.count >= maxRules {
			break
		}
		line = strings.TrimRight(line, "\r\n")
		// Spaces at the end do not count, unless the first of them is escaped.
		for strings.HasSuffix(line, " ") && !strings.HasSuffix(line, `\ `) {
			line = line[:len(line)-1]
		}
		if line == "" || line[0] == '#' || len(line) > maxPattern {
			continue
		}
		var r ignoreRule
		line, r.negate = strings.CutPrefix(line, "!")
		if trimmed := strings.TrimRight(line, "/"); trimmed != line {
			line, r.dirOnly = trimmed, true
		}
		// A pattern with a slash only counts from the folder of its file.
		r.name = !strings.Contains(line, "/")
		line = strings.TrimPrefix(line, "/")
		if line == "" {
			continue
		}
		if foldIgnore {
			line = strings.ToLower(line)
		}
		// path.Match has one way to say "none of these", and Git has two.
		r.parts = strings.Split(strings.ReplaceAll(line, "[!", "[^"), "/")
		// "a/**" is what is in a, and not a itself.
		if len(r.parts) > 1 && r.parts[len(r.parts)-1] == "**" {
			r.parts = append(r.parts, "*")
		}
		rules = append(rules, r)
		g.count++
	}
	return rules
}

// ignore reports whether the file or folder at p, a path in the project, is left out. The last
// pattern that matches decides.
func (s *ignores) ignore(p, name string, dir bool) bool {
	if foldIgnore {
		p, name = strings.ToLower(p), strings.ToLower(name)
	}
	var parts []string
	for ; s != nil; s = s.outer {
		for i := len(s.rules) - 1; i >= 0; i-- {
			r := &s.rules[i]
			if r.dirOnly && !dir {
				continue
			}
			if r.name {
				if matchPart(r.parts[0], name) {
					return !r.negate
				}
				continue
			}
			if parts == nil {
				parts = strings.Split(p, "/")
			}
			rest := parts[s.skip:]
			if len(s.above) > 0 {
				rest = slices.Concat(s.above, rest)
			}
			if matchParts(r.parts, rest) {
				return !r.negate
			}
		}
	}
	return false
}

// matchPart matches one name. A pattern that makes no sense matches nothing.
func matchPart(pattern, name string) bool {
	// Most patterns are a name, or "*" before the end of one, and these are quicker to compare.
	switch rest, star := strings.CutPrefix(pattern, "*"); {
	case !plain(rest):
	case star:
		return strings.HasSuffix(name, rest)
	default:
		return name == pattern
	}
	ok, err := path.Match(pattern, name)
	return ok && err == nil
}

// plain reports whether a pattern only matches itself.
func plain(pattern string) bool {
	for i := range len(pattern) {
		switch pattern[i] {
		case '*', '?', '[', '\\':
			return false
		}
	}
	return true
}

// matchParts matches a path against a pattern, both split at "/". "**" stands for any number of
// folders. It takes time in proportion to both lengths multiplied, also for a pattern made to be slow.
func matchParts(pattern, names []string) bool {
	p, n, star, from := 0, 0, -1, 0
	for n < len(names) {
		switch {
		case p < len(pattern) && pattern[p] == "**":
			star, from = p, n
			p++
		case p < len(pattern) && matchPart(pattern[p], names[n]):
			p, n = p+1, n+1
		case star >= 0:
			from++
			p, n = star+1, from
		default:
			return false
		}
	}
	for p < len(pattern) && pattern[p] == "**" {
		p++
	}
	return p == len(pattern)
}
