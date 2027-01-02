package board

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"foxterm/internal/domain/board"
	"foxterm/internal/domain/org"
	"foxterm/protocol/api"
)

const maxFound = 200

// View is what the page shows of one board.
type View struct {
	Boards []api.Board `json:"boards"` // by their names
	// Board is the ID of the one that Cards are from. It is empty if there is none.
	Board string       `json:"board"`
	Cards []board.Card `json:"cards"` // in the order of the board
	// Left is how many issues are not in Cards because they were done long ago.
	Left int `json:"left"`
	// Old says that the server has no boards, because it is an older version. Silent says that it does not answer.
	Old     bool   `json:"old"`
	Silent  bool   `json:"silent"`
	Problem string `json:"problem"` // why the copy is not up to date
	// Ready is false until this computer has everything for the first time.
	Ready   bool      `json:"ready"`
	Checked time.Time `json:"checked"`
	// Older is how many issues are newer here than on the server, which was restored from a backup.
	Older int `json:"older"`
	// Draft is a new issue that was not added yet.
	Draft *board.Draft `json:"draft"`
}

// Open is one issue, with what the user has not sent of it.
type Open struct {
	Issue    api.Issue     `json:"issue"`
	Key      string        `json:"key"`
	Tag      string        `json:"tag"` // for SaveText
	Comments []api.Comment `json:"comments"`
	Images   []api.Image   `json:"images"`
	// Inside has the issues of an epic.
	Inside []board.Card  `json:"inside"`
	Drafts []board.Draft `json:"drafts"`
}

// Saved has Newer if somebody else has saved the text meanwhile. Then nothing was saved.
type Saved struct {
	Revision int64 `json:"revision"`
	Newer    *Open `json:"newer"`
}

// open returns the boards of an organization with their lock held, if the user may read them.
func (s *Service) open(account, organization string) (*one, error) {
	if err := s.cfg.Refuse(); err != nil {
		return nil, err
	}
	w := s.of(board.Place{Account: account, Org: organization})
	w.mu.Lock()
	if err := w.loadLocked(); err != nil {
		w.mu.Unlock()
		return nil, err
	}
	return w, nil
}

// drafted returns the issues with a draft.
func (w *one) draftedLocked() map[string]bool {
	out := map[string]bool{}
	for _, d := range w.drafts {
		switch d.Kind {
		case board.DraftText, board.DraftComment:
			out[d.On] = true
		case board.DraftEdit:
			out[w.copy.Comments[d.On].Issue] = true
		}
	}
	return out
}

// Look returns a board, or the first one if there is none with this ID.
func (s *Service) Look(account, organization, id string) (View, error) {
	w, err := s.open(account, organization)
	if err != nil {
		return View{}, err
	}
	v := View{Boards: []api.Board{}, Cards: []board.Card{}, Problem: w.problem, Ready: !w.copy.Checked.IsZero(), Checked: w.copy.Checked, Older: len(w.older.Issues)}
	for _, b := range w.copy.Boards {
		b.Columns, b.Labels = slices.Concat([]api.BoardColumn{}, b.Columns), slices.Concat([]api.BoardLabel{}, b.Labels)
		v.Boards = append(v.Boards, b)
	}
	slices.SortFunc(v.Boards, func(a, b api.Board) int {
		if n := strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); n != 0 {
			return n
		}
		return strings.Compare(a.ID, b.ID)
	})
	if _, ok := w.copy.Boards[id]; ok {
		v.Board = id
	} else if len(v.Boards) > 0 {
		v.Board = v.Boards[0].ID
	}
	if v.Board != "" {
		v.Cards, v.Left = w.copy.Cards(v.Board, s.cfg.Now().Add(-board.DoneFor), nil, w.draftedLocked())
		if d, ok := w.drafts[board.Draft{Kind: board.DraftIssue, On: v.Board}.Name()]; ok {
			v.Draft = &d
		}
	}
	w.mu.Unlock()
	v.Old, v.Silent = s.follower.State(account)
	return v, nil
}

// Search returns the issues of a board with these words, also those that Look leaves out, in the order of the board.
func (s *Service) Search(account, organization, id, query string) ([]board.Card, error) {
	w, err := s.open(account, organization)
	if err != nil {
		return nil, err
	}
	defer w.mu.Unlock()
	found := map[string]bool{}
	for _, i := range w.index.Search(w.copy, id, query, maxFound) {
		found[i] = true
	}
	cards, _ := w.copy.Cards(id, time.Time{}, func(i api.Issue) bool { return found[i.ID] }, w.draftedLocked())
	return cards, nil
}

