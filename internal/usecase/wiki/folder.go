package wiki

import (
	"context"
	"errors"
	"maps"
	"slices"

	"foxterm/internal/domain/org"
	"foxterm/internal/domain/wiki"
	"foxterm/protocol/api"
)

// batchBytes is how much one request of an import has. A slow connection has to send it before the client gives up.
const batchBytes = 384 << 10

// Exported says where the files are.
type Exported struct {
	Folder string `json:"folder"`
	Pages  int    `json:"pages"`
}

// Export writes the wiki into a new folder in another one, as Markdown files. With older, it writes only what is newer here than
// on the server, see View.
func (s *Service) Export(ctx context.Context, account, organization, name, in string, older bool) (Exported, error) {
	w, err := s.open(account, organization)
	if err != nil {
		return Exported{}, err
	}
	pages := w.copy.Pages
	if older {
		pages = w.older
	}
	pages = maps.Clone(pages)
	w.mu.Unlock()
	if len(pages) == 0 {
		return Exported{}, errors.New("There are no pages to export.")
	}
	folder, err := s.cfg.Folders.Write(in, name, wiki.Export(pages))
	if err != nil {
		return Exported{}, err
	}
	// The log of the organization has it. The files are there already, so an error would only confuse.
	_ = s.cfg.Call(ctx, account, "POST", org.Path(api.PathWikiLog, organization), api.WikiEvent{Event: api.WikiExport, Pages: len(pages)}, nil)
	return Exported{folder, len(pages)}, nil
}

// DropOlder forgets what is newer here than on the server.
func (s *Service) DropOlder(account, organization string) error {
	w, err := s.open(account, organization)
	if err != nil {
		return err
	}
	if err = s.cfg.Store.DropOld(w.place); err == nil {
		w.older = nil
	}
	w.mu.Unlock()
	s.cfg.OnChange(account, organization)
	return err
}

type importing struct {
	place   wiki.Place
	pages   []api.NewWikiPage
	sent    int
	sending bool
}

// Skipped is a file that an import leaves out.
type Skipped struct {
	Path   string       `json:"path"`
	Reason wiki.Problem `json:"reason"`
}

// Preview is what an import would do.
type Preview struct {
	ID      string    `json:"id"` // for Import
	Pages   int       `json:"pages"`
	Titles  []string  `json:"titles"` // of the pages at the top
	Skipped []Skipped `json:"skipped"`
	// Others is how many files are not Markdown.
	Others int `json:"others"`
}

// LookAtFolder reads the Markdown files of a folder, to add them below parent, or at the top.
func (s *Service) LookAtFolder(account, organization, parent, folder string) (Preview, error) {
	w, err := s.open(account, organization)
	if err != nil {
		return Preview{}, err
	}
	depth := 0
	if parent != "" {
		if _, ok := w.copy.Pages[parent]; !ok {
			w.mu.Unlock()
			return Preview{}, errPage
		}
		depth = len(wiki.Above(w.copy.Pages, parent)) + 1
	}
	w.mu.Unlock()
	files, others, err := s.cfg.Folders.Read(folder)
	if err != nil {
		return Preview{}, err
	}
	in := wiki.ReadFiles(files, depth, s.cfg.NewID)
	v := Preview{ID: s.cfg.NewID(), Pages: len(in.Pages), Titles: []string{}, Skipped: []Skipped{}, Others: others}
	for i := range in.Pages {
		if in.Pages[i].Parent == "" {
			v.Titles = append(v.Titles, in.Pages[i].Title)
			in.Pages[i].Parent = parent
		}
	}
	for _, f := range in.Skipped {
		v.Skipped = append(v.Skipped, Skipped{f.Path, f.Problem})
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// Only the last one that was looked at counts, unless it is under way.
	for id, i := range s.imports {
		if !i.sending {
			delete(s.imports, id)
		}
	}
	s.imports[v.ID] = &importing{place: w.place, pages: in.Pages}
	return v, nil
}

// Import adds what LookAtFolder has found. If it fails, calling it again goes on: the pages have their IDs already, so none is
// there twice. told hears how many are done.
func (s *Service) Import(ctx context.Context, id string, told func(done, all int)) error {
	if err := s.cfg.Refuse(); err != nil {
		return err
	}
	s.mu.Lock()
	i := s.imports[id]
	if i == nil || i.sending {
		s.mu.Unlock()
		return errors.New("Choose the folder again.")
	}
	i.sending = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		i.sending = false
		s.mu.Unlock()
	}()
	path := org.Path(api.PathWikiPages, i.place.Org)
	for i.sent < len(i.pages) {
		n, size := 0, 0
		for _, p := range i.pages[i.sent:min(len(i.pages), i.sent+api.MaxWikiBatch)] {
			if size += len(p.Body) + len(p.Title) + 100; n > 0 && size > batchBytes {
				break
			}
			n++
		}
		if err := s.cfg.Call(ctx, i.place.Account, "POST", path, api.NewWikiPages{Pages: slices.Clone(i.pages[i.sent : i.sent+n])}, nil); err != nil {
			_ = s.pull(ctx, s.wiki(i.place)) // what is there already
			return err
		}
		i.sent += n
		told(i.sent, len(i.pages))
	}
	_ = s.cfg.Call(ctx, i.place.Account, "POST", org.Path(api.PathWikiLog, i.place.Org), api.WikiEvent{Event: api.WikiImport, Pages: len(i.pages)}, nil)
	s.mu.Lock()
	delete(s.imports, id)
	s.mu.Unlock()
	return s.pull(ctx, s.wiki(i.place))
}
