// Package board keeps a copy of the boards of each organization on this computer, and changes them on the server. The copy is
// what the user reads and searches, so that both work without the server.
package board

import (
	"context"
	"errors"
	"maps"
	"net/url"
	"strconv"
	"sync"
	"time"

	"foxterm/internal/domain/board"
	"foxterm/internal/domain/org"
	"foxterm/internal/usecase/mirror"
	"foxterm/protocol/api"
)

// checkedEvery is how often the time of the last answer is written down if nothing else is.
const checkedEvery = 10 * time.Minute

var retryAfter = mirror.RetryAfter

var (
	errGone  = errors.New("You are not in this organization anymore.")
	errBoard = errors.New("This board was deleted.")
	errIssue = errors.New("This issue was deleted.")
	errDown  = errors.New("Cannot reach the server. Try again.")
)

type Config struct {
	Store   board.Store
	Folders board.Folders
	// Call sends a request to the server of an account.
	Call func(ctx context.Context, account, method, path string, in, out any) error
	// Refuse returns why nobody may read a board now, such as while FoxTerm is locked.
	Refuse func() error
	// NewID makes one for everything that is added.
	NewID func() string
	// OnChange is called after something that Look or Open returns was changed.
	OnChange func(account, org string)
	Now      func() time.Time
}

type Service struct {
	cfg      Config
	follower *mirror.Follower
	// drawing is for one image at a time: a large one takes much memory.
	drawing sync.Mutex

	mu     sync.Mutex
	boards map[board.Place]*one
}

// one is all boards of an organization. Its lock is for all but pulling, and is never held during a request.
type one struct {
	s     *Service
	place board.Place
	pull  sync.Mutex // one after the other

	mu      sync.Mutex
	loaded  bool
	gone    bool // removed from this computer
	copy    board.Copy
	index   *board.Index
	drafts  map[string]board.Draft
	older   board.Copy // from before a restore
	kept    time.Time  // the Checked on the disk
	problem string
}

func New(cfg Config) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.OnChange == nil {
		cfg.OnChange = func(string, string) {}
	}
	call := cfg.Call
	// The address and the cause are in the settings of the organization, and too long for a board.
	cfg.Call = func(ctx context.Context, account, method, path string, in, out any) error {
		err := call(ctx, account, method, path, in, out)
		if _, ok := errors.AsType[*org.Unreachable](err); ok {
			return errDown
		}
		return err
	}
	return &Service{cfg: cfg, follower: mirror.New(retryAfter), boards: map[board.Place]*one{}}
}

// Close ends what is under way.
func (s *Service) Close() { s.follower.Close() }

func (s *Service) of(p board.Place) *one {
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.boards[p]
	if w == nil {
		w = &one{s: s, place: p}
		s.boards[p] = w
	}
	return w
}

// loadLocked reads the copy once.
func (w *one) loadLocked() error {
	if w.gone {
		return errGone
	}
	if w.loaded {
		return nil
	}
	store := w.s.cfg.Store
	c, err := store.Load(w.place)
	if err != nil {
		return err
	}
	drafts, err := store.Drafts(w.place)
	if err != nil {
		return err
	}
	older, err := store.Old(w.place)
	if err != nil {
		return err
	}
	if !c.Checked.IsZero() {
		older = board.Newer(older, c)
	}
	w.copy, w.index, w.drafts, w.older, w.kept, w.loaded = c, board.NewIndex(c), drafts, older, c.Checked, true
	needed := map[string]bool{}
	for _, d := range drafts {
		for _, id := range api.ImagesIn(d.Text()) {
			needed[id] = true
		}
	}
	_ = store.Tidy(w.place, w.s.cfg.Now().Add(-24*time.Hour), func(id string) bool { return needed[id] })
	return nil
}

// News is what orgs.Service hears from a server.
func (s *Service) News(account string, versions map[string]string, err error) {
	if s.follower.Heard(account, versions != nil, err) {
		s.mu.Lock()
		var tell []board.Place
		for p := range s.boards {
			if p.Account == account {
				tell = append(tell, p)
			}
		}
		s.mu.Unlock()
		for _, p := range tell {
			s.cfg.OnChange(p.Account, p.Org)
		}
	}
	for id, version := range versions {
		s.follower.Follow(s.of(board.Place{Account: account, Org: id}), version)
	}
}

// Version, Pull, and Checked are for mirror.Follower.
func (w *one) Version() (version string, gone bool, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	err = w.loadLocked()
	return w.copy.Tag + "." + strconv.FormatInt(w.copy.Last, 10), w.gone, err
}

