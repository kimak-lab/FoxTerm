// Package clipfiles moves the files of a clipboard between two computers. A clipboard only has the places of
// files, which mean nothing on another computer. So the files are sent as a tar archive into a new folder
// there, and the clipboard gets their places in it.
//
// What arrives comes from another computer, so nothing of it is trusted: every name is checked, only files and
// folders are made, and nothing is written outside of the new folder.
package clipfiles

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"foxterm/internal/domain/screen"
)

const (
	// prefix starts the name of each new folder.
	prefix = "copy-"
	// keepFor is how long the files stay. A file manager copies them when they are pasted, but another program
	// may go on using them where they are.
	keepFor = 24 * time.Hour
	// maxEntries limits the files and folders of one copy.
	maxEntries = 200_000
	// reserve is what stays free on the disk.
	reserve = 256 << 20
	// checkEvery is how much is written until the free space is looked at again.
	checkEvery = 64 << 20
)

var (
	errTooMany = errors.New("These are too many files for one copy.")
	errBadName = errors.New("A file has a name that is not allowed here.")
	errChanged = errors.New("A file was changed while it was copied.")
	errNoFiles = errors.New("There are no files to copy.")
)

// System writes into new folders in its own one, which only the user can read.
type System struct {
	folder string
	free   func(folder string) (int64, error)
}

func New(folder string) *System { return &System{folder: folder, free: free} }

// entry is a file or folder that is about to be sent.
type entry struct {
	from string // on this computer
	name string // in the archive
	info fs.FileInfo
}

func (s *System) Pack(ctx context.Context, list []byte) (screen.ClipPack, error) {
	var out screen.ClipPack
	var entries []entry
	names := map[string]bool{}
	for _, from := range paths(list) {
		// A link that was copied itself stands for what it leads to. Links in a folder are left out.
		real, err := filepath.EvalSymlinks(from)
		if err != nil {
			return out, unreadable(from, err)
		}
		top := unique(names, filepath.Base(from))
		err = filepath.WalkDir(real, func(at string, d fs.DirEntry, err error) error {
			if err == nil {
				err = ctx.Err()
			}
			if err != nil {
				return unreadable(at, err)
			}
			if !d.IsDir() && !d.Type().IsRegular() {
				out.Skipped++
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return unreadable(at, err)
			}
			in, err := filepath.Rel(real, at)
			if err != nil {
				return err
			}
			if !d.IsDir() {
				// Now, and not after half of it was sent.
				f, err := os.Open(at)
				if err != nil {
					return unreadable(at, err)
				}
				f.Close()
				out.Count++
				out.Size += info.Size()
			}
			if entries = append(entries, entry{at, path.Join(top, filepath.ToSlash(in)), info}); len(entries) > maxEntries {
				return errTooMany
			}
			return nil
		})
		if err != nil {
			return screen.ClipPack{}, err
		}
	}
	if len(entries) == 0 {
		return out, errNoFiles
	}
	out.Write = func(ctx context.Context, w io.Writer) error { return write(ctx, w, entries) }
	return out, nil
}

// unreadable names the file, but not where it is.
func unreadable(at string, err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, errTooMany) {
		return err
	}
	return fmt.Errorf("“%s” cannot be read.", filepath.Base(at))
}

func write(ctx context.Context, w io.Writer, entries []entry) error {
	t := tar.NewWriter(w)
	buf := make([]byte, 128<<10)
	for _, e := range entries {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		h := &tar.Header{Typeflag: tar.TypeDir, Name: e.name + "/", Mode: 0o700, ModTime: e.info.ModTime(), Format: tar.FormatPAX}
		if e.info.IsDir() {
			if err := t.WriteHeader(h); err != nil {
				return err
			}
			continue
		}
		h.Typeflag, h.Name, h.Size, h.Mode = tar.TypeReg, e.name, e.info.Size(), 0o600|int64(e.info.Mode().Perm()&0o100)
		if err := t.WriteHeader(h); err != nil {
			return err
		}
		if err := writeFile(t, e, buf); err != nil {
			return err
		}
	}
	return t.Close()
}

func writeFile(t *tar.Writer, e entry, buf []byte) error {
	f, err := os.Open(e.from)
	if err != nil {
		return unreadable(e.from, err)
	}
	defer f.Close()
	// It may be something else by now.
	if info, err := f.Stat(); err != nil || !os.SameFile(info, e.info) {
		return errChanged
	}
	n, err := io.CopyBuffer(struct{ io.Writer }{t}, io.LimitReader(f, e.info.Size()), buf)
	if err == nil && n != e.info.Size() {
		return errChanged
	}
	return err
}

