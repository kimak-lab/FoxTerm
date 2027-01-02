package orgs

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"foxterm/protocol/api"
	"foxterm/server/internal/store"
)

const (
	// boardAnswer and boardRows are for one answer, as wikiAnswer and wikiRows. Each table can have as many rows.
	boardAnswer = 2 << 20
	boardRows   = 500
)

var (
	errBoardKey     = fail(api.CodeInvalid, "A key has 2 to 6 letters from A to Z.")
	errBoardTaken   = fail(api.CodeConflict, "Another board has this key.")
	errBoardName    = fail(api.CodeInvalid, "A name has 1 to %d characters.", api.MaxBoardName)
	errBoardColumns = fail(api.CodeInvalid, "A board needs %d to %d named columns, with one for To do and one for Done.", api.MinBoardColumns, api.MaxBoardColumns)
	errBoardLabels  = fail(api.CodeInvalid, "A board can have at most %d labels, and each needs a name.", api.MaxBoardLabels)
	errBoardMoves   = fail(api.CodeConflict, "This column still has issues. Choose where they go.")
	errBoardStale   = fail(api.CodeStale, "Somebody has changed this board. Try again.")
	errBoardMany    = fail(api.CodeConflict, "An organization can have at most %d boards.", api.MaxBoards)
	errBoardFull    = fail(api.CodeConflict, "The boards are full. An Owner or Admin can empty the trash.")
)

// SetBoardSize says how many bytes the boards of an organization can have, with images and everything that was changed, or 0.
// Call it before anything else.
func (s *Service) SetBoardSize(most int64) { s.boardSize = most }

// taken are rows that were read from one table, and how far that table was read.
type taken[T any] struct {
	rows []T
	end  int64 // the last change that was read, or 0 if there is nothing after it
}

// take reads what has changed in a table until there is enough for an answer.
func take[T any](ctx context.Context, tx pgx.Tx, sql, org string, after int64, change func(T) int64, clean func(*T)) (out taken[T], err error) {
	rows, err := tx.Query(ctx, sql+" ORDER BY change LIMIT $3", org, after, boardRows)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	size := 0
	for rows.Next() {
		x, err := pgx.RowToStructByPos[T](rows)
		if err != nil {
			return out, err
		}
		clean(&x)
		body, err := json.Marshal(x)
		if err != nil {
			return out, err
		}
		out.rows = append(out.rows, x)
		if size += len(body); size > boardAnswer || len(out.rows) == boardRows {
			out.end = change(x)
			return out, nil
		}
	}
	return out, rows.Err()
}

// upTo keeps the rows that are not after a change.
func (x taken[T]) upTo(last int64, change func(T) int64) []T {
	return slices.DeleteFunc(x.rows, func(r T) bool { return change(r) > last })
}

const issueColumns = `id, board, number, kind, title, body, coalesce(col, ''), assignee, assignee_name, priority, points, coalesce(epic, ''), labels, coalesce(to_char(due, 'YYYY-MM-DD'), ''), place, revision, change, created, creator, edited, editor, agent, coalesce(done, '0001-01-01 00:00+00'), deleted IS NOT NULL`