func (s *Service) Open(account, organization, id string) (Open, error) {
	w, err := s.open(account, organization)
	if err != nil {
		return Open{}, err
	}
	defer w.mu.Unlock()
	i, ok := w.copy.Issues[id]
	if !ok {
		return Open{}, errIssue
	}
	i.Labels = slices.Concat([]string{}, i.Labels)
	o := Open{Issue: i, Key: w.copy.Key(i), Tag: w.copy.Tag, Comments: w.copy.CommentsOf(id), Images: w.copy.ImagesOf(id), Inside: []board.Card{}, Drafts: []board.Draft{}}
	if i.Kind == api.Epic {
		o.Inside, _ = w.copy.Cards(i.Board, time.Time{}, func(x api.Issue) bool { return x.Epic == id }, nil)
	}
	for _, d := range w.drafts {
		if d.Kind != board.DraftIssue && (d.On == id || w.copy.Comments[d.On].Issue == id) {
			o.Drafts = append(o.Drafts, d)
		}
	}
	slices.SortFunc(o.Drafts, func(a, b board.Draft) int { return strings.Compare(a.Name(), b.Name()) })
	return o, nil
}

// KeepDraft also works while FoxTerm is locked: the last words come from a page that is closing.
func (s *Service) KeepDraft(account, organization string, d board.Draft) error {
	if len(d.Title)+len(d.Text()) > 4*api.MaxIssueBody {
		return errors.New("This is too long to keep it.")
	}
	w := s.of(board.Place{Account: account, Org: organization})
	w.mu.Lock()
	err := w.loadLocked()
	had, ok := w.drafts[d.Name()]
	if err == nil {
		d.Sent = had.Sent
		err = w.keepLocked(d)
	}
	w.mu.Unlock()
	if err == nil && !ok {
		s.cfg.OnChange(account, organization)
	}
	return err
}

func (w *one) keepLocked(d board.Draft) error {
	d.Time = w.s.cfg.Now()
	err := w.s.cfg.Store.WriteDraft(w.place, d)
	if err == nil {
		w.drafts[d.Name()] = d
	}
	return err
}

func (s *Service) DropDraft(account, organization, kind, on string) error {
	if err := s.cfg.Refuse(); err != nil {
		return err
	}
	return s.removeDraft(account, organization, board.Draft{Kind: kind, On: on}.Name())
}

func (s *Service) removeDraft(account, organization, name string) error {
	w := s.of(board.Place{Account: account, Org: organization})
	w.mu.Lock()
	_, had := w.drafts[name]
	err := s.cfg.Store.RemoveDraft(w.place, name)
	if err == nil {
		delete(w.drafts, name)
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
		_ = w.Pull(ctx)
	}
	return err
}

func code(err error) api.Code {
	if e, ok := errors.AsType[*api.Error](err); ok {
		return e.Code
	}
	return ""
}

// AddBoard gives the board and its columns their IDs, and returns the one of the board.
func (s *Service) AddBoard(ctx context.Context, account, organization string, b api.NewBoard) (string, error) {
	b.ID = s.cfg.NewID()
	b.Columns = slices.Clone(b.Columns)
	for i := range b.Columns {
		b.Columns[i].ID = s.cfg.NewID()
	}
	return b.ID, s.change(ctx, account, organization, "POST", org.Path(api.PathBoards, organization), b, nil)
}

// SaveBoard gives an ID to columns and labels that have none.
func (s *Service) SaveBoard(ctx context.Context, account, organization, id string, b api.SaveBoard) error {
	b.Columns, b.Labels = slices.Clone(b.Columns), slices.Clone(b.Labels)
	for i := range b.Columns {
		if b.Columns[i].ID == "" {
			b.Columns[i].ID = s.cfg.NewID()
		}
	}
	for i := range b.Labels {
		if b.Labels[i].ID == "" {
			b.Labels[i].ID = s.cfg.NewID()
		}
	}
	w, err := s.open(account, organization)
	if err != nil {
		return err
	}
	b.Tag = w.copy.Tag
	w.mu.Unlock()
	return s.change(ctx, account, organization, "PUT", org.Path(api.PathBoard, organization, id), b, nil)
}

// DeleteBoard is for good, with all issues.
func (s *Service) DeleteBoard(ctx context.Context, account, organization, id string) error {
	return s.change(ctx, account, organization, "DELETE", org.Path(api.PathBoard, organization, id), nil, nil)
}

