// Package wiki keeps a copy of the wiki of each organization on this computer, and changes it on the server. The copy is
// what the user reads and searches, so that both work without the server.
package wiki

import (
	"context"
	"errors"
	"maps"
	"net/url"
	"strconv"
	"sync"
	"time"

	"foxterm/internal/domain/org"
	"foxterm/internal/domain/wiki"
	"foxterm/protocol/api"
)

// checkedEvery is how often the time of the last answer is written down if nothing else is.
const checkedEvery = 10 * time.Minute

// retryAfter is the time between attempts to get what is new. The last one repeats.
var retryAfter = []time.Duration{time.Second, 2 * time.Second, 5 * time.Second, 15 * time.Second, 30 * time.Second}

var (
	errOrder = errors.New("The server sent the pages of the wiki in the wrong order.")
	errGone  = errors.New("You are not in this organization anymore.")
	errPage  = errors.New("This page is not there anymore. Somebody may have deleted it.")
)

type Config struct {
	Store   wiki.Store
	Folders wiki.Folders
	// Call sends a request to the server of an account.
	Call func(ctx context.Context, account, method, path string, in, out any) error
	// Refuse returns why nobody may read a wiki now, such as while FoxTerm is locked.
	Refuse func() error
	// NewID makes one for a page.
	NewID func() string
	// OnChange is called after something that Look returns was changed.
	OnChange func(account, org string)
	Now      func() time.Time

	// Home returns the wiki for the agents in a project.
	Home func(project string) (Home, error)
	// Agents returns why agents may not use a wiki, such as a policy of its organization, or nil.
	Agents func(wiki.Place) error
	// OnQuestion is called when there is a question for the user, and when it is gone again.
	OnQuestion func(id string, waiting bool)
	// AskWait is how long an agent waits for the user at once. An MCP client can give up after a minute.
	AskWait time.Duration
}

type Service struct {
	cfg     Config
	ctx     context.Context
	stop    context.CancelFunc
	running sync.WaitGroup

	mu    sync.Mutex
	ended bool
	wikis map[wiki.Place]*one
	// silent has the accounts whose server has not answered, and old those whose server has no wikis.
	silent, old map[string]bool
	imports     map[string]*importing
	// questions has the last one of each agent, see Agent.Key.
	questions map[string]*question
}

// one is a wiki. Its lock is for all but pulling, and is never held during a request.
type one struct {
	place wiki.Place
	pull  sync.Mutex // one after the other

	mu      sync.Mutex
	loaded  bool
	gone    bool // removed from this computer
	copy    wiki.Copy
	index   wiki.Index
	drafts  map[string]wiki.Draft
	older   map[string]api.WikiPage // from before a restore
	want    string                  // see api.Versions
	looping bool
	kept    time.Time // the Checked on the disk
	problem string
}

func New(cfg Config) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.OnChange == nil {
		cfg.OnChange = func(string, string) {}
	}
	if cfg.Agents == nil {
		cfg.Agents = func(wiki.Place) error { return nil }
	}
	if cfg.OnQuestion == nil {
		cfg.OnQuestion = func(string, bool) {}
	}
	if cfg.AskWait == 0 {
		cfg.AskWait = 50 * time.Second
	}
	s := &Service{questions: map[string]*question{}, cfg: cfg, wikis: map[wiki.Place]*one{}, silent: map[string]bool{}, old: map[string]bool{}, imports: map[string]*importing{}}
	s.ctx, s.stop = context.WithCancel(context.Background())
	return s
}

// Close ends what is under way.
func (s *Service) Close() {
	s.mu.Lock()
	s.ended = true
	s.mu.Unlock()
	s.stop()
	s.running.Wait()
}

func (s *Service) wiki(p wiki.Place) *one {
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.wikis[p]
	if w == nil {
		w = &one{place: p}
		s.wikis[p] = w
	}
	return w
}

