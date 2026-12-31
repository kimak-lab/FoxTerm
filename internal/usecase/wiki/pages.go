package wiki

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"time"

	"foxterm/internal/domain/org"
	"foxterm/internal/domain/wiki"
	"foxterm/protocol/api"
)

const maxHits = 50

// Page is one in the tree, without its text.
type Page struct {
	ID       string    `json:"id"`
	Parent   string    `json:"parent"`
	Title    string    `json:"title"`
	Editor   string    `json:"editor"`
	Agent    string    `json:"agent"`
	Edited   time.Time `json:"edited"`
	Revision int64     `json:"revision"`
	// Draft says that the user has something here that is not saved.
	Draft bool `json:"draft"`
}

// View is what the page shows of a wiki.
type View struct {
	Pages []Page `json:"pages"` // in the order of the tree
	// Old says that the server has no wikis, because it is an older version. Silent says that it does not answer.
	Old     bool   `json:"old"`
	Silent  bool   `json:"silent"`
	Problem string `json:"problem"` // why the copy is not up to date
	// Ready is false until this computer has everything for the first time.
	Ready   bool      `json:"ready"`
	Checked time.Time `json:"checked"`
	// Older is how many pages are newer here than on the server, which was restored from a backup.
	Older int `json:"older"`
}

// Open is one page, with what the user has not saved of it.
type Open struct {
	Page  api.WikiPage `json:"page"`
	Tag   string       `json:"tag"` // for Save
	Draft *wiki.Draft  `json:"draft"`
}

// Saved has Newer if somebody else has saved this page meanwhile. Then nothing was saved.
type Saved struct {
	Revision int64 `json:"revision"`
	Newer    *Open `json:"newer"`
}

// open returns a wiki with its lock held, if the user may read it.
func (s *Service) open(account, organization string) (*one, error) {
	if err := s.cfg.Refuse(); err != nil {
		return nil, err
	}
	w := s.wiki(wiki.Place{Account: account, Org: organization})
	w.mu.Lock()
	if err := w.loadLocked(s.cfg.Store); err != nil {
		w.mu.Unlock()
		return nil, err
	}
	return w, nil
}

func (s *Service) Look(account, organization string) (View, error) {
	w, err := s.open(account, organization)
	if err != nil {
		return View{}, err
	}
	v := View{Pages: []Page{}, Problem: w.problem, Ready: !w.copy.Checked.IsZero(), Checked: w.copy.Checked, Older: len(w.older)}
	for _, p := range wiki.Tree(w.copy.Pages) {
		_, draft := w.drafts[p.ID]
		v.Pages = append(v.Pages, Page{p.ID, p.Parent, p.Title, p.Editor, p.Agent, p.Edited, p.Revision, draft})
	}
	w.mu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	v.Old, v.Silent = s.old[account], s.silent[account]
	return v, nil
}

func (s *Service) Page(account, organization, id string) (Open, error) {
	w, err := s.open(account, organization)
	if err != nil {
		return Open{}, err
	}
	defer w.mu.Unlock()
	return w.pageLocked(id)
}

func (w *one) pageLocked(id string) (Open, error) {
	p, ok := w.copy.Pages[id]
	if !ok {
		return Open{}, errPage
	}
	o := Open{Page: p, Tag: w.copy.Tag}
	if d, ok := w.drafts[id]; ok {
		o.Draft = &d
	}
	return o, nil
}

func (s *Service) Search(account, organization, query string) ([]wiki.Hit, error) {
	w, err := s.open(account, organization)
	if err != nil {
		return nil, err
	}
	defer w.mu.Unlock()
	return w.index.Search(w.copy.Pages, query, "", maxHits), nil
}

// KeepDraft also works while FoxTerm is locked: the last words come from a page that is closing.
func (s *Service) KeepDraft(account, organization string, d wiki.Draft) error {
	if len(d.Body) > 4*api.MaxWikiBody {
		return errors.New("This is too long to keep it.")
	}
	w := s.wiki(wiki.Place{Account: account, Org: organization})
	w.mu.Lock()
	err := w.loadLocked(s.cfg.Store)
	_, had := w.drafts[d.Page]
	if err == nil {
		d.Time = s.cfg.Now()
		if err = s.cfg.Store.WriteDraft(w.place, d); err == nil {
			w.drafts[d.Page] = d
		}
	}
	w.mu.Unlock()
	if err == nil && !had {
		s.cfg.OnChange(account, organization)
	}
	return err
}

func (s *Service) DropDraft(account, organization, id string) error {
	if err := s.cfg.Refuse(); err != nil {
		return err
	}
	return s.removeDraft(account, organization, id)
}

