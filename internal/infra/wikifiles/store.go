// Package wikifiles keeps the wikis of organizations on this computer, and reads and writes folders with Markdown files.
package wikifiles

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"foxterm/internal/domain/wiki"
	"foxterm/internal/infra/storage"
	"foxterm/protocol/api"
)

// Store is a folder. It implements wiki.Store. For each organization, it has:
//
//	index.json   what wiki.Copy has besides the pages
//	pages/ID     a page
//	old/N/ID     one from before the server was restored
//	drafts/ID    what the user has not saved
//
// The names of accounts and organizations come from a server, so that the folders have hashes of them.
type Store string

type index struct {
	Tag     string    `json:"tag"`
	Last    int64     `json:"last"`
	Checked time.Time `json:"checked"`
	Count   int       `json:"count"`
}

func hash(name string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(name)))[:32] }

func (s Store) account(name string) string { return filepath.Join(string(s), hash(name)) }

func (s Store) dir(p wiki.Place, more ...string) string {
	return filepath.Join(append([]string{s.account(p.Account), hash(p.Org)}, more...)...)
}

// readAll reads the files of a folder that have the ID of a page as their name. If all of them are needed, one that makes no
// sense is an error. Otherwise it is left out.
func readAll[T any](dir string, all bool, id func(T) string) (map[string]T, error) {
	out := map[string]T{}
	list, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	} else if err != nil {
		return nil, err
	}
	for _, f := range list {
		if !api.WikiID(f.Name()) {
			continue // one that was not written to its end
		}
		body, err := os.ReadFile(filepath.Join(dir, f.Name()))
		if err != nil {
			return nil, err
		}
		var v T
		err = json.Unmarshal(body, &v)
		if err == nil && id(v) != f.Name() {
			err = errors.New("a page has the name of another one")
		}
		if err == nil {
			out[f.Name()] = v
		} else if all {
			return nil, err
		}
	}
	return out, nil
}

func pageID(p api.WikiPage) string { return p.ID }

func (s Store) Load(p wiki.Place) (wiki.Copy, error) {
	none := wiki.Copy{Pages: map[string]api.WikiPage{}}
	body, err := os.ReadFile(s.dir(p, "index.json"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return none, err
	}
	var x index
	if err == nil && json.Unmarshal(body, &x) == nil {
		if pages, err := readAll(s.dir(p, "pages"), true, pageID); err == nil && len(pages) == x.Count {
			return wiki.Copy{Tag: x.Tag, Last: x.Last, Checked: x.Checked, Pages: pages}, nil
		}
	}
	// What is left of it could have pages that were deleted meanwhile.
	return none, errors.Join(os.RemoveAll(s.dir(p, "pages")), os.RemoveAll(s.dir(p, "index.json")))
}

// Write does not wait until each page is on the disk. The index is, and if a page is not, Load notices that.
func (s Store) Write(p wiki.Place, c wiki.Copy, changed []api.WikiPage) error {
	dir := s.dir(p, "pages")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	for _, page := range changed {
		if !api.WikiID(page.ID) {
			return errors.New("this is not the ID of a page")
		}
		file := filepath.Join(dir, page.ID)
		if page.Deleted {
			if err := os.Remove(file); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			continue
		}
		body, err := json.Marshal(page)
		if err != nil {
			return err
		}
		if err := os.WriteFile(file+".new", body, 0o600); err != nil {
			return err
		}
		if err := os.Rename(file+".new", file); err != nil {
			return err
		}
	}
	body, err := json.Marshal(index{c.Tag, c.Last, c.Checked, len(c.Pages)})
	if err != nil {
		return err
	}
	return storage.WriteFile(s.dir(p, "index.json"), body)
}

func (s Store) SetAside(p wiki.Place) error {
	old := s.dir(p, "old")
	if err := os.MkdirAll(old, 0o700); err != nil {
		return err
	}
	if err := os.Remove(s.dir(p, "index.json")); err != nil && !errors.Is(err, fs.ErrNotExist) {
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
	if err := os.Rename(s.dir(p, "pages"), filepath.Join(old, strconv.Itoa(next))); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func numbers(dir string) (out []int, err error) {
	list, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	for _, f := range list {
		if n, err := strconv.Atoi(f.Name()); err == nil && f.IsDir() {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out, err
}

func (s Store) Old(p wiki.Place) (map[string]api.WikiPage, error) {
	list, err := numbers(s.dir(p, "old"))
	if err != nil {
		return nil, err
	}
	out := map[string]api.WikiPage{}
	for _, n := range list {
		pages, err := readAll(s.dir(p, "old", strconv.Itoa(n)), false, pageID)
		if err != nil {
			return nil, err
		}
		maps.Copy(out, pages) // the later one counts
	}
	return out, nil
}

func (s Store) DropOld(p wiki.Place) error { return os.RemoveAll(s.dir(p, "old")) }

func (s Store) Drafts(p wiki.Place) (map[string]wiki.Draft, error) {
	return readAll(s.dir(p, "drafts"), false, func(d wiki.Draft) string { return d.Page })
}

func (s Store) WriteDraft(p wiki.Place, d wiki.Draft) error {
	if !api.WikiID(d.Page) {
		return errors.New("this is not the ID of a page")
	}
	body, err := json.Marshal(d)
	if err != nil {
		return err
	}
	return storage.WriteFile(s.dir(p, "drafts", d.Page), body)
}

func (s Store) RemoveDraft(p wiki.Place, page string) error {
	if !api.WikiID(page) {
		return nil
	}
	if err := os.Remove(s.dir(p, "drafts", page)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func (s Store) Keep(account string, orgs ...string) error { return only(s.account(account), orgs) }

func (s Store) Only(accounts ...string) error { return only(string(s), accounts) }

// only removes the folders in dir that belong to nobody of keep. Something that this package has not made stays.
func only(dir string, keep []string) error {
	list, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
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

func (s Store) Rename(from, to string) error {
	if err := os.Rename(s.account(from), s.account(to)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
