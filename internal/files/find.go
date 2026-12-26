package files

import (
	"context"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Variables for the tests.
var (
	// maxFound is how many files Find returns at most, and maxFoundBytes how long their paths are
	// together at most.
	maxFound      = 100_000
	maxFoundBytes = 8 << 20
	// maxWalked is how many files and folders Find looks at, also the ones that it leaves out.
	maxWalked = 500_000
	// findTime is how long Find looks at most.
	findTime = 5 * time.Second
)

// What version control systems keep their own data in. It is never found.
var vcsNames = []string{".git", ".hg", ".svn"}

// Found is the files of a project, to search by name.
type Found struct {
	// Files are paths relative to the project folder. The ones in folders higher up come first.
	Files []string `json:"files"`
	// Truncated tells that the project has files that are not here: there are too many, or looking
	// for them took too long.
	Truncated bool `json:"truncated"`
}

type pending struct {
	folder string
	rules  *ignores
}

// Find returns the files of the project in dir. It leaves out what Git ignores, going by the
// .gitignore and exclude files alone: it runs no program, so nothing that a repository says can be
// run. Unlike Git, it also leaves out a tracked file that matches them.
//
// It does not follow links to folders, nor goes into a folder that Hide was called with. A link to a
// file of the project is a file. Folders that cannot be read are left out.
//
// The folders are read level by level, so that what is left out of a project that is too large is
// what is deepest in it.
func Find(ctx context.Context, dir string) (Found, error) {
	root, _, _, err := resolve(dir, ".")
	if err != nil {
		return Found{}, err
	}
	defer root.Close()
	secretFolders, err := hiddenFolders()
	if err != nil {
		return Found{}, err
	}

	deadline := time.Now().Add(findTime)
	// late is asked before each thing that can take long.
	late := func() bool { return ctx.Err() != nil || time.Now().After(deadline) }

	out := Found{Files: []string{}}
	ignored := newIgnorer(dir)
	walked, size, followed := 0, 0, 0
	queue := []pending{{".", ignored.above()}}
	for next := 0; next < len(queue); next++ {
		folder, rules := queue[next].folder, queue[next].rules
		queue[next] = pending{}
		if late() {
			out.Truncated = true
			break
		}
		entries, info, complete, err := readFolder(root, folder, min(maxScan, maxWalked-walked), late)
		if err != nil {
			if folder == "." {
				return Found{}, err
			}
			continue // It may not be read, or it is not there anymore.
		}
		if slices.ContainsFunc(secretFolders, func(f fs.FileInfo) bool { return os.SameFile(f, info) }) {
			continue
		}
		walked += len(entries)
		out.Truncated = out.Truncated || !complete
		slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
		rules = ignored.enter(root, folder, entries, rules)

		prefix := ""
		if folder != "." {
			prefix = folder + "/"
		}
		parts := strings.Count(prefix, "/") + 1
		for _, d := range entries {
			if late() {
				out.Truncated = true
				break
			}
			name, isDir := d.Name(), d.IsDir()
			p := prefix + name
			// A name that is not UTF-8 cannot be sent to the page and back, and a longer path cannot
			// be opened.
			if !utf8.ValidString(name) || len(p) > maxPath || parts > maxParts {
				out.Truncated = true
				continue
			}
			// Also the file ".git" that stands for the folder in a submodule.
			if slices.ContainsFunc(vcsNames, func(v string) bool { return strings.EqualFold(v, name) }) {
				continue
			}
			link := d.Type()&fs.ModeSymlink != 0
			// Not pipes, sockets, devices, or the junctions of Windows.
			if !isDir && !link && !d.Type().IsRegular() {
				continue
			}
			if rules.ignore(p, name, isDir) {
				continue
			}
			if isDir {
				queue = append(queue, pending{p, rules})
				continue
			}
			if link {
				// A link to a folder is not followed. os.Root refuses one that leads outside.
				if followed == maxFollowed {
					out.Truncated = true
					continue
				}
				followed++
				if info, err := root.Stat(p); err != nil || !info.Mode().IsRegular() {
					continue
				}
			}
			if len(out.Files) >= maxFound || size+len(p) > maxFoundBytes {
				out.Truncated = true
				return out, ctx.Err()
			}
			out.Files = append(out.Files, p)
			size += len(p)
		}
		if walked >= maxWalked {
			out.Truncated = out.Truncated || next+1 < len(queue)
			break
		}
	}
	// Whoever cancelled does not want a part of the answer.
	if err := ctx.Err(); err != nil {
		return Found{}, err
	}
	return out, nil
}

// readFolder returns at most limit entries of a folder, and what the folder is that was opened.
// complete is false if it may have more.
func readFolder(root *os.Root, folder string, limit int, late func() bool) (entries []fs.DirEntry, info fs.FileInfo, complete bool, err error) {
	f, info, err := openResolved(root, folder, true)
	if err != nil {
		return nil, nil, false, err
	}
	defer f.Close()
	for !late() {
		batch, err := f.ReadDir(1000)
		entries = append(entries, batch...)
		if len(entries) > limit {
			return entries[:limit], info, false, nil
		}
		if err == io.EOF {
			return entries, info, true, nil
		}
		if err != nil {
			return entries, info, false, nil
		}
	}
	return entries, info, false, nil
}