// loadLocked reads the copy once.
func (w *one) loadLocked(store wiki.Store) error {
	if w.gone {
		return errGone
	}
	if w.loaded {
		return nil
	}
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
		older = wiki.Newer(older, c.Pages)
	}
	w.copy, w.drafts, w.older, w.kept, w.loaded = c, drafts, older, c.Checked, true
	w.index = wiki.Index{}
	for _, p := range c.Pages {
		w.index.Set(p)
	}
	return nil
}

func (w *one) versionLocked() string { return w.copy.Version(strconv.FormatInt(w.copy.Last, 10)) }

// News is what orgs.Service hears from a server.
func (s *Service) News(account string, versions map[string]string, err error) {
	s.mu.Lock()
	silent, old := err != nil, err == nil && versions == nil
	changed := s.silent[account] != silent || err == nil && s.old[account] != old
	s.silent[account] = silent
	if err == nil {
		s.old[account] = old
	}
	var tell []wiki.Place
	for p := range s.wikis {
		if changed && p.Account == account {
			tell = append(tell, p)
		}
	}
	s.mu.Unlock()
	for _, p := range tell {
		s.cfg.OnChange(p.Account, p.Org)
	}
	for id, version := range versions {
		s.follow(s.wiki(wiki.Place{Account: account, Org: id}), version)
	}
}

// follow gets what is new on its own, and tries again until it has that.
func (s *Service) follow(w *one, version string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.want = version
	if w.looping || w.gone {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended {
		return
	}
	w.looping = true
	s.running.Go(func() {
		for attempt := 0; ; attempt++ {
			done, err := s.catchUp(w)
			if done {
				return
			}
			if err == nil {
				attempt = -1
				continue
			}
			select {
			case <-time.After(retryAfter[min(attempt, len(retryAfter)-1)]):
			case <-s.ctx.Done():
			}
		}
	})
}

// catchUp is done once the copy is as new as the server has said, and then nobody follows anymore.
func (s *Service) catchUp(w *one) (done bool, err error) {
	w.mu.Lock()
	err = w.loadLocked(s.cfg.Store)
	if w.gone || s.ctx.Err() != nil {
		w.looping = false
		w.mu.Unlock()
		return true, nil
	}
	if err == nil && w.versionLocked() == w.want {
		w.looping = false
		s.checkedLocked(w)
		w.mu.Unlock()
		return true, nil
	}
	want := w.want
	w.mu.Unlock()
	if err != nil {
		return false, err
	}
	if err := s.pull(s.ctx, w); err != nil {
		return false, err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	// The server can have said less than it has by now. What it has sent counts, so do not ask for ever.
	if w.want == want {
		w.want = w.versionLocked()
	}
	return false, nil
}

func (s *Service) checkedLocked(w *one) {
	w.copy.Checked = s.cfg.Now()
	if age := w.copy.Checked.Sub(w.kept); age >= checkedEvery || age < 0 {
		if s.cfg.Store.Write(w.place, w.copy, nil) == nil {
			w.kept = w.copy.Checked
		}
	}
}

// pull gets everything that has changed since the last time.
func (s *Service) pull(ctx context.Context, w *one) (err error) {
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
			s.cfg.OnChange(w.place.Account, w.place.Org)
		}
	}()
	for {
		w.mu.Lock()
		err := w.loadLocked(s.cfg.Store)
		tag, last := w.copy.Tag, w.copy.Last
		w.mu.Unlock()
		if err != nil {
			return err
		}
		var next api.WikiChanges
		path := org.Path(api.PathWiki, w.place.Org) + "?" + url.Values{api.ParamAfter: {strconv.FormatInt(last, 10)}}.Encode()
		if err := s.cfg.Call(ctx, w.place.Account, "GET", path, nil, &next); err != nil {
			return err
		}
		if tag != "" && next.Tag != tag {
			if err := s.restored(w); err != nil {
				return err
			}
			changed = true
			continue // from the beginning
		}
		took, err := s.take(w, next)
		if err != nil {
			return err
		}
		changed = changed || took
		if !next.More {
			return s.compare(w)
		}
	}
}

