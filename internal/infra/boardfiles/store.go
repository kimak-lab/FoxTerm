// Package boardfiles keeps the boards of organizations on this computer, and writes folders with what is in them.
package boardfiles

import (
	"bufio"
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"foxterm/internal/domain/board"
	"foxterm/internal/infra/storage"
	"foxterm/protocol/api"
)

const (
	// format is another one if a copy of before lacks something that the server has. Then the server sends everything again.
	format = 1
	// perLine is how much one line has after the file was written anew.
	perLine = 500
	// slack is how many bytes the file can have that nobody needs anymore, besides as many as it needs.
	slack = 1 << 20
	// maxImages is how much the images of one organization take that the server has too.
	maxImages = 200 << 20
)

// Store is a folder. It implements board.Store. For each organization, it has:
//
//	copy         one line for each change, the newest last, see line
//	old/N        a copy from before the server was restored
//	drafts/NAME  what the user has not sent
//	waiting/ID   an image that the server does not have yet
//	images/ID    one that it has
//
// A file for each issue would be too many of them. The names of accounts and organizations come from a server, so that the
// folders have hashes of them.
type Store struct {
	folder string

	mu sync.Mutex
	// size has how large each copy was when it was written anew, and now how large it is.
	size, now map[board.Place]int64
}

func New(folder string) *Store {
	return &Store{folder: folder, size: map[board.Place]int64{}, now: map[board.Place]int64{}}
}

type line struct {
	Format  int              `json:"format"`
	Checked time.Time        `json:"checked,omitzero"`
	Changes api.BoardChanges `json:"changes"`
}

func hash(name string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(name)))[:32] }

func (s *Store) account(name string) string { return filepath.Join(s.folder, hash(name)) }

func (s *Store) dir(p board.Place, more ...string) string {
	return filepath.Join(append([]string{s.account(p.Account), hash(p.Org)}, more...)...)
}

func missing(err error) bool { return errors.Is(err, fs.ErrNotExist) }

// read puts the lines of a file together. good is how much of it makes sense.
func read(file string) (c board.Copy, good, size int64, err error) {
	c = board.NewCopy()
	f, err := os.Open(file)
	if err != nil {
		return c, 0, 0, err
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 1<<20)
	for {
		body, err := r.ReadBytes('\n')
		size += int64(len(body))
		if err != nil && err != io.EOF {
			return c, 0, 0, err
		}
		var l line
		if err == io.EOF || json.Unmarshal(body, &l) != nil || l.Format != format {
			rest, err := io.Copy(io.Discard, r)
			return c, good, size + rest, err
		}
		c.Apply(l.Changes)
		c.Checked = l.Checked
		good = size
	}
}

func (s *Store) Load(p board.Place) (board.Copy, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	file := s.dir(p, "copy")
	c, good, size, err := read(file)
	if missing(err) {
		delete(s.size, p)
		delete(s.now, p)
		return c, nil
	} else if err != nil {
		return board.NewCopy(), err
	}
	if c.Tag == "" {
		// What is left of it could have issues that were deleted meanwhile.
		delete(s.size, p)
		delete(s.now, p)
		return board.NewCopy(), os.Remove(file)
	}
	if good < size {
		// The computer was turned off while it was written. The server sends what is missing here.
		if err := os.Truncate(file, good); err != nil {
			return board.NewCopy(), err
		}
	}
	s.size[p], s.now[p] = good/2, good // as if half of it was needed: nobody knows
	return c, nil
}

// lines makes a copy into as few lines as there can be. Until the last one, the copy is not complete, and has nothing that
// makes an app ask for the rest only.
func lines(c *board.Copy) ([]byte, error) {
	var b bytes.Buffer
	x := json.NewEncoder(&b)
	x.SetEscapeHTML(false)
	put := func(ch api.BoardChanges) error { return x.Encode(line{Format: format, Changes: ch}) }
	if err := put(api.BoardChanges{Boards: slices.Collect(maps.Values(c.Boards))}); err != nil {
		return nil, err
	}
	for part := range slices.Chunk(slices.Collect(maps.Values(c.Issues)), perLine) {
		if err := put(api.BoardChanges{Issues: part}); err != nil {
			return nil, err
		}
	}
	for part := range slices.Chunk(slices.Collect(maps.Values(c.Comments)), perLine) {
		if err := put(api.BoardChanges{Comments: part}); err != nil {
			return nil, err
		}
	}
	for part := range slices.Chunk(slices.Collect(maps.Values(c.Images)), perLine) {
		if err := put(api.BoardChanges{Images: part}); err != nil {
			return nil, err
		}
	}
	err := x.Encode(line{Format: format, Checked: c.Checked, Changes: api.BoardChanges{Tag: c.Tag, Last: c.Last}})
	return b.Bytes(), err
}