func (s *Service) removeDraft(account, organization, id string) error {
	w := s.wiki(wiki.Place{Account: account, Org: organization})
	w.mu.Lock()
	_, had := w.drafts[id]
	err := s.cfg.Store.RemoveDraft(w.place, id)
	if err == nil {
		delete(w.drafts, id)
	}
	w.mu.Unlock()
	if had {
		s.cfg.OnChange(account, organization)
	}
	return err
}

// change sends a request, and then gets what it has done. If only the second part fails, the news from the server brings it.
func (s *Service) change(ctx context.Context, account, organization, method, path string, in, out any) error {
	w, err := s.open(account, organization)
	if err != nil {
		return err
	}
	w.mu.Unlock()
	err = s.cfg.Call(ctx, account, method, path, in, out)
	if err == nil || code(err) == api.CodeStale || code(err) == api.CodeConflict || code(err) == api.CodeNotFound {
		_ = s.pull(ctx, w)
	}
	return err
}

func code(err error) api.Code {
	if e, ok := errors.AsType[*api.Error](err); ok {
		return e.Code
	}
	return ""
}

// Add makes a page below another one, or at the top, and returns its ID.
func (s *Service) Add(ctx context.Context, account, organization, parent, title string) (string, error) {
	id := s.cfg.NewID()
	in := api.NewWikiPages{Pages: []api.NewWikiPage{{ID: id, Parent: parent, Title: title}}}
	return id, s.change(ctx, account, organization, "POST", org.Path(api.PathWikiPages, organization), in, nil)
}

// Save never replaces what somebody else has written, see Saved.
func (s *Service) Save(ctx context.Context, account, organization, id string, page api.SaveWikiPage) (Saved, error) {
	var out api.WikiSaved
	err := s.change(ctx, account, organization, "PUT", org.Path(api.PathWikiPage, organization, id), page, &out)
	if code(err) == api.CodeStale {
		newer, err2 := s.Page(account, organization, id)
		if err2 != nil {
			return Saved{}, err2
		}
		if newer.Page.Revision == page.Base && newer.Tag == page.Tag {
			return Saved{}, err // it did not get the other one
		}
		return Saved{Newer: &newer}, nil
	}
	if err != nil {
		return Saved{}, err
	}
	_ = s.removeDraft(account, organization, id) // it would only say what the page says
	return Saved{Revision: out.Revision}, nil
}

func (s *Service) Move(ctx context.Context, account, organization, id string, to api.MoveWikiPage) error {
	return s.change(ctx, account, organization, "POST", org.Path(api.PathWikiMove, organization, id), to, nil)
}

// Delete puts a page into the trash, with those below it. Drafts stay, for when it comes back.
func (s *Service) Delete(ctx context.Context, account, organization, id string) error {
	return s.change(ctx, account, organization, "DELETE", org.Path(api.PathWikiPage, organization, id), nil, nil)
}

func (s *Service) Trash(ctx context.Context, account, organization string) (out []api.WikiTrashed, err error) {
	if err := s.cfg.Refuse(); err != nil {
		return nil, err
	}
	err = s.cfg.Call(ctx, account, "GET", org.Path(api.PathWikiTrash, organization), nil, &out)
	return out, err
}

func (s *Service) Restore(ctx context.Context, account, organization, id string) error {
	return s.change(ctx, account, organization, "POST", org.Path(api.PathWikiRestore, organization, id), nil, nil)
}

// Wipe removes a page in the trash for good.
func (s *Service) Wipe(ctx context.Context, account, organization, id string) error {
	return s.change(ctx, account, organization, "DELETE", org.Path(api.PathWikiForever, organization, id), nil, nil)
}

// Revisions returns the ones below before, or the newest if it is 0.
func (s *Service) Revisions(ctx context.Context, account, organization, id string, before int64) (out []api.WikiRevision, err error) {
	if err := s.cfg.Refuse(); err != nil {
		return nil, err
	}
	path := org.Path(api.PathWikiRevisions, organization, id)
	if before > 0 {
		path += "?" + url.Values{api.ParamBefore: {strconv.FormatInt(before, 10)}}.Encode()
	}
	err = s.cfg.Call(ctx, account, "GET", path, nil, &out)
	return out, err
}

func (s *Service) Revision(ctx context.Context, account, organization, id string, number int64) (out api.WikiRevision, err error) {
	if err := s.cfg.Refuse(); err != nil {
		return out, err
	}
	err = s.cfg.Call(ctx, account, "GET", org.Path(api.PathWikiRevision, organization, id, strconv.FormatInt(number, 10)), nil, &out)
	return out, err
}

func (s *Service) WipeRevision(ctx context.Context, account, organization, id string, number int64) error {
	if err := s.cfg.Refuse(); err != nil {
		return err
	}
	return s.cfg.Call(ctx, account, "DELETE", org.Path(api.PathWikiRevision, organization, id, strconv.FormatInt(number, 10)), nil, nil)
}