// Boards returns what has changed since after. All tables are read up to the same change, so nobody hears of one before
// another one that was made earlier.
func (s *Service) Boards(ctx context.Context, w Who, org string, after int64) (out api.BoardChanges, err error) {
	_, err = s.enter(ctx, w, org, false, func(tx pgx.Tx, _ api.Role) error {
		// As in Wiki, nobody sees a higher number before a lower one. Everything up to this one is there.
		if err := tx.QueryRow(ctx, "SELECT board_tag, board FROM organizations WHERE id = $1", org).Scan(&out.Tag, &out.Last); err != nil {
			return err
		}
		if out.Last <= after {
			return nil
		}
		boardChange, issueChange := func(b api.Board) int64 { return b.Change }, func(i api.Issue) int64 { return i.Change }
		commentChange, imageChange := func(c api.Comment) int64 { return c.Change }, func(i api.Image) int64 { return i.Change }
		boards, err := take(ctx, tx, `SELECT id, key, name, (SELECT coalesce(json_agg(json_build_object('id', c.id, 'name', c.name, 'kind', c.kind, 'limit', c.most) ORDER BY c.place), '[]') FROM board_columns c WHERE c.org = b.org AND c.board = b.id),
			(SELECT coalesce(json_agg(json_build_object('id', l.id, 'name', l.name, 'color', l.color) ORDER BY lower(l.name), l.id), '[]') FROM board_labels l WHERE l.org = b.org AND l.board = b.id), change, gone FROM boards b WHERE org = $1 AND change > $2`, org, after, boardChange, func(*api.Board) {})
		if err != nil {
			return err
		}
		issues, err := take(ctx, tx, "SELECT "+issueColumns+" FROM issues WHERE org = $1 AND change > $2", org, after, issueChange, func(i *api.Issue) {
			if i.Deleted {
				*i = api.Issue{ID: i.ID, Change: i.Change, Deleted: true}
			}
		})
		if err != nil {
			return err
		}
		// What is in the trash with an issue comes again with it, see tell_again.
		const alive = " AND EXISTS (SELECT FROM issues i WHERE i.org = x.org AND i.id = x.issue AND i.deleted IS NULL)"
		comments, err := take(ctx, tx, "SELECT id, issue, time, person, author, agent, body, coalesce(edited, '0001-01-01 00:00+00'), change, gone, deleted_by FROM issue_comments x WHERE org = $1 AND change > $2"+alive, org, after, commentChange, func(*api.Comment) {})
		if err != nil {
			return err
		}
		images, err := take(ctx, tx, "SELECT id, issue, coalesce(comment, ''), name, type, octet_length(data), width, height, change, gone FROM issue_images x WHERE org = $1 AND change > $2"+alive, org, after, imageChange, func(*api.Image) {})
		if err != nil {
			return err
		}
		for _, end := range []int64{boards.end, issues.end, comments.end, images.end} {
			if end > 0 && end < out.Last {
				out.Last, out.More = end, true
			}
		}
		out.Boards, out.Issues = boards.upTo(out.Last, boardChange), issues.upTo(out.Last, issueChange)
		out.Comments, out.Images = comments.upTo(out.Last, commentChange), images.upTo(out.Last, imageChange)
		return nil
	})
	return out, err
}

func changeBoard(ctx context.Context, tx pgx.Tx, org string, n int) (first int64, err error) {
	err = tx.QueryRow(ctx, "SELECT next_board($1, $2)", org, n).Scan(&first)
	return first, err
}

// roomInBoards is for the end of everything that adds something.
func (s *Service) roomInBoards(ctx context.Context, tx pgx.Tx, org string) error {
	var size int64
	if err := tx.QueryRow(ctx, "SELECT board_size FROM organizations WHERE id = $1", org).Scan(&size); err != nil {
		return err
	}
	if s.boardSize > 0 && size > s.boardSize {
		return errBoardFull
	}
	return nil
}

// boardTag refuses what somebody did with a board as it was before a backup was restored.
func boardTag(ctx context.Context, tx pgx.Tx, org, tag string) error {
	var now string
	if err := tx.QueryRow(ctx, "SELECT board_tag FROM organizations WHERE id = $1", org).Scan(&now); err != nil {
		return err
	} else if now != tag {
		return errBoardStale
	}
	return nil
}

func boardThere(ctx context.Context, tx pgx.Tx, org, id string) error {
	var x int
	return missing(tx.QueryRow(ctx, "SELECT 1 FROM boards WHERE org = $1 AND id = $2 AND NOT gone", org, id).Scan(&x), errNotFound)
}

func (s *Service) AddBoard(ctx context.Context, w Who, org string, r api.NewBoard) error {
	name, ok := api.BoardName(r.Name)
	if !api.BoardID(r.ID) {
		return errNoSense
	} else if !ok {
		return errBoardName
	} else if !api.BoardKey(r.Key) {
		return errBoardKey
	}
	columns, ok := api.BoardColumns(r.Columns)
	if !ok {
		return errBoardColumns
	}
	_, err := s.enter(ctx, w, org, true, func(tx pgx.Tx, role api.Role) error {
		if role == api.Member {
			return errForbidden
		}
		var known, taken bool
		var there int
		if err := tx.QueryRow(ctx, "SELECT coalesce(bool_or(id = $2), false), coalesce(bool_or(key = $3 AND NOT gone), false), count(*) FILTER (WHERE NOT gone) FROM boards WHERE org = $1", org, r.ID, r.Key).Scan(&known, &taken, &there); err != nil {
			return err
		}
		if known {
			return nil
		} else if taken {
			return errBoardTaken
		} else if there >= api.MaxBoards {
			return errBoardMany
		}
		change, err := changeBoard(ctx, tx, org, 1)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO boards (org, id, key, name, change) VALUES ($1, $2, $3, $4, $5)", org, r.ID, r.Key, name, change); err != nil {
			return err
		}
		if err := saveColumns(ctx, tx, org, r.ID, columns); err != nil {
			return err
		}
		return note(ctx, tx, w, org, entry{Event: boardCreate, Subject: r.Key})
	})
	return err
}