func (s *Store) Write(p board.Place, c *board.Copy, changes api.BoardChanges) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	file := s.dir(p, "copy")
	if s.now[p] > 2*s.size[p]+slack {
		body, err := lines(c)
		if err != nil {
			return err
		}
		if err := storage.WriteFile(file, body); err != nil {
			return err
		}
		s.size[p], s.now[p] = int64(len(body)), int64(len(body))
		return nil
	}
	changes.Tag, changes.Last, changes.More = c.Tag, c.Last, false
	body, err := json.Marshal(line{format, c.Checked, changes})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.dir(p), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	n, err := f.Write(append(body, '\n'))
	s.now[p] += int64(n)
	return errors.Join(err, f.Close())
}

func (s *Store) SetAside(p board.Place) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	old := s.dir(p, "old")
	if err := os.MkdirAll(old, 0o700); err != nil {
		return err
	}
	list, err := numbers(old)
	if err != nil {
		return err
	}
	next := 1
	if len(list) > 0 {
		next = list[len(list)-1] + 1
	}
	delete(s.size, p)
	delete(s.now, p)
	if err := os.Rename(s.dir(p, "copy"), filepath.Join(old, strconv.Itoa(next))); err != nil && !missing(err) {
		return err
	}
	return nil
}

func numbers(dir string) (out []int, err error) {
	list, err := os.ReadDir(dir)
	if missing(err) {
		return nil, nil
	}
	for _, f := range list {
		if n, err := strconv.Atoi(f.Name()); err == nil {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out, err
}

func (s *Store) Old(p board.Place) (board.Copy, error) {
	out := board.NewCopy()
	list, err := numbers(s.dir(p, "old"))
	if err != nil {
		return out, err
	}
	for _, n := range list {
		c, _, _, err := read(s.dir(p, "old", strconv.Itoa(n)))
		if err != nil {
			return out, err
		}
		maps.Copy(out.Boards, c.Boards) // the later one counts
		maps.Copy(out.Issues, c.Issues)
		maps.Copy(out.Comments, c.Comments)
		maps.Copy(out.Images, c.Images)
	}
	return out, nil
}

func (s *Store) DropOld(p board.Place) error { return os.RemoveAll(s.dir(p, "old")) }

// draft reports whether this is the name of a draft, see board.Draft.Name.
func draft(name string) bool {
	kind, on, _ := strings.Cut(name, "-")
	return board.DraftKind(kind) && api.BoardID(on)
}

func (s *Store) Drafts(p board.Place) (map[string]board.Draft, error) {
	out := map[string]board.Draft{}
	list, err := os.ReadDir(s.dir(p, "drafts"))
	if missing(err) {
		return out, nil
	} else if err != nil {
		return nil, err
	}
	for _, f := range list {
		if !draft(f.Name()) {
			continue // one that was not written to its end
		}
		body, err := os.ReadFile(s.dir(p, "drafts", f.Name()))
		if err != nil {
			return nil, err
		}
		var d board.Draft
		if json.Unmarshal(body, &d) == nil && d.Name() == f.Name() {
			out[f.Name()] = d
		}
	}
	return out, nil
}

func (s *Store) WriteDraft(p board.Place, d board.Draft) error {
	if !draft(d.Name()) {
		return errors.New("this is not the name of a draft")
	}
	body, err := json.Marshal(d)
	if err != nil {
		return err
	}
	return storage.WriteFile(s.dir(p, "drafts", d.Name()), body)
}

func remove(file string) error {
	if err := os.Remove(file); err != nil && !missing(err) {
		return err
	}
	return nil
}

func (s *Store) RemoveDraft(p board.Place, name string) error {
	if !draft(name) {
		return nil
	}
	return remove(s.dir(p, "drafts", name))
}

var errID = errors.New("this is not the ID of an image")

func (s *Store) Wait(p board.Place, id string, data []byte) error {
	if !api.BoardID(id) {
		return errID
	}
	return storage.WriteFile(s.dir(p, "waiting", id), data)
}

// image returns nil if there is none.
func (s *Store) image(p board.Place, folder, id string) ([]byte, error) {
	if !api.BoardID(id) {
		return nil, nil
	}
	body, err := os.ReadFile(s.dir(p, folder, id))
	if missing(err) {
		return nil, nil
	}
	return body, err
}

func (s *Store) Waiting(p board.Place, id string) ([]byte, error) { return s.image(p, "waiting", id) }

func (s *Store) Arrived(p board.Place, id string) error {
	body, err := s.Waiting(p, id)
	if err != nil || body == nil {
		return err
	}
	if err := s.WriteImage(p, id, body); err != nil {
		return err
	}
	return remove(s.dir(p, "waiting", id))
}

func (s *Store) Tidy(p board.Place, before time.Time, needed func(id string) bool) error {
	list, err := os.ReadDir(s.dir(p, "waiting"))
	if missing(err) {
		return nil
	}
	for _, f := range list {
		if info, e := f.Info(); e == nil && info.ModTime().Before(before) && !needed(f.Name()) {
			err = errors.Join(err, remove(s.dir(p, "waiting", f.Name())))
		}
	}
	return err
}

func (s *Store) Image(p board.Place, id string) ([]byte, error) {
	if body, err := s.Waiting(p, id); err != nil || body != nil {
		return body, err
	}
	body, err := s.image(p, "images", id)
	if body != nil {
		_ = os.Chtimes(s.dir(p, "images", id), time.Time{}, time.Now()) // WriteImage removes what nobody has looked at for the longest time
	}
	return body, err
}

func (s *Store) WriteImage(p board.Place, id string, data []byte) error {
	if !api.BoardID(id) {
		return errID
	}
	if err := storage.WriteFile(s.dir(p, "images", id), data); err != nil {
		return err
	}
	return shorten(s.dir(p, "images"), id, maxImages)
}

// shorten removes the oldest files of a folder until the rest is small enough, but not the one called keep.
func shorten(dir, keep string, most int64) error {
	list, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var all []fs.FileInfo
	var size int64
	for _, f := range list {
		if info, err := f.Info(); err == nil {
			all = append(all, info)
			size += info.Size()
		}
	}
	if size <= most {
		return nil
	}
	slices.SortFunc(all, func(a, b fs.FileInfo) int {
		return cmp.Or(a.ModTime().Compare(b.ModTime()), strings.Compare(a.Name(), b.Name()))
	})
	for _, f := range all {
		if size > most && f.Name() != keep {
			size -= f.Size()
			err = errors.Join(err, remove(filepath.Join(dir, f.Name())))
		}
	}
	return err
}

func (s *Store) RemoveImage(p board.Place, id string) error {
	if !api.BoardID(id) {
		return nil
	}
	return errors.Join(remove(s.dir(p, "images", id)), remove(s.dir(p, "waiting", id)))
}

func (s *Store) Keep(account string, orgs ...string) error { return s.only(s.account(account), orgs) }

func (s *Store) Only(accounts ...string) error { return s.only(s.folder, accounts) }

// only removes the folders in dir that belong to nobody of keep. Something that this package has not made stays.
func (s *Store) only(dir string, keep []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	list, err := os.ReadDir(dir)
	if missing(err) {
		return nil
	} else if err != nil {
		return err
	}
	names := map[string]bool{}
	for _, k := range keep {
		names[hash(k)] = true
	}
	for _, f := range list {
		if n := f.Name(); f.IsDir() && len(n) == 32 && strings.Trim(n, "0123456789abcdef") == "" && !names[n] {
			err = errors.Join(err, os.RemoveAll(filepath.Join(dir, n)))
		}
	}
	return err
}

func (s *Store) Rename(from, to string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.size)
	clear(s.now)
	if err := os.Rename(s.account(from), s.account(to)); err != nil && !missing(err) {
		return err
	}
	return nil
}
