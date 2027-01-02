package orgs

import (
	"context"
	"errors"
	"slices"
	"strconv"

	"github.com/jackc/pgx/v5"

	"foxterm/protocol/api"
)

const (
	issueEvents = 100
	// shifted is how many issues get new places at once if there is no room left between two of them. More do only if those
	// have no room either.
	shifted = 64
)

var (
	errIssueTitle  = fail(api.CodeInvalid, "An issue needs a title with at most %d characters.", api.MaxWikiTitle)
	errIssueBody   = fail(api.CodeInvalid, "A description can have at most %d KB of text.", api.MaxIssueBody>>10)
	errIssueColumn = fail(api.CodeConflict, "This column is not there anymore. Choose another one.")
	errIssueEpic   = fail(api.CodeConflict, "This epic is not there anymore. Choose another one.")
	errIssuePerson = fail(api.CodeConflict, "Only members can be assigned.")
	errIssueLabel  = fail(api.CodeConflict, "This label is not there anymore. Choose another one.")
	errIssueLabels = fail(api.CodeConflict, "An issue can have at most %d labels.", api.MaxIssueLabels)
	errIssueKind   = fail(api.CodeConflict, "An epic stays an epic, and nothing else becomes one.")
	errIssueMany   = fail(api.CodeConflict, "An organization can have at most %d issues.", api.MaxIssues)
	errIssueText   = fail(api.CodeStale, "Somebody else has changed this text since.")
	errIssuePlace  = fail(api.CodeConflict, "The board has changed. Try again.")
	errEpicColumn  = fail(api.CodeInvalid, "An epic is in no column.")
)

// issue is what has to be known to change one.
type issue struct {
	Board, Kind, Column, Assignee, AssigneeName, Priority string
	Points                                                *int
	Epic                                                  string
	Labels                                                []string
	Due, Title, Body                                      string
	Revision, Number                                      int64
}

func issueNow(ctx context.Context, tx pgx.Tx, org, id string) (issue, error) {
	rows, err := tx.Query(ctx, `SELECT board, kind, coalesce(col, ''), assignee, assignee_name, priority, points, coalesce(epic, ''), labels, coalesce(to_char(due, 'YYYY-MM-DD'), ''), title, body, revision, number
		FROM issues WHERE org = $1 AND id = $2 AND deleted IS NULL`, org, id)
	if err != nil {
		return issue{}, err
	}
	x, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[issue])
	return x, missing(err, errNotFound)
}

// What follows returns the name of something for people, and refuses what is not there.

func columnName(ctx context.Context, tx pgx.Tx, org, board, id string) (name, kind string, err error) {
	err = tx.QueryRow(ctx, "SELECT name, kind FROM board_columns WHERE org = $1 AND board = $2 AND id = $3", org, board, id).Scan(&name, &kind)
	return name, kind, missing(err, errIssueColumn)
}

func personName(ctx context.Context, tx pgx.Tx, org, id string) (name string, err error) {
	err = tx.QueryRow(ctx, "SELECT p.name FROM members m JOIN persons p ON p.id = m.person WHERE m.org = $1 AND m.person = $2", org, id).Scan(&name)
	return name, missing(err, errIssuePerson)
}

func epicName(ctx context.Context, tx pgx.Tx, org, board, id string) (name string, err error) {
	err = tx.QueryRow(ctx, "SELECT b.key || '-' || i.number FROM issues i JOIN boards b ON b.org = i.org AND b.id = i.board WHERE i.org = $1 AND i.board = $2 AND i.id = $3 AND i.kind = 'epic' AND i.deleted IS NULL", org, board, id).Scan(&name)
	return name, missing(err, errIssueEpic)
}

func labelName(ctx context.Context, tx pgx.Tx, org, board, id string) (name string, err error) {
	err = tx.QueryRow(ctx, "SELECT name FROM board_labels WHERE org = $1 AND board = $2 AND id = $3", org, board, id).Scan(&name)
	return name, missing(err, errIssueLabel)
}

// write writes down what was done with an issue, see write_issue.
type write struct{ part, old, new, oldName, newName, state string }

