// Package files reads the folders and files of a project for the user, and nothing outside of it.
//
// The paths are relative to the project folder and separated by "/" on every system. Only regular
// files and folders are read, and never more than a limited part of them.
//
// Nothing here is logged, and no error names a file, because errors can end up in a log.
//
// Package os.Root keeps all access inside the folder, except for what is mounted in it. The folder can
// change at any moment, so what is opened is checked again, and not only the name that led there.
package files

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"foxterm/internal/domain/files"
)

const (
	// maxScan is how many entries of a folder are looked at to choose the ones to return.
	maxScan  = 100_000
	maxPath  = 4096
	maxParts = 255
	maxLinks = 40
	// Following the links of a folder to see which lead to folders is limited, because each one
	// can take long.
	maxFollowed = 1000
	followTime  = 500 * time.Millisecond
)

// List returns the content of one folder of the project in dir. An empty name is dir itself.
func List(dir, name string) (files.Listing, error) {
	root, resolved, _, err := resolve(dir, cmp.Or(name, "."))
	if err != nil {
		return files.Listing{}, err
	}
	defer root.Close()
	f, _, err := openResolved(root, resolved, true)
	if err != nil {
		return files.Listing{}, err
	}
	defer f.Close()

	out := files.Listing{Entries: []files.Entry{}}
	links := map[string]bool{}
	for scanned := 0; ; {
		batch, err := f.ReadDir(1000)
		for _, d := range batch {
			// A name that is not UTF-8 cannot be sent to the page and back.
			if !utf8.ValidString(d.Name()) {
				out.Truncated = true
				continue
			}
			if d.Type()&fs.ModeSymlink != 0 {
				links[d.Name()] = true
			}
			out.Entries = append(out.Entries, files.Entry{Name: d.Name(), Dir: d.IsDir()})
		}
		scanned += len(batch)
		if err == io.EOF {
			break
		}
		if err != nil {
			return files.Listing{}, fail(err)
		}
		if scanned >= maxScan {
			out.Truncated = true
			break
		}
	}
	slices.SortFunc(out.Entries, func(a, b files.Entry) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), strings.Compare(a.Name, b.Name))
	})
	followLinks(root, resolved, out.Entries, links)
	slices.SortStableFunc(out.Entries, func(a, b files.Entry) int {
		switch {
		case a.Dir == b.Dir:
			return 0
		case a.Dir:
			return -1
		}
		return 1
	})
	if len(out.Entries) > files.MaxEntries {
		out.Entries, out.Truncated = out.Entries[:files.MaxEntries], true
	}
	return out, nil
}

// followLinks marks the links that lead to folders of the project. After a while, the rest stay as
// they are, like files.
func followLinks(root *os.Root, folder string, entries []files.Entry, links map[string]bool) {
	start, followed := time.Now(), 0
	for i, e := range entries {
		if followed == len(links) || followed == maxFollowed || time.Since(start) > followTime {
			return
		}
		if links[e.Name] {
			followed++
			info, err := root.Stat(path.Join(folder, e.Name))
			entries[i].Dir = err == nil && info.IsDir()
		}
	}
}

// Read returns one file of the project in dir. The text of a file with a secret name is only
// returned if reveal is true, which is for when the user asks to see it.
func Read(dir, name string, reveal bool) (files.File, error) {
	root, resolved, secret, err := resolve(dir, name)
	if err != nil {
		return files.File{}, err
	}
	defer root.Close()
	f, info, err := openResolved(root, resolved, false)
	if err != nil {
		return files.File{}, err
	}
	defer f.Close()

	out := files.File{Size: info.Size(), Secret: secret || secretAsOpened(root, f, resolved)}
	if resolved != name {
		out.LinkedTo = resolved
	}
	if out.Secret && !reveal {
		return out, nil
	}
	if err := fill(&out, f); err != nil {
		return files.File{}, err
	}
	return out, nil
}

// IsFile reports whether name is a file of the project in dir that Read would open. Nothing of it is
// opened or read.
func IsFile(dir, name string) bool {
	root, resolved, _, err := resolve(dir, name)
	if err != nil {
		return false
	}
	defer root.Close()
	info, err := root.Lstat(resolved)
	return err == nil && info.Mode().IsRegular()
}