// saveColumns adds and changes columns. It removes none.
func saveColumns(ctx context.Context, tx pgx.Tx, org, board string, list []api.BoardColumn) error {
	for i, c := range list {
		if _, err := tx.Exec(ctx, `INSERT INTO board_columns (org, board, id, name, kind, most, place) VALUES ($1, $2, $3, $4, $5, $6, $7)
			ON CONFLICT (org, board, id) DO UPDATE SET name = excluded.name, kind = excluded.kind, most = excluded.most, place = excluded.place`, org, board, c.ID, c.Name, c.Kind, c.Limit, i); err != nil {
			return err
		}
	}
	return nil
}

// SaveBoard changes the name, the columns, and the labels of a board.
func (s *Service) SaveBoard(ctx context.Context, w Who, org, id string, r api.SaveBoard) error {
	name, ok := api.BoardName(r.Name)
	if !ok {
		return errBoardName
	}
	columns, ok := api.BoardColumns(r.Columns)
	if !ok {
		return errBoardColumns
	}
	labels, ok := api.BoardLabels(r.Labels)
	if !ok {
		return errBoardLabels
	}
	_, err := s.enter(ctx, w, org, true, func(tx pgx.Tx, role api.Role) error {
		if role == api.Member {
			return errForbidden
		}
		var now int64
		if err := tx.QueryRow(ctx, "SELECT change FROM boards WHERE org = $1 AND id = $2 AND NOT gone", org, id).Scan(&now); err != nil {
			return missing(err, errNotFound)
		}
		if err := boardTag(ctx, tx, org, r.Tag); err != nil {
			return err
		} else if now != r.Base {
			return errBoardStale
		}
		// Before anything is saved, so that what is in another kind of column now gets its time.
		kinds := map[string]string{}
		rows, err := tx.Query(ctx, "SELECT id, kind FROM board_columns WHERE org = $1 AND board = $2", org, id)
		if err != nil {
			return err
		}
		var column, kind string
		if _, err := pgx.ForEachRow(rows, []any{&column, &kind}, func() error { kinds[column] = kind; return nil }); err != nil {
			return err
		}
		if err := saveColumns(ctx, tx, org, id, columns); err != nil {
			return err
		}
		keep := map[string]string{}
		for _, c := range columns {
			keep[c.ID] = c.Kind
		}
		for _, old := range slices.Sorted(maps.Keys(kinds)) {
			to, stays := keep[old]
			switch {
			case !stays:
				if err := removeColumn(ctx, tx, org, id, old, r.Moves[old], keep); err != nil {
					return err
				}
			case to != kinds[old] && (to == api.ColumnDone || kinds[old] == api.ColumnDone):
				list, err := ids(ctx, tx, "SELECT id FROM issues WHERE org = $1 AND board = $2 AND col = $3", org, id, old)
				if err != nil {
					return err
				}
				if err := changeIssues(ctx, tx, org, list, "done = CASE WHEN $4 THEN now() END", to == api.ColumnDone); err != nil {
					return err
				}
			}
		}
		still := make([]string, 0, len(labels))
		for _, l := range labels {
			still = append(still, l.ID)
			if err := saveLabel(ctx, tx, org, id, l); err != nil {
				return err
			}
		}
		gone, err := ids(ctx, tx, "DELETE FROM board_labels WHERE org = $1 AND board = $2 AND id <> ALL ($3) RETURNING id", org, id, still)
		if err != nil {
			return err
		}
		for _, l := range gone {
			list, err := ids(ctx, tx, "SELECT id FROM issues WHERE org = $1 AND board = $2 AND $3 = ANY (labels)", org, id, l)
			if err != nil {
				return err
			}
			if err := changeIssues(ctx, tx, org, list, "labels = array_remove(labels, $4)", l); err != nil {
				return err
			}
		}
		change, err := changeBoard(ctx, tx, org, 1)
		if err != nil {
			return err
		}
		if err := one(tx.Exec(ctx, "UPDATE boards SET name = $3, change = $4 WHERE org = $1 AND id = $2", org, id, name, change)); err != nil {
			return err
		}
		return s.roomInBoards(ctx, tx, org)
	})
	return err
}

// ids returns the only column of a query.
func ids(ctx context.Context, tx pgx.Tx, sql string, args ...any) ([]string, error) {
	rows, err := tx.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// changeIssues sets the same in many issues, and gives each of them a change. args begin at $4.
func changeIssues(ctx context.Context, tx pgx.Tx, org string, list []string, set string, args ...any) error {
	if len(list) == 0 {
		return nil
	}
	first, err := changeBoard(ctx, tx, org, len(list))
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "UPDATE issues i SET "+set+", change = $3 + x.n - 1 FROM unnest($2::text[]) WITH ORDINALITY x (id, n) WHERE i.org = $1 AND i.id = x.id", append([]any{org, list, first}, args...)...)
	return err
}