func (x write) in(ctx context.Context, tx pgx.Tx, org, id, agent string) (revision int64, err error) {
	err = tx.QueryRow(ctx, "SELECT write_issue($1, $2, $3, $4, $5, $6, $7, $8, $9)", org, id, agent, x.part, x.old, x.new, x.oldName, x.newName, x.state).Scan(&revision)
	return revision, err
}

// AddIssue adds an issue behind all others.
func (s *Service) AddIssue(ctx context.Context, w Who, org, board string, r api.NewIssue) (out api.IssueAdded, err error) {
	title, ok := api.IssueTitle(r.Title)
	if !ok {
		return out, errIssueTitle
	}
	body, ok := api.IssueBody(r.Body)
	if !ok {
		return out, errIssueBody
	}
	if r.Priority == "" {
		r.Priority = "medium"
	}
	slices.Sort(r.Labels)
	r.Labels = slices.Compact(r.Labels)
	if !api.BoardID(r.ID) || !api.IssueKind(r.Kind) || !api.IssuePriority(r.Priority) || r.Points != nil && !slices.Contains(api.Points, *r.Points) || r.Due != "" && !api.IssueDue(r.Due) || r.Agent != "" && !api.WikiAgent(r.Agent) {
		return out, errNoSense
	}
	if r.Kind == api.Epic && (r.Column != "" || r.Epic != "") {
		return out, errEpicColumn
	}
	if len(r.Labels) > api.MaxIssueLabels {
		return out, errIssueLabels
	}
	_, err = s.enter(ctx, w, org, true, func(tx pgx.Tx, _ api.Role) error {
		if err := boardThere(ctx, tx, org, board); err != nil {
			return err
		}
		// Also one that is in the trash: this request has come twice.
		err := tx.QueryRow(ctx, "SELECT number FROM issues WHERE org = $1 AND id = $2", org, r.ID).Scan(&out.Number)
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		var there int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM issues WHERE org = $1 AND NOT gone", org).Scan(&there); err != nil {
			return err
		} else if there >= api.MaxIssues {
			return errIssueMany
		}
		var person, kind string
		if r.Kind != api.Epic {
			if _, kind, err = columnName(ctx, tx, org, board, r.Column); err != nil {
				return err
			}
		}
		if r.Assignee != "" {
			if person, err = personName(ctx, tx, org, r.Assignee); err != nil {
				return err
			}
		}
		if r.Epic != "" {
			if _, err := epicName(ctx, tx, org, board, r.Epic); err != nil {
				return err
			}
		}
		for _, l := range r.Labels {
			if _, err := labelName(ctx, tx, org, board, l); err != nil {
				return err
			}
		}
		if r.Labels == nil {
			r.Labels = []string{}
		}
		if err := tx.QueryRow(ctx, "UPDATE boards SET next = next + 1 WHERE org = $1 AND id = $2 RETURNING next - 1", org, board).Scan(&out.Number); err != nil {
			return err
		}
		change, err := changeBoard(ctx, tx, org, 1)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO issues (org, id, board, number, kind, title, body, col, assignee, assignee_name, priority, points, epic, labels, due, place, change, done)
			VALUES ($1, $2, $3, $4, $5, $6, $7, nullif($8, ''), $9, $10, $11, $12, nullif($13, ''), $14, nullif($15, '')::date, (SELECT coalesce(max(place), 0) + 1 FROM issues WHERE org = $1 AND board = $3), $16, CASE WHEN $17 THEN now() END)`,
			org, r.ID, board, out.Number, r.Kind, title, body, r.Column, r.Assignee, person, r.Priority, r.Points, r.Epic, r.Labels, r.Due, change, kind == api.ColumnDone); err != nil {
			return err
		}
		if _, err := (write{part: api.PartCreated, new: r.Column, state: kind}).in(ctx, tx, org, r.ID, r.Agent); err != nil {
			return err
		}
		if err := useImages(ctx, tx, org, r.ID, "", body); err != nil {
			return err
		}
		return s.roomInBoards(ctx, tx, org)
	})
	return out, err
}

// staleIssue says who has changed a part of an issue last.
func staleIssue(ctx context.Context, tx pgx.Tx, org, id, part string) error {
	var name string
	if err := tx.QueryRow(ctx, "SELECT name FROM issue_events WHERE org = $1 AND issue = $2 AND part = $3 ORDER BY number DESC LIMIT 1", org, id, part).Scan(&name); err != nil {
		return missing(err, errIssueText)
	}
	return fail(api.CodeStale, "%s has changed this first.", name)
}

func points(p *int) string {
	if p == nil {
		return ""
	}
	return strconv.Itoa(*p)
}

// ChangeIssue changes all of it, or nothing.
func (s *Service) ChangeIssue(ctx context.Context, w Who, org, id string, r api.ChangeIssue) (out api.IssueSaved, err error) {
	var title, body string
	if r.Text != nil {
		var ok bool
		if title, ok = api.IssueTitle(r.Text.Title); !ok {
			return out, errIssueTitle
		}
		if body, ok = api.IssueBody(r.Text.Body); !ok {
			return out, errIssueBody
		}
	}
	if r.Agent != "" && !api.WikiAgent(r.Agent) || len(r.Parts) > 7 || len(r.Add)+len(r.Remove) > api.MaxBoardLabels {
		return out, errNoSense
	}
	_, err = s.enter(ctx, w, org, true, func(tx pgx.Tx, _ api.Role) error {
		now, err := issueNow(ctx, tx, org, id)
		if err != nil {
			return err
		}
		if err := boardTag(ctx, tx, org, r.Tag); err != nil {
			return err
		}
		out.Revision = now.Revision
		changed := false
		for _, p := range r.Parts {
			did, err := changePart(ctx, tx, org, id, &now, p, r.Agent)
			if err != nil {
				return err
			}
			changed = changed || did
		}
		for _, add := range []bool{true, false} {
			list := r.Remove
			if add {
				list = r.Add
			}
			for _, l := range list {
				// One that is gone from the board is gone from the issue too.
				if slices.Contains(now.Labels, l) == add {
					continue
				}
				name, err := labelName(ctx, tx, org, now.Board, l)
				if err != nil {
					return err
				}
				x := write{part: api.PartLabel, old: l, oldName: name}
				if add {
					now.Labels, x = append(now.Labels, l), write{part: api.PartLabel, new: l, newName: name}
				} else {
					now.Labels = slices.DeleteFunc(now.Labels, func(s string) bool { return s == l })
				}
				if _, err := tx.Exec(ctx, "UPDATE issues SET labels = $3 WHERE org = $1 AND id = $2", org, id, now.Labels); err != nil {
					return err
				}
				if _, err := x.in(ctx, tx, org, id, r.Agent); err != nil {
					return err
				}
				changed = true
			}
		}
		if len(now.Labels) > api.MaxIssueLabels {
			return errIssueLabels
		}
		if r.Text != nil && (title != now.Title || body != now.Body) {
			if r.Text.Base != now.Revision {
				return staleIssue(ctx, tx, org, id, api.PartText)
			}
			if _, err := tx.Exec(ctx, "UPDATE issues SET title = $3, body = $4 WHERE org = $1 AND id = $2", org, id, title, body); err != nil {
				return err
			}
			if out.Revision, err = (write{part: api.PartText}).in(ctx, tx, org, id, r.Agent); err != nil {
				return err
			}
			if err := useImages(ctx, tx, org, id, "", body); err != nil {
				return err
			}
			changed = true
		}
		if !changed {
			return nil
		}
		if err := tellIssue(ctx, tx, org, id); err != nil {
			return err
		}
		return s.roomInBoards(ctx, tx, org)
	})
	return out, err
}

func tellIssue(ctx context.Context, tx pgx.Tx, org, id string) error {
	change, err := changeBoard(ctx, tx, org, 1)
	if err != nil {
		return err
	}
	return one(tx.Exec(ctx, "UPDATE issues SET change = $3 WHERE org = $1 AND id = $2", org, id, change))
}

// changePart changes one thing of an issue, and now with it. It returns false if there is nothing to change.
func changePart(ctx context.Context, tx pgx.Tx, org, id string, now *issue, p api.IssuePart, agent string) (changed bool, err error) {
	x := write{part: p.Part, old: p.Old, new: p.New, oldName: p.Old, newName: p.New}
	var is, set string
	var value any = p.New
	switch p.Part {
	case api.PartKind:
		if is, set = now.Kind, "kind = $3"; !api.IssueKind(p.New) {
			return false, errNoSense
		}
		if p.New != is && (p.New == api.Epic || is == api.Epic) {
			return false, errIssueKind
		}
	case api.PartPriority:
		if is, set = now.Priority, "priority = $3"; !api.IssuePriority(p.New) {
			return false, errNoSense
		}
	case api.PartDue:
		if is, set = now.Due, "due = nullif($3, '')::date"; p.New != "" && !api.IssueDue(p.New) {
			return false, errNoSense
		}
	case api.PartPoints:
		is, set, value = points(now.Points), "points = $3", (*int)(nil)
		if p.New != "" {
			n, err := strconv.Atoi(p.New)
			if err != nil || !slices.Contains(api.Points, n) {
				return false, errNoSense
			}
			value = &n
		}
	case api.PartColumn:
		is, set = now.Column, "col = $3"
		if now.Kind == api.Epic {
			return false, errEpicColumn
		}
	case api.PartAssignee:
		is, set = now.Assignee, "assignee = $3, assignee_name = $4"
	case api.PartEpic:
		if is, set = now.Epic, "epic = nullif($3, '')"; now.Kind == api.Epic && p.New != "" {
			return false, errIssueEpic
		}
	default:
		return false, errNoSense
	}
	if is == p.New {
		return false, nil
	}
	if is != p.Old {
		return false, staleIssue(ctx, tx, org, id, p.Part)
	}
	args := []any{org, id, value}
	switch p.Part {
	case api.PartColumn:
		if x.newName, x.state, err = columnName(ctx, tx, org, now.Board, p.New); err != nil {
			return false, err
		}
		if x.oldName, _, err = columnName(ctx, tx, org, now.Board, p.Old); err != nil {
			return false, err
		}
		// From one such column into another one, it was done before.
		set += ", done = CASE WHEN $4 THEN coalesce(done, now()) END"
		args = append(args, x.state == api.ColumnDone)
		now.Column = p.New
	case api.PartAssignee:
		x.oldName, x.newName = now.AssigneeName, ""
		if p.New != "" {
			if x.newName, err = personName(ctx, tx, org, p.New); err != nil {
				return false, err
			}
		}
		args = append(args, x.newName)
	case api.PartEpic:
		if p.Old != "" {
			if x.oldName, err = epicName(ctx, tx, org, now.Board, p.Old); err != nil {
				return false, err
			}
		}
		if p.New != "" {
			if x.newName, err = epicName(ctx, tx, org, now.Board, p.New); err != nil {
				return false, err
			}
		}
	}
	if _, err := tx.Exec(ctx, "UPDATE issues SET "+set+" WHERE org = $1 AND id = $2", args...); err != nil {
		return false, err
	}
	_, err = x.in(ctx, tx, org, id, agent)
	return true, err
}

// MoveIssues moves all of them, or nothing.
func (s *Service) MoveIssues(ctx context.Context, w Who, org, board string, r api.MoveIssues) error {
	if len(r.Issues) == 0 || len(r.Issues) > api.MaxMoveIssues || r.Before != "" && r.After != "" || r.Agent != "" && !api.WikiAgent(r.Agent) {
		return errNoSense
	}
	list := make([]string, len(r.Issues))
	for i, x := range r.Issues {
		if list[i] = x.ID; slices.Contains(list[:i], x.ID) {
			return errNoSense
		}
	}
	_, err := s.enter(ctx, w, org, true, func(tx pgx.Tx, _ api.Role) error {
		if err := boardThere(ctx, tx, org, board); err != nil {
			return err
		}
		for _, m := range r.Issues {
			now, err := issueNow(ctx, tx, org, m.ID)
			if err != nil {
				return err
			} else if now.Board != board {
				return errNotFound
			}
			if r.To != "" {
				changed, err := changePart(ctx, tx, org, m.ID, &now, api.IssuePart{Part: api.PartColumn, Old: m.From, New: r.To}, r.Agent)
				if err != nil {
					return err
				}
				if changed {
					if err := tellIssue(ctx, tx, org, m.ID); err != nil {
						return err
					}
				}
			}
		}
		if r.Before != "" || r.After != "" {
			if err := placeIssues(ctx, tx, org, board, list, r.Before, r.After); err != nil {
				return err
			}
		}
		return s.roomInBoards(ctx, tx, org)
	})
	return err
}

// placeIssues puts issues before or after another one. There is one order for the whole board. Only if there is no room left do
// the issues behind them get new places too.
func placeIssues(ctx context.Context, tx pgx.Tx, org, board string, list []string, before, after string) error {
	next := before
	if next == "" {
		next = after
	}
	if slices.Contains(list, next) {
		return errIssuePlace
	}
	const others = " FROM issues WHERE org = $1 AND board = $2 AND id <> ALL ($3) AND NOT gone "
	var at float64
	if err := tx.QueryRow(ctx, "SELECT place"+others+"AND id = $4 AND deleted IS NULL", org, board, list, next).Scan(&at); err != nil {
		return missing(err, errIssuePlace)
	}
	// Two can have the same place, and then the ID decides.
	low, high := at, at
	var err error
	if before != "" {
		err = tx.QueryRow(ctx, "SELECT place"+others+"AND (place, id) < ($4, $5) ORDER BY place DESC, id DESC LIMIT 1", org, board, list, at, next).Scan(&low)
		if errors.Is(err, pgx.ErrNoRows) {
			low, err = at-float64(len(list))-1, nil
		}
	} else {
		err = tx.QueryRow(ctx, "SELECT place"+others+"AND (place, id) > ($4, $5) ORDER BY place, id LIMIT 1", org, board, list, at, next).Scan(&high)
		if errors.Is(err, pgx.ErrNoRows) {
			high, err = at+float64(len(list))+1, nil
		}
	}
	if err != nil {
		return err
	}
	if places, ok := spread(low, high, len(list)); ok {
		return putIssues(ctx, tx, org, list, places)
	}
	// What is behind them, as far as there is room again.
	compare := ">="
	if after != "" {
		compare = ">"
	}
	for n := shifted; ; n *= 4 {
		rows, err := tx.Query(ctx, "SELECT id, place"+others+"AND (place, id) "+compare+" ($4, $5) ORDER BY place, id LIMIT $6", org, board, list, at, next, n+1)
		if err != nil {
			return err
		}
		behind, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct {
			ID    string
			Place float64
		}])
		if err != nil {
			return err
		}
		all := slices.Clone(list)
		end := low
		if len(behind) > n { // the last one stays where it is
			end, behind = behind[n].Place, behind[:n]
		} else {
			end = low + float64(len(list)+len(behind)) + 1
			if len(behind) > 0 {
				end = max(end, behind[len(behind)-1].Place)
			}
		}
		for _, b := range behind {
			all = append(all, b.ID)
		}
		if places, ok := spread(low, end, len(all)); ok {
			return putIssues(ctx, tx, org, all, places)
		}
	}
}

// spread returns n places between two others. ok is false if they would be too close to tell them apart.
func spread(low, high float64, n int) (out []float64, ok bool) {
	last := low
	for i := range n {
		x := low + (high-low)*float64(i+1)/float64(n+1)
		if x <= last || x >= high {
			return nil, false
		}
		out, last = append(out, x), x
	}
	return out, true
}

func putIssues(ctx context.Context, tx pgx.Tx, org string, list []string, places []float64) error {
	first, err := changeBoard(ctx, tx, org, len(list))
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "UPDATE issues i SET place = x.place, change = $4 + x.n - 1 FROM unnest($2::text[], $3::float8[]) WITH ORDINALITY x (id, place, n) WHERE i.org = $1 AND i.id = x.id", org, list, places, first)
	return err
}

// DeleteIssue puts an issue into the trash. What is in an epic stays, and is in none then.
func (s *Service) DeleteIssue(ctx context.Context, w Who, org, id string) error {
	_, err := s.enter(ctx, w, org, true, func(tx pgx.Tx, _ api.Role) error {
		now, err := issueNow(ctx, tx, org, id)
		if err != nil {
			return err
		}
		if now.Kind == api.Epic {
			name, err := epicName(ctx, tx, org, now.Board, id)
			if err != nil {
				return err
			}
			list, err := ids(ctx, tx, "SELECT id FROM issues WHERE org = $1 AND epic = $2", org, id)
			if err != nil {
				return err
			}
			if err := changeIssues(ctx, tx, org, list, "epic = NULL"); err != nil {
				return err
			}
			for _, i := range list {
				if _, err := (write{part: api.PartEpic, old: id, oldName: name}).in(ctx, tx, org, i, ""); err != nil {
					return err
				}
			}
		}
		if _, err := (write{part: api.PartDeleted}).in(ctx, tx, org, id, ""); err != nil {
			return err
		}
		return changeIssues(ctx, tx, org, []string{id}, "deleted = now(), deleted_by = (SELECT name FROM persons WHERE id = $4)", w.Person)
	})
	return err
}

func (s *Service) RestoreIssue(ctx context.Context, w Who, org, id string) error {
	_, err := s.enter(ctx, w, org, true, func(tx pgx.Tx, _ api.Role) error {
		var x int
		if err := tx.QueryRow(ctx, "SELECT 1 FROM issues WHERE org = $1 AND id = $2 AND deleted IS NOT NULL AND NOT gone", org, id).Scan(&x); err != nil {
			return missing(err, errNotFound)
		}
		if err := changeIssues(ctx, tx, org, []string{id}, "deleted = NULL, deleted_by = ''"); err != nil {
			return err
		}
		if _, err := (write{part: api.PartRestored}).in(ctx, tx, org, id, ""); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "SELECT tell_again($1, $2)", org, id)
		return err
	})
	return err
}

// WipeIssue removes an issue in the trash for good.
func (s *Service) WipeIssue(ctx context.Context, w Who, org, id string) error {
	_, err := s.enter(ctx, w, org, true, func(tx pgx.Tx, role api.Role) error {
		if role == api.Member {
			return errForbidden
		}
		var key string
		if err := tx.QueryRow(ctx, "SELECT b.key || '-' || i.number FROM issues i JOIN boards b ON b.org = i.org AND b.id = i.board WHERE i.org = $1 AND i.id = $2 AND i.deleted IS NOT NULL AND NOT i.gone", org, id).Scan(&key); err != nil {
			return missing(err, errNotFound)
		}
		if _, err := tx.Exec(ctx, "SELECT wipe_issues($1, ARRAY[$2])", org, id); err != nil {
			return err
		}
		return note(ctx, tx, w, org, entry{Event: issueForever, Subject: key})
	})
	return err
}

// BoardTrash returns the issues that can be restored, the newest first.
func (s *Service) BoardTrash(ctx context.Context, w Who, org string) (out []api.IssueTrashed, err error) {
	_, err = s.enter(ctx, w, org, false, func(tx pgx.Tx, _ api.Role) error {
		rows, err := tx.Query(ctx, "SELECT id, board, number, title, deleted, deleted_by FROM issues WHERE org = $1 AND deleted IS NOT NULL AND NOT gone ORDER BY deleted DESC, id LIMIT $2", org, maxTrashed)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, pgx.RowToStructByPos[api.IssueTrashed])
		return err
	})
	return out, err
}

const eventColumns = "SELECT number, time, name, agent, part, was_name, became_name, revision, title, "

// IssueEvents returns the ones below before, or the newest if it is 0.
func (s *Service) IssueEvents(ctx context.Context, w Who, org, id string, before int64) (out []api.IssueEvent, err error) {
	_, err = s.enter(ctx, w, org, false, func(tx pgx.Tx, _ api.Role) error {
		var x int
		if err := tx.QueryRow(ctx, "SELECT 1 FROM issues WHERE org = $1 AND id = $2 AND NOT gone", org, id).Scan(&x); err != nil {
			return missing(err, errNotFound)
		}
		rows, err := tx.Query(ctx, eventColumns+"'' FROM issue_events WHERE org = $1 AND issue = $2 AND ($3 = 0 OR number < $3) ORDER BY number DESC LIMIT $4", org, id, before, issueEvents)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, pgx.RowToStructByPos[api.IssueEvent])
		return err
	})
	return out, err
}

func (s *Service) IssueEvent(ctx context.Context, w Who, org, id string, number int64) (out api.IssueEvent, err error) {
	_, err = s.enter(ctx, w, org, false, func(tx pgx.Tx, _ api.Role) error {
		rows, err := tx.Query(ctx, eventColumns+"body FROM issue_events WHERE org = $1 AND issue = $2 AND number = $3", org, id, number)
		if err != nil {
			return err
		}
		out, err = pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[api.IssueEvent])
		return missing(err, errNotFound)
	})
	return out, err
}