// fill reads the text of a file from r.
func fill(f *files.File, r io.Reader) error {
	data, err := io.ReadAll(io.LimitReader(r, files.MaxSize+1))
	if err != nil {
		return fail(err)
	}
	truncated := len(data) > files.MaxSize
	if truncated {
		data = wholeRunes(data[:files.MaxSize])
	}
	if bytes.IndexByte(data, 0) >= 0 {
		f.Binary = true
		return nil
	}
	f.Truncated = truncated
	if !utf8.Valid(data) {
		f.Replaced = true
		data = bytes.ToValidUTF8(data, []byte("\uFFFD"))
	}
	f.Text = string(data)
	return nil
}

// wholeRunes drops a character that was cut in half at the end.
func wholeRunes(data []byte) []byte {
	for i := len(data) - 1; i >= 0 && i >= len(data)-utf8.UTFMax; i-- {
		if utf8.RuneStart(data[i]) {
			if !utf8.FullRune(data[i:]) {
				return data[:i]
			}
			break
		}
	}
	return data
}

// resolve opens the project folder and follows the links in name, which the caller got from outside.
// The result has no links, so that what is checked for secrets is what gets opened. secret tells if
// name, or anything that it leads through, has a secret name. The caller closes root.
func resolve(dir, name string) (root *os.Root, resolved string, secret bool, err error) {
	// Localize also rejects what only one system cannot have, such as NUL and device names.
	if _, err := filepath.Localize(name); err != nil || len(name) > maxPath || !portable(name) {
		return nil, "", false, files.ErrPath
	}
	root, err = openRoot(dir)
	if err != nil {
		return nil, "", false, fail(err)
	}
	resolved, secret, err = follow(root, filepath.ToSlash(dir), name)
	if err == nil {
		var yes bool
		if yes, err = isHidden(root, dir, resolved); yes {
			err = files.ErrHidden
		}
	}
	if err != nil {
		root.Close()
		return nil, "", false, err
	}
	return root, resolved, secret, nil
}

func follow(root *os.Root, dir, name string) (string, bool, error) {
	// With the folder of the project, because some names are only secret in certain folders.
	secretName := func(p string) bool { return files.IsSecret(path.Join(dir, p)) }
	secret := secretName(name)
	parts, links := strings.Split(name, "/"), 0
	if len(parts) > maxParts {
		return "", false, files.ErrPath
	}
	var done []string
	for len(parts) > 0 {
		part := parts[0]
		parts = parts[1:]
		switch part {
		case "", ".":
			continue
		case "..": // only from the target of a link
			if len(done) == 0 {
				return "", false, files.ErrPath
			}
			done = done[:len(done)-1]
			continue
		}
		next := path.Join(path.Join(done...), part)
		info, err := root.Lstat(next)
		if err != nil {
			return "", false, fail(err)
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			done = append(done, part)
			continue
		}
		// Also with the rest of the path, because the link can stand for a folder whose name is what
		// makes the file secret.
		secret = secret || secretName(next) || secretName(path.Join(next, strings.Join(parts, "/")))
		target, err := root.Readlink(next)
		if err != nil {
			return "", false, fail(err)
		}
		links++
		if links > maxLinks || filepath.IsAbs(target) || strings.HasPrefix(filepath.ToSlash(target), "/") {
			return "", false, files.ErrPath
		}
		parts = append(strings.Split(filepath.ToSlash(target), "/"), parts...)
		if len(done)+len(parts) > maxParts {
			return "", false, files.ErrPath
		}
	}
	resolved := cmp.Or(path.Join(done...), ".")
	return resolved, secret || secretName(resolved), nil
}

// opened checks what has been opened, because the name may lead to something else by then.
func opened(f *os.File, dir bool) (*os.File, fs.FileInfo, error) {
	info, err := f.Stat()
	if err != nil {
		err = fail(err)
	} else {
		err = checkType(info, dir)
	}
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, info, nil
}

func checkType(info fs.FileInfo, dir bool) error {
	switch {
	case dir && !info.IsDir():
		return files.ErrNotFolder
	case !dir && !info.Mode().IsRegular():
		return files.ErrNotFile
	}
	return nil
}

// fail drops the name of the file from an error.
func fail(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		err = pe.Err
	}
	return fmt.Errorf("Cannot read: %w", err)
}