// removeColumn moves what is in a column into another one that stays.
func removeColumn(ctx context.Context, tx pgx.Tx, org, board, column, to string, keep map[string]string) error {
	var used bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM issues WHERE org = $1 AND board = $2 AND col = $3)", org, board, column).Scan(&used); err != nil {
		return err
	}
	if used {
		if keep[to] == "" {
			return errBoardMoves
		}
		if _, err := tx.Exec(ctx, "SELECT empty_column($1, $2, $3, $4)", org, board, column, to); err != nil {
			return err
		}
	}
	_, err := tx.Exec(ctx, "DELETE FROM board_columns WHERE org = $1 AND board = $2 AND id = $3", org, board, column)
	return err
}

func saveLabel(ctx context.Context, tx pgx.Tx, org, board string, l api.BoardLabel) error {
	_, err := tx.Exec(ctx, `INSERT INTO board_labels (org, board, id, name, color) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (org, board, id) DO UPDATE SET name = excluded.name, color = excluded.color`, org, board, l.ID, l.Name, l.Color)
	return err
}

// AddBoardLabel is for every member. One with the same ID stays as it is.
func (s *Service) AddBoardLabel(ctx context.Context, w Who, org, id string, l api.BoardLabel) error {
	list, ok := api.BoardLabels([]api.BoardLabel{l})
	if !ok {
		return errBoardLabels
	}
	_, err := s.enter(ctx, w, org, true, func(tx pgx.Tx, _ api.Role) error {
		if err := boardThere(ctx, tx, org, id); err != nil {
			return err
		}
		var known bool
		var n int
		if err := tx.QueryRow(ctx, "SELECT coalesce(bool_or(id = $3), false), count(*) FROM board_labels WHERE org = $1 AND board = $2", org, id, l.ID).Scan(&known, &n); err != nil {
			return err
		}
		if known {
			return nil
		} else if n >= api.MaxBoardLabels {
			return errBoardLabels
		}
		if err := saveLabel(ctx, tx, org, id, list[0]); err != nil {
			return err
		}
		return tellBoard(ctx, tx, org, id)
	})
	return err
}

// tellBoard makes everybody ask for a board again.
func tellBoard(ctx context.Context, tx pgx.Tx, org, id string) error {
	change, err := changeBoard(ctx, tx, org, 1)
	if err != nil {
		return err
	}
	return one(tx.Exec(ctx, "UPDATE boards SET change = $3 WHERE org = $1 AND id = $2", org, id, change))
}

// WipeBoard removes a board for good, with all of its issues.
func (s *Service) WipeBoard(ctx context.Context, w Who, org, id string) error {
	_, err := s.enter(ctx, w, org, true, func(tx pgx.Tx, role api.Role) error {
		if role == api.Member {
			return errForbidden
		}
		var key string
		if err := tx.QueryRow(ctx, "SELECT key FROM boards WHERE org = $1 AND id = $2 AND NOT gone", org, id).Scan(&key); err != nil {
			return missing(err, errNotFound)
		}
		var n int
		if err := tx.QueryRow(ctx, "SELECT wipe_board($1, $2)", org, id).Scan(&n); err != nil {
			return err
		}
		return note(ctx, tx, w, org, entry{Event: boardDelete, Subject: key, Result: fmt.Sprintf("%d issues", n)})
	})
	return err
}

// ToldBoard writes down what an app says that it has done with a board.
func (s *Service) ToldBoard(ctx context.Context, w Who, org string, e api.BoardEvent) error {
	if e.Event != api.BoardExport || e.Issues < 0 || e.Issues > api.MaxIssues {
		return errNoSense
	}
	_, err := s.enter(ctx, w, org, true, func(tx pgx.Tx, _ api.Role) error {
		return note(ctx, tx, w, org, entry{Event: e.Event, Result: fmt.Sprintf("%d issues", e.Issues)})
	})
	return err
}

// EmptyBoardTrash removes what is in the trash for api.IssueTrashDays, and images that no text has, until ctx ends.
func (s *Service) EmptyBoardTrash(ctx context.Context, failed func(error)) {
	t := time.NewTicker(forgetEvery)
	defer t.Stop()
	for {
		if err := cmp.Or(s.repeat(ctx, "SELECT empty_board_trash()"), s.repeat(ctx, "SELECT forget_images()")); err != nil && ctx.Err() == nil {
			failed(err)
		}
		select {
		case <-t.C:
		case <-ctx.Done():
			return
		}
	}
}

// repeat runs something in the database until it returns 0.
func (s *Service) repeat(ctx context.Context, sql string) error {
	for {
		var n int
		if err := s.store.In(ctx, store.Scope{}, func(tx pgx.Tx) error { return tx.QueryRow(ctx, sql).Scan(&n) }); err != nil || n == 0 {
			return err
		}
	}
}