// take adds what the server has sent to the copy.
func (s *Service) take(w *one, next api.WikiChanges) (changed bool, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.gone {
		return false, errGone
	}
	if next.More && len(next.Pages) == 0 || next.Tag == "" {
		return false, errOrder
	}
	last := w.copy.Last
	for i := range next.Pages {
		p := &next.Pages[i]
		if p.Change <= last || !api.WikiID(p.ID) {
			return false, errOrder
		}
		last = p.Change
		if title, ok := api.WikiTitle(p.Title); ok {
			p.Title = title
		} else {
			p.Title = "?"
		}
	}
	c := w.copy
	c.Pages = maps.Clone(c.Pages)
	for _, p := range next.Pages {
		if delete(c.Pages, p.ID); !p.Deleted {
			c.Pages[p.ID] = p
		}
	}
	if len(c.Pages) > api.MaxWikiPages {
		return false, errOrder
	}
	first := c.Tag == "" || c.Checked.IsZero()
	c.Tag, c.Last = next.Tag, last
	if !next.More {
		c.Checked = s.cfg.Now()
	}
	if err := s.cfg.Store.Write(w.place, c, next.Pages); err != nil {
		w.loaded = false // some of it can be there
		return false, err
	}
	w.copy, w.kept = c, c.Checked
	for _, p := range next.Pages {
		if p.Deleted {
			w.index.Remove(p.ID)
		} else {
			w.index.Set(p)
		}
	}
	return first || len(next.Pages) > 0, nil
}

// restored is for a server that came back from a backup. It may not have what this computer has, so that stays until the user has
// looked at it.
func (s *Service) restored(w *one) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.gone {
		return errGone
	}
	w.loaded = false
	if err := s.cfg.Store.SetAside(w.place); err != nil {
		return err
	}
	return w.loadLocked(s.cfg.Store)
}

// compare forgets the old pages if the server has all of them after all.
func (s *Service) compare(w *one) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.older) == 0 || w.gone {
		return nil
	}
	w.older = wiki.Newer(w.older, w.copy.Pages)
	if len(w.older) == 0 {
		return s.cfg.Store.DropOld(w.place)
	}
	return nil
}

// Keep, Only, and Rename are for orgs.Service, see orgs.Wiki.
func (s *Service) Keep(account string, orgs ...string) error {
	keep := map[string]bool{}
	for _, o := range orgs {
		keep[o] = true
	}
	s.forget(func(p wiki.Place) bool { return p.Account == account && !keep[p.Org] })
	return s.cfg.Store.Keep(account, orgs...)
}

func (s *Service) Only(accounts ...string) error {
	keep := map[string]bool{}
	for _, a := range accounts {
		keep[a] = true
	}
	s.forget(func(p wiki.Place) bool { return !keep[p.Account] })
	return s.cfg.Store.Only(accounts...)
}

func (s *Service) Rename(from, to string) error {
	s.forget(func(p wiki.Place) bool { return p.Account == from || p.Account == to })
	return s.cfg.Store.Rename(from, to)
}

// forget lets go of wikis, so that nothing is written for them anymore. Somebody who comes back gets a new one.
func (s *Service) forget(which func(wiki.Place) bool) {
	s.mu.Lock()
	var list []*one
	for p, w := range s.wikis {
		if which(p) {
			delete(s.wikis, p)
			list = append(list, w)
		}
	}
	gone := s.dropLocked(func(q *question) bool { return which(q.home.Place) }, errGone)
	s.mu.Unlock()
	for _, id := range gone {
		s.cfg.OnQuestion(id, false)
	}
	for _, w := range list {
		w.mu.Lock()
		w.gone = true
		w.copy, w.drafts, w.older, w.index = wiki.Copy{}, nil, nil, wiki.Index{}
		w.mu.Unlock()
	}
}