func (w *one) Checked() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.gone {
		return
	}
	w.copy.Checked = w.s.cfg.Now()
	if age := w.copy.Checked.Sub(w.kept); age >= checkedEvery || age < 0 {
		if w.s.cfg.Store.Write(w.place, &w.copy, api.BoardChanges{}) == nil {
			w.kept = w.copy.Checked
		}
	}
}

// Pull gets everything that has changed since the last time.
func (w *one) Pull(ctx context.Context) (err error) {
	w.pull.Lock()
	defer w.pull.Unlock()
	changed := false
	defer func() {
		w.mu.Lock()
		problem := ""
		if err != nil {
			problem = err.Error()
		}
		changed = changed || w.problem != problem
		w.problem = problem
		w.mu.Unlock()
		if changed {
			w.s.cfg.OnChange(w.place.Account, w.place.Org)
		}
	}()
	for {
		w.mu.Lock()
		err := w.loadLocked()
		tag, last := w.copy.Tag, w.copy.Last
		w.mu.Unlock()
		if err != nil {
			return err
		}
		var next api.BoardChanges
		path := org.Path(api.PathBoards, w.place.Org) + "?" + url.Values{api.ParamAfter: {strconv.FormatInt(last, 10)}}.Encode()
		if err := w.s.cfg.Call(ctx, w.place.Account, "GET", path, nil, &next); err != nil {
			return err
		}
		if tag != "" && next.Tag != tag {
			if err := w.restored(); err != nil {
				return err
			}
			changed = true
			continue // from the beginning
		}
		took, err := w.take(next)
		changed = changed || took
		if err != nil {
			return err
		}
		if !next.More {
			return nil
		}
	}
}

// take adds what the server has sent to the copy.
func (w *one) take(next api.BoardChanges) (changed bool, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.gone {
		return false, errGone
	}
	if err := w.copy.Check(&next); err != nil {
		return false, err
	}
	first := w.copy.Tag == "" || w.copy.Checked.IsZero()
	images := maps.Clone(w.copy.Images)
	w.copy.Apply(next)
	if !next.More {
		w.copy.Checked = w.s.cfg.Now()
	}
	if err := w.s.cfg.Store.Write(w.place, &w.copy, next); err != nil {
		w.loaded = false // only some of it can be there
		return false, err
	}
	w.kept = w.copy.Checked
	w.index.Update(w.copy, next)
	for id := range images {
		if _, ok := w.copy.Images[id]; !ok {
			_ = w.s.cfg.Store.RemoveImage(w.place, id) // somebody may have deleted it because of what it shows
		}
	}
	changed = first || len(next.Boards)+len(next.Issues)+len(next.Comments)+len(next.Images) > 0
	if next.More {
		return changed, nil
	}
	return changed, w.compareLocked() // before anybody sees the new copy, or too much would count as newer
}

// restored is for a server that came back from a backup. It may not have what this computer has, so that stays until the user has
// looked at it.
func (w *one) restored() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.gone {
		return errGone
	}
	w.loaded = false
	if err := w.s.cfg.Store.SetAside(w.place); err != nil {
		return err
	}
	return w.loadLocked()
}

// compareLocked forgets the old copy if the server has all of it after all.
func (w *one) compareLocked() error {
	if len(w.older.Issues) == 0 {
		return nil
	}
	w.older = board.Newer(w.older, w.copy)
	if len(w.older.Issues) == 0 {
		return w.s.cfg.Store.DropOld(w.place)
	}
	return nil
}

// Keep, Only, and Rename are for orgs.Service, see orgs.Wiki.
func (s *Service) Keep(account string, orgs ...string) error {
	keep := map[string]bool{}
	for _, o := range orgs {
		keep[o] = true
	}
	s.forget(func(p board.Place) bool { return p.Account == account && !keep[p.Org] })
	return s.cfg.Store.Keep(account, orgs...)
}

func (s *Service) Only(accounts ...string) error {
	keep := map[string]bool{}
	for _, a := range accounts {
		keep[a] = true
	}
	s.forget(func(p board.Place) bool { return !keep[p.Account] })
	return s.cfg.Store.Only(accounts...)
}

func (s *Service) Rename(from, to string) error {
	s.forget(func(p board.Place) bool { return p.Account == from || p.Account == to })
	return s.cfg.Store.Rename(from, to)
}

// forget lets go of boards, so that nothing is written for them anymore. Somebody who comes back gets new ones.
func (s *Service) forget(which func(board.Place) bool) {
	s.mu.Lock()
	var list []*one
	for p, w := range s.boards {
		if which(p) {
			delete(s.boards, p)
			list = append(list, w)
		}
	}
	s.mu.Unlock()
	for _, w := range list {
		w.mu.Lock()
		w.gone = true
		w.copy, w.drafts, w.older, w.index = board.Copy{}, nil, board.Copy{}, nil
		w.mu.Unlock()
	}
}
