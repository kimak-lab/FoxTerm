package board

import (
	"context"
	"errors"
	"maps"
	"slices"

	"foxterm/internal/domain/board"
	"foxterm/internal/domain/org"
	"foxterm/protocol/api"
)

// Exported says where the files are. Missing is how many images could not be had.
type Exported struct {
	Folder  string `json:"folder"`
	Issues  int    `json:"issues"`
	Missing int    `json:"missing"`
}

// Export writes a board into a new folder in another one: a table, everything as JSON, and the images. With older, it writes
// what is newer here than on the server, of all boards, see View. told hears how many images are done.
func (s *Service) Export(ctx context.Context, account, organization, id, in string, older bool, told func(done, all int)) (Exported, error) {
	w, err := s.open(account, organization)
	if err != nil {
		return Exported{}, err
	}
	// Nothing is written while the lock is held: the folder can be on a slow disk.
	from, boards, name := w.copy, []string{id}, w.copy.Boards[id].Key
	if older {
		from, name = w.older, "FoxTerm"
		boards = slices.Sorted(maps.Keys(from.Boards))
	}
	var all []board.Exported
	issues := 0
	for _, b := range boards {
		if _, ok := from.Boards[b]; ok {
			e := from.Export(b)
			all, issues = append(all, e), issues+len(e.Issues)
		}
	}
	w.mu.Unlock()
	if len(all) == 0 {
		return Exported{}, errBoard
	}
	if issues == 0 {
		return Exported{}, errors.New("There are no issues to export.")
	}
	folder, err := s.cfg.Folders.Make(in, name)
	if err != nil {
		return Exported{}, err
	}
	defer folder.Close()
	out := Exported{Folder: folder.Path(), Issues: issues}
	var images []api.Image
	for _, e := range all {
		body, err := e.JSON()
		if err != nil {
			return out, err
		}
		if err := errors.Join(folder.Write(e.Board.Key+".json", body), folder.Write(e.Board.Key+".csv", e.CSV())); err != nil {
			return out, err
		}
		for _, i := range e.Issues {
			for _, p := range i.Images {
				images = append(images, p.Image)
			}
		}
	}
	// One after the other, so that they are never all in memory.
	for n, p := range images {
		data, err := s.bytes(ctx, account, organization, p.ID)
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		if err != nil {
			out.Missing++
		} else if err := folder.Write(board.ImageFile(p), data); err != nil {
			return out, err
		}
		told(n+1, len(images))
	}
	// The log of the organization has it. The files are there already, so an error would only confuse.
	_ = s.cfg.Call(ctx, account, "POST", org.Path(api.PathBoardLog, organization), api.BoardEvent{Event: api.BoardExport, Issues: issues}, nil)
	return out, nil
}

// DropOlder forgets what is newer here than on the server.
func (s *Service) DropOlder(account, organization string) error {
	w, err := s.open(account, organization)
	if err != nil {
		return err
	}
	if err = s.cfg.Store.DropOld(w.place); err == nil {
		w.older = board.NewCopy()
	}
	w.mu.Unlock()
	s.cfg.OnChange(account, organization)
	return err
}