func (s *Service) AddLabel(ctx context.Context, account, organization, id, name, color string) (string, error) {
	l := api.BoardLabel{ID: s.cfg.NewID(), Name: name, Color: color}
	return l.ID, s.change(ctx, account, organization, "POST", org.Path(api.PathBoardLabels, organization, id), l, nil)
}

// sending prepares a draft for a request whose answer may never come. It keeps the ID that it is sent with, so that the next
// attempt does not add it a second time. Again says that there was one before.
func (s *Service) sending(account, organization string, d board.Draft) (id string, again bool, err error) {
	w, err := s.open(account, organization)
	if err != nil {
		return "", false, err
	}
	defer w.mu.Unlock()
	if had := w.drafts[d.Name()]; had.Sent != "" {
		d.Sent, again = had.Sent, true
	} else {
		d.Sent = s.cfg.NewID()
	}
	return d.Sent, again, w.keepLocked(d)
}

// AddIssue returns the ID of a new issue.
func (s *Service) AddIssue(ctx context.Context, account, organization, id string, n api.NewIssue) (string, error) {
	var ok1, ok2 bool
	if n.Title, ok1 = api.IssueTitle(n.Title); !ok1 {
		return "", errors.New("The title is empty or too long.")
	}
	if n.Body, ok2 = api.IssueBody(n.Body); !ok2 {
		return "", errors.New("The description is too long.")
	}
	n.ID = ""
	d := board.Draft{Kind: board.DraftIssue, On: id, Issue: &n}
	added, again, err := s.sending(account, organization, d)
	if err != nil {
		return "", err
	}
	n.ID = added
	err = s.withImages(ctx, account, organization, id, n.Body, func() error {
		return s.change(ctx, account, organization, "POST", org.Path(api.PathBoardIssues, organization, id), n, nil)
	})
	if err == nil && again {
		// The server can have the one of an earlier attempt, which the user has changed since then.
		w, err := s.open(account, organization)
		if err != nil {
			return "", err
		}
		tag, now := w.copy.Tag, w.copy.Issues[added]
		w.mu.Unlock()
		if c, changed := board.Changed(now, n, tag); changed && now.Revision == 1 {
			if err := s.change(ctx, account, organization, "PATCH", org.Path(api.PathIssue, organization, added), c, nil); err != nil {
				return "", err
			}
		}
	}
	if err != nil {
		return "", err
	}
	return added, s.removeDraft(account, organization, d.Name())
}

// Change changes everything of an issue but its text. If somebody else has changed the same, the error says who.
func (s *Service) Change(ctx context.Context, account, organization, id string, parts []api.IssuePart, add, remove []string) error {
	w, err := s.open(account, organization)
	if err != nil {
		return err
	}
	c := api.ChangeIssue{Tag: w.copy.Tag, Parts: parts, Add: add, Remove: remove}
	w.mu.Unlock()
	return s.change(ctx, account, organization, "PATCH", org.Path(api.PathIssue, organization, id), c, nil)
}

// SaveText never replaces what somebody else has written, see Saved.
func (s *Service) SaveText(ctx context.Context, account, organization, id, tag string, text api.IssueText) (Saved, error) {
	w, err := s.open(account, organization)
	if err != nil {
		return Saved{}, err
	}
	on := w.copy.Issues[id].Board
	w.mu.Unlock()
	if on == "" {
		return Saved{}, errIssue
	}
	var out api.IssueSaved
	err = s.withImages(ctx, account, organization, on, text.Body, func() error {
		return s.change(ctx, account, organization, "PATCH", org.Path(api.PathIssue, organization, id), api.ChangeIssue{Tag: tag, Text: &text}, &out)
	})
	if code(err) == api.CodeStale {
		newer, err2 := s.Open(account, organization, id)
		if err2 != nil {
			return Saved{}, err2
		}
		if newer.Issue.Revision == text.Base && newer.Tag == tag {
			return Saved{}, err // it did not get the other one
		}
		return Saved{Newer: &newer}, nil
	}
	if err != nil {
		return Saved{}, err
	}
	_ = s.removeDraft(account, organization, board.Draft{Kind: board.DraftText, On: id}.Name()) // it would only say what the issue says
	return Saved{Revision: out.Revision}, nil
}

func (s *Service) Move(ctx context.Context, account, organization, id string, to api.MoveIssues) error {
	return s.change(ctx, account, organization, "POST", org.Path(api.PathBoardMove, organization, id), to, nil)
}