// paths returns the files of a text/uri-list that are on this computer.
func paths(list []byte) (out []string) {
	for line := range strings.Lines(string(list)) {
		u, err := url.Parse(strings.TrimSpace(line))
		if err != nil || !strings.EqualFold(u.Scheme, "file") {
			continue
		}
		if host, _ := os.Hostname(); u.Host != "" && u.Host != "localhost" && !strings.EqualFold(u.Host, host) {
			continue
		}
		p := filepath.FromSlash(u.Path)
		if runtime.GOOS == "windows" {
			p = strings.TrimPrefix(p, `\`)
		}
		if p = filepath.Clean(p); filepath.IsAbs(p) && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// unique changes a name that another copied file from another folder has already.
func unique(names map[string]bool, name string) string {
	ext := filepath.Ext(name)
	one := name
	for i := 2; names[one]; i++ {
		one = fmt.Sprintf("%s (%d)%s", strings.TrimSuffix(name, ext), i, ext)
	}
	names[one] = true
	return one
}

func (s *System) HasSpace(size int64) error {
	if err := os.MkdirAll(s.folder, 0o700); err != nil {
		return err
	}
	free, err := s.free(s.folder)
	if err != nil {
		return err
	}
	if size < 0 || free-reserve < size {
		return screen.ErrNoSpace
	}
	return nil
}

func (s *System) Unpack(ctx context.Context, r io.Reader, size int64) (list []byte, err error) {
	if err := s.HasSpace(size); err != nil {
		return nil, err
	}
	folder, err := os.MkdirTemp(s.folder, prefix) // with mode 0700
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			os.RemoveAll(folder)
		}
	}()
	root, err := os.OpenRoot(folder)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	u := unpacking{system: s, ctx: ctx, root: root, left: size, buf: make([]byte, 128<<10)}
	t := tar.NewReader(r)
	for {
		h, err := t.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err == nil {
			err = u.entry(h, t)
		}
		if err != nil {
			return nil, u.why(err)
		}
	}
	// The end of the archive is not the end of what arrives, which must arrive whole.
	if _, err := io.Copy(io.Discard, r); err != nil {
		return nil, err
	}
	if len(u.tops) == 0 {
		return nil, errNoFiles
	}
	for _, top := range u.tops {
		at := filepath.ToSlash(filepath.Join(folder, top))
		if !strings.HasPrefix(at, "/") {
			at = "/" + at
		}
		list = append(list, (&url.URL{Scheme: "file", Path: at}).String()+"\r\n"...)
	}
	return list, nil
}

type unpacking struct {
	system  *System
	ctx     context.Context
	root    *os.Root
	left    int64 // of the size that was announced
	entries int
	written int64 // since the free space was looked at
	tops    []string
	buf     []byte
}

func (u *unpacking) entry(h *tar.Header, r io.Reader) error {
	if u.ctx.Err() != nil {
		return u.ctx.Err()
	}
	if u.entries++; u.entries > maxEntries {
		return errTooMany
	}
	name := strings.TrimSuffix(h.Name, "/")
	if !allowed(name) {
		return errBadName
	}
	top, _, _ := strings.Cut(name, "/")
	if !slices.Contains(u.tops, top) {
		u.tops = append(u.tops, top)
	}
	switch h.Typeflag {
	case tar.TypeDir:
		return u.root.MkdirAll(name, 0o700)
	case tar.TypeReg:
	default:
		return errBadName
	}
	if h.Size < 0 || h.Size > u.left {
		return fmt.Errorf("%w: there is more than was announced", errChanged)
	}
	u.left -= h.Size
	// Not over something that is there: every name comes once.
	f, err := u.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600|fs.FileMode(h.Mode)&0o100)
	if err != nil {
		return err
	}
	_, err = io.CopyBuffer(u.checked(f), struct{ io.Reader }{r}, u.buf)
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	_ = u.root.Chtimes(name, h.ModTime, h.ModTime)
	return nil
}

// why finds the reason of the user or the disk behind an error.
func (u *unpacking) why(err error) error {
	if u.ctx.Err() == nil && (full(err) || u.system.HasSpace(0) != nil) {
		return screen.ErrNoSpace
	}
	return err
}

type checked struct {
	u *unpacking
	f *os.File
}

func (u *unpacking) checked(f *os.File) io.Writer { return checked{u, f} }

func (c checked) Write(b []byte) (int, error) {
	if c.u.written += int64(len(b)); c.u.written >= checkEvery {
		c.u.written = 0
		if err := c.u.system.HasSpace(0); err != nil {
			return 0, err
		}
	}
	return c.f.Write(b)
}

// allowed reports whether a name in an archive can be used for a file here, in or below the new folder.
func allowed(name string) bool {
	if name == "" || !utf8.ValidString(name) || path.Clean(name) != name || !fs.ValidPath(name) || !filepath.IsLocal(filepath.FromSlash(name)) {
		return false
	}
	return !strings.ContainsFunc(name, func(r rune) bool {
		return unicode.IsControl(r) || r == '\\' || runtime.GOOS == "windows" && strings.ContainsRune(`<>:"|?*`, r)
	}) && name != "."
}

func (s *System) Clean() {
	list, err := os.ReadDir(s.folder)
	if err != nil {
		return
	}
	for _, d := range list {
		if info, err := d.Info(); err == nil && d.IsDir() && strings.HasPrefix(d.Name(), prefix) && time.Since(info.ModTime()) > keepFor {
			_ = os.RemoveAll(filepath.Join(s.folder, d.Name()))
		}
	}
}