// Delete puts an issue into the trash. Drafts stay, for when it comes back.
func (s *Service) Delete(ctx context.Context, account, organization, id string) error {
	return s.change(ctx, account, organization, "DELETE", org.Path(api.PathIssue, organization, id), nil, nil)
}

func (s *Service) Trash(ctx context.Context, account, organization string) (out []api.IssueTrashed, err error) {
	if err := s.cfg.Refuse(); err != nil {
		return nil, err
	}
	err = s.cfg.Call(ctx, account, "GET", org.Path(api.PathBoardTrash, organization), nil, &out)
	return out, err
}

func (s *Service) Restore(ctx context.Context, account, organization, id string) error {
	return s.change(ctx, account, organization, "POST", org.Path(api.PathIssueRestore, organization, id), nil, nil)
}

// Wipe removes an issue in the trash for good.
func (s *Service) Wipe(ctx context.Context, account, organization, id string) error {
	return s.change(ctx, account, organization, "DELETE", org.Path(api.PathIssueForever, organization, id), nil, nil)
}

// Events returns what was changed before one of them, or the newest if it is 0.
func (s *Service) Events(ctx context.Context, account, organization, id string, before int64) (out []api.IssueEvent, err error) {
	if err := s.cfg.Refuse(); err != nil {
		return nil, err
	}
	path := org.Path(api.PathIssueEvents, organization, id)
	if before > 0 {
		path += "?" + url.Values{api.ParamBefore: {strconv.FormatInt(before, 10)}}.Encode()
	}
	err = s.cfg.Call(ctx, account, "GET", path, nil, &out)
	return out, err
}

// Event returns one with the text that the issue had after it.
func (s *Service) Event(ctx context.Context, account, organization, id string, number int64) (out api.IssueEvent, err error) {
	if err := s.cfg.Refuse(); err != nil {
		return out, err
	}
	err = s.cfg.Call(ctx, account, "GET", org.Path(api.PathIssueEvent, organization, id, strconv.FormatInt(number, 10)), nil, &out)
	return out, err
}

// AddComment is safe to call again after an error: the comment is never there twice.
func (s *Service) AddComment(ctx context.Context, account, organization, issue, body string) error {
	body, ok := api.CommentBody(body)
	if !ok {
		return errors.New("The comment is empty or too long.")
	}
	d := board.Draft{Kind: board.DraftComment, On: issue, Body: body}
	id, again, err := s.sending(account, organization, d)
	if err != nil {
		return err
	}
	w, err := s.open(account, organization)
	if err != nil {
		return err
	}
	on := w.copy.Issues[issue].Board
	w.mu.Unlock()
	if on == "" {
		return errIssue
	}
	err = s.withImages(ctx, account, organization, on, body, func() error {
		err := s.change(ctx, account, organization, "POST", org.Path(api.PathComments, organization, issue), api.NewComment{ID: id, Body: body}, nil)
		if err != nil || !again {
			return err
		}
		w, err := s.open(account, organization)
		if err != nil {
			return err
		}
		there := w.copy.Comments[id]
		w.mu.Unlock()
		if there.ID == "" || there.Gone || there.Body == body {
			return nil
		}
		return s.change(ctx, account, organization, "PUT", org.Path(api.PathComment, organization, issue, id), api.SaveComment{Body: body}, nil)
	})
	if err != nil {
		return err
	}
	return s.removeDraft(account, organization, d.Name())
}

// SaveComment changes an own comment.
func (s *Service) SaveComment(ctx context.Context, account, organization, id, body string) error {
	w, err := s.open(account, organization)
	if err != nil {
		return err
	}
	issue := w.copy.Comments[id].Issue
	on := w.copy.Issues[issue].Board
	w.mu.Unlock()
	if on == "" {
		return errIssue
	}
	err = s.withImages(ctx, account, organization, on, body, func() error {
		return s.change(ctx, account, organization, "PUT", org.Path(api.PathComment, organization, issue, id), api.SaveComment{Body: body}, nil)
	})
	if err != nil {
		return err
	}
	return s.removeDraft(account, organization, board.Draft{Kind: board.DraftEdit, On: id}.Name())
}

func (s *Service) DeleteComment(ctx context.Context, account, organization, id string) error {
	w, err := s.open(account, organization)
	if err != nil {
		return err
	}
	issue := w.copy.Comments[id].Issue
	w.mu.Unlock()
	if issue == "" {
		return errIssue
	}
	return s.change(ctx, account, organization, "DELETE", org.Path(api.PathComment, organization, issue, id), nil, nil)
}
