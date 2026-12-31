package orgs

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"foxterm/protocol/api"
	"foxterm/server/internal/store"
)

const (
	// wikiAnswer is how many bytes of pages one answer has, with one more page at most. An app reads no answer above 4 MB, and
	// JSON can make a page six times as large.
	wikiAnswer    = 2 << 20
	wikiRows      = 500
	wikiRevisions = 100
	maxTrashed    = 1000
)

var (
	errWikiTitle  = fail(api.CodeInvalid, "A page needs a title with at most %d characters.", api.MaxWikiTitle)
	errWikiBody   = fail(api.CodeInvalid, "A page can only have text, and at most %d KB of it.", api.MaxWikiBody>>10)
	errWikiParent = fail(api.CodeConflict, "The page above this one is not there anymore. Choose another place.")
	errWikiInside = fail(api.CodeConflict, "A page cannot be below itself.")
	errWikiDepth  = fail(api.CodeConflict, "Pages can only be %d levels deep.", api.MaxWikiDepth)
	errWikiStale  = fail(api.CodeStale, "Somebody else has changed this page since.")
	errWikiFull   = fail(api.CodeConflict, "The wiki of this organization is full. An Owner or Admin can delete pages in the trash for good, or whoever runs the server can allow more.")
	errWikiPages  = fail(api.CodeConflict, "A wiki can have at most %d pages.", api.MaxWikiPages)
	errWikiNow    = fail(api.CodeConflict, "This is what the page says now. Save it without that first.")
	errWikiAgents = fail(api.CodeForbidden, "This organization does not let agents use its wiki.")
	errNoSense    = fail(api.CodeInvalid, "The request makes no sense.")
)

// Wiki returns the pages that have changed since after.
func (s *Service) Wiki(ctx context.Context, w Who, org string, after int64) (out api.WikiChanges, err error) {
	out.Pages = []api.WikiPage{}
	_, err = s.enter(ctx, w, org, false, func(tx pgx.Tx, _ api.Role) error {
		// The number of a change is given out with the row of the organization locked, so nobody sees a higher one before a lower one.
		if err := tx.QueryRow(ctx, "SELECT wiki_tag FROM organizations WHERE id = $1", org).Scan(&out.Tag); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT id, coalesce(parent, ''), place, title, body, revision, change, edited, editor, agent, deleted IS NOT NULL
			FROM wiki_pages WHERE org = $1 AND change > $2 ORDER BY change LIMIT $3`, org, after, wikiRows)
		if err != nil {
			return err
		}
		defer rows.Close()
		size, n := 0, 0
		for rows.Next() {
			p, err := pgx.RowToStructByPos[api.WikiPage](rows)
			if err != nil {
				return err
			}
			if p.Deleted {
				p = api.WikiPage{ID: p.ID, Change: p.Change, Deleted: true}
			}
			body, err := json.Marshal(p)
			if err != nil {
				return err
			}
			out.Pages = append(out.Pages, p)
			n++
			if size += len(body); size > wikiAnswer {
				out.More = true
				return nil
			}
		}
		out.More = n == wikiRows
		return rows.Err()
	})
	return out, err
}

// changeWiki gives out n numbers for changes, and returns the first one. The organization has to be locked, see enter.
func changeWiki(ctx context.Context, tx pgx.Tx, org string, n int) (first int64, err error) {
	err = tx.QueryRow(ctx, "UPDATE organizations SET wiki = wiki + $2 WHERE id = $1 RETURNING wiki - $2 + 1", org, n).Scan(&first)
	return first, err
}

// writeWiki makes the next revision of a page from what it is now, if there is room for it.
func (s *Service) writeWiki(ctx context.Context, tx pgx.Tx, org, id, agent string) (revision int64, err error) {
	if err := tx.QueryRow(ctx, "SELECT write_wiki($1, $2, $3)", org, id, agent).Scan(&revision); err != nil {
		return 0, err
	}
	var size int64
	if err := tx.QueryRow(ctx, "SELECT wiki_size FROM organizations WHERE id = $1", org).Scan(&size); err != nil {
		return 0, err
	}
	if s.wikiSize > 0 && size > s.wikiSize {
		return 0, errWikiFull
	}
	return revision, nil
}

// AddWikiPages adds all of them, or nothing. The ones that are there already do not count.
func (s *Service) AddWikiPages(ctx context.Context, w Who, org string, r api.NewWikiPages) (out api.WikiAdded, err error) {
	if len(r.Pages) == 0 || len(r.Pages) > api.MaxWikiBatch {
		return out, errNoSense
	}
	pages := slices.Clone(r.Pages)
	for i := range pages {
		p := &pages[i]
		var ok bool
		if !api.WikiID(p.ID) || p.Parent != "" && !api.WikiID(p.Parent) {
			return out, errNoSense
		}
		if p.Agent != "" && !api.WikiAgent(p.Agent) {
			return out, errNoSense
		}
		if p.Title, ok = api.WikiTitle(p.Title); !ok {
			return out, errWikiTitle
		}
		if p.Body, ok = api.WikiBody(p.Body); !ok {
			return out, errWikiBody
		}
	}
	_, err = s.enter(ctx, w, org, true, func(tx pgx.Tx, _ api.Role) error {
		out.Added = 0
		if slices.ContainsFunc(pages, func(p api.NewWikiPage) bool { return p.Agent != "" }) {
			if err := agentsMayWrite(ctx, tx, org); err != nil {
				return err
			}
		}
		var there int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM wiki_pages WHERE org = $1 AND NOT gone", org).Scan(&there); err != nil {
			return err
		}
		for _, p := range pages {
			var known bool
			if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM wiki_pages WHERE org = $1 AND id = $2)", org, p.ID).Scan(&known); err != nil {
				return err
			}
			if known {
				continue
			}
			if there++; there > api.MaxWikiPages {
				return errWikiPages
			}
			above, err := wikiAbove(ctx, tx, org, p.Parent)
			if err != nil {
				return err
			} else if len(above) >= api.MaxWikiDepth {
				return errWikiDepth
			}
			change, err := changeWiki(ctx, tx, org, 1)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO wiki_pages (org, id, parent, place, title, body, change) VALUES ($1, $2, nullif($3, ''),
				(SELECT coalesce(max(place), 0) + 1 FROM wiki_pages WHERE org = $1 AND parent IS NOT DISTINCT FROM nullif($3, '')), $4, $5, $6)`, org, p.ID, p.Parent, p.Title, p.Body, change); err != nil {
				return err
			}
			if _, err := s.writeWiki(ctx, tx, org, p.ID, p.Agent); err != nil {
				return err
			}
			out.Added++
		}
		return nil
	})
	return out, err
}

// agentsMayWrite is for an app that has not heard of the policy yet. Those that have do not even let an agent ask.
func agentsMayWrite(ctx context.Context, tx pgx.Tx, org string) error {
	p, err := policy(ctx, tx, org)
	if err == nil && p.NoWikiAgents {
		err = errWikiAgents
	}
	return err
}

// wikiAbove returns the page and all above it, the nearest first, or nothing for the top. All of them have to be there.
func wikiAbove(ctx context.Context, tx pgx.Tx, org, id string) ([]string, error) {
	if id == "" {
		return nil, nil
	}
	rows, err := tx.Query(ctx, `WITH RECURSIVE x (id, parent, n) AS (SELECT id, parent, 1 FROM wiki_pages WHERE org = $1 AND id = $2 AND deleted IS NULL
		UNION ALL SELECT p.id, p.parent, n + 1 FROM x JOIN wiki_pages p ON p.org = $1 AND p.id = x.parent WHERE n <= $3) SELECT id FROM x ORDER BY n`, org, id, api.MaxWikiDepth)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err == nil && len(list) == 0 {
		err = errWikiParent
	}
	return list, err
}

// wikiHeight is how many levels a page has, with itself. The pages below it that are in the trash count only for one that is
// there too: they were deleted with it.
func wikiHeight(ctx context.Context, tx pgx.Tx, org, id string) (n int, err error) {
	err = tx.QueryRow(ctx, `WITH RECURSIVE x (id, n) AS (SELECT id, 1 FROM wiki_pages WHERE org = $1 AND id = $2
		UNION ALL SELECT p.id, n + 1 FROM x JOIN wiki_pages p ON p.org = $1 AND p.parent = x.id AND (p.deleted IS NULL OR p.deleted_with = $2) WHERE n <= $3) SELECT max(n) FROM x`, org, id, api.MaxWikiDepth).Scan(&n)
	return n, err
}

// SaveWikiPage makes a new revision, unless nothing is different.
func (s *Service) SaveWikiPage(ctx context.Context, w Who, org, id string, r api.SaveWikiPage) (out api.WikiSaved, err error) {
	title, ok := api.WikiTitle(r.Title)
	if !ok {
		return out, errWikiTitle
	}
	body, ok := api.WikiBody(r.Body)
	if !ok {
		return out, errWikiBody
	}
	if r.Agent != "" && !api.WikiAgent(r.Agent) {
		return out, errNoSense
	}
	_, err = s.enter(ctx, w, org, true, func(tx pgx.Tx, _ api.Role) error {
		if r.Agent != "" {
			if err := agentsMayWrite(ctx, tx, org); err != nil {
				return err
			}
		}
		var tag string
		var same bool
		err := tx.QueryRow(ctx, "SELECT (SELECT wiki_tag FROM organizations WHERE id = $1), revision, title = $3 AND body = $4 FROM wiki_pages WHERE org = $1 AND id = $2 AND deleted IS NULL", org, id, title, body).Scan(&tag, &out.Revision, &same)
		if err != nil {
			return missing(err, errNotFound)
		}
		// Also if it was this request that has saved it, whose answer got lost.
		if same {
			return nil
		}
		if out.Revision != r.Base || tag != r.Tag {
			return errWikiStale
		}
		change, err := changeWiki(ctx, tx, org, 1)
		if err != nil {
			return err
		}
		if err := one(tx.Exec(ctx, "UPDATE wiki_pages SET title = $3, body = $4, change = $5 WHERE org = $1 AND id = $2", org, id, title, body, change)); err != nil {
			return err
		}
		out.Revision, err = s.writeWiki(ctx, tx, org, id, r.Agent)
		return err
	})
	return out, err
}

// MoveWikiPage also moves everything below the page.
func (s *Service) MoveWikiPage(ctx context.Context, w Who, org, id string, r api.MoveWikiPage) error {
	_, err := s.enter(ctx, w, org, true, func(tx pgx.Tx, _ api.Role) error {
		var there bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM wiki_pages WHERE org = $1 AND id = $2 AND deleted IS NULL)", org, id).Scan(&there); err != nil {
			return err
		} else if !there {
			return errNotFound
		}
		above, err := wikiAbove(ctx, tx, org, r.Parent)
		if err != nil {
			return err
		}
		if slices.Contains(above, id) {
			return errWikiInside
		}
		height, err := wikiHeight(ctx, tx, org, id)
		if err != nil {
			return err
		}
		if len(above)+height > api.MaxWikiDepth {
			return errWikiDepth
		}
		return placeWiki(ctx, tx, org, id, r.Parent, r.Before)
	})
	return err
}

// placeWiki puts a page before another one, or behind all others. Only if there is no room left between two of them do the
// others get new places too.
func placeWiki(ctx context.Context, tx pgx.Tx, org, id, parent, before string) error {
	type sibling struct {
		ID    string
		Place float64
	}
	rows, err := tx.Query(ctx, "SELECT id, place FROM wiki_pages WHERE org = $1 AND parent IS NOT DISTINCT FROM nullif($2, '') AND id <> $3 AND deleted IS NULL ORDER BY place, id", org, parent, id)
	if err != nil {
		return err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[sibling])
	if err != nil {
		return err
	}
	at := len(list)
	if before != "" {
		if at = slices.IndexFunc(list, func(x sibling) bool { return x.ID == before }); at < 0 {
			return errWikiParent
		}
	}
	low, high := 0.0, 0.0
	switch {
	case len(list) == 0:
		high = 2
	case at == 0:
		low, high = list[0].Place-2, list[0].Place
	case at == len(list):
		low, high = list[at-1].Place, list[at-1].Place+2
	default:
		low, high = list[at-1].Place, list[at].Place
	}
	place := (low + high) / 2
	if place <= low || place >= high {
		first, err := changeWiki(ctx, tx, org, len(list))
		if err != nil {
			return err
		}
		for i, x := range list {
			n := i + 1
			if i >= at {
				n++
			}
			if _, err := tx.Exec(ctx, "UPDATE wiki_pages SET place = $3, change = $4 WHERE org = $1 AND id = $2", org, x.ID, float64(n), first+int64(i)); err != nil {
				return err
			}
		}
		place = float64(at + 1)
	}
	change, err := changeWiki(ctx, tx, org, 1)
	if err != nil {
		return err
	}
	return one(tx.Exec(ctx, "UPDATE wiki_pages SET parent = nullif($3, ''), place = $4, change = $5 WHERE org = $1 AND id = $2", org, id, parent, place, change))
}

// DeleteWikiPage puts a page into the trash, with everything below it.
func (s *Service) DeleteWikiPage(ctx context.Context, w Who, org, id string) error {
	_, err := s.enter(ctx, w, org, true, func(tx pgx.Tx, _ api.Role) error {
		rows, err := tx.Query(ctx, `WITH RECURSIVE x (id) AS (SELECT id FROM wiki_pages WHERE org = $1 AND id = $2 AND deleted IS NULL
			UNION SELECT p.id FROM x JOIN wiki_pages p ON p.org = $1 AND p.parent = x.id AND p.deleted IS NULL) SELECT id FROM x`, org, id)
		if err != nil {
			return err
		}
		list, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		} else if len(list) == 0 {
			return errNotFound
		}
		return trashWiki(ctx, tx, w, org, id, list, true)
	})
	return err
}

// trashWiki puts pages into the trash because of one of them, or takes them out of it.
func trashWiki(ctx context.Context, tx pgx.Tx, w Who, org, because string, list []string, in bool) error {
	first, err := changeWiki(ctx, tx, org, len(list))
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE wiki_pages p SET change = $4 + x.n - 1, deleted = CASE WHEN $5 THEN now() END, deleted_with = CASE WHEN $5 THEN $3 END,
		deleted_by = CASE WHEN $5 THEN (SELECT name FROM persons WHERE id = $6) ELSE '' END FROM unnest($2::text[]) WITH ORDINALITY x (id, n) WHERE p.org = $1 AND p.id = x.id`, org, list, because, first, in, w.Person)
	return err
}

// RestoreWikiPage takes a page out of the trash, with what was deleted with it. If there is no place for it where it was, it comes
// to the top.
func (s *Service) RestoreWikiPage(ctx context.Context, w Who, org, id string) error {
	_, err := s.enter(ctx, w, org, true, func(tx pgx.Tx, _ api.Role) error {
		var parent string
		err := tx.QueryRow(ctx, "SELECT coalesce(parent, '') FROM wiki_pages WHERE org = $1 AND id = $2 AND deleted_with = $2 AND NOT gone", org, id).Scan(&parent)
		if err != nil {
			return missing(err, errNotFound)
		}
		height, err := wikiHeight(ctx, tx, org, id)
		if err != nil {
			return err
		}
		above, err := wikiAbove(ctx, tx, org, parent)
		if err != nil && err != errWikiParent {
			return err
		}
		rows, err := tx.Query(ctx, "SELECT id FROM wiki_pages WHERE org = $1 AND deleted_with = $2 AND NOT gone", org, id)
		if err != nil {
			return err
		}
		list, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		if err := trashWiki(ctx, tx, w, org, id, list, false); err != nil {
			return err
		}
		if parent != "" && (len(above) == 0 || len(above)+height > api.MaxWikiDepth) {
			return placeWiki(ctx, tx, org, id, "", "")
		}
		return nil
	})
	return err
}

// WipeWikiPage removes a page in the trash for good, with what was deleted with it.
func (s *Service) WipeWikiPage(ctx context.Context, w Who, org, id string) error {
	_, err := s.enter(ctx, w, org, true, func(tx pgx.Tx, role api.Role) error {
		if role == api.Member {
			return errForbidden
		}
		var title string
		if err := tx.QueryRow(ctx, "SELECT title FROM wiki_pages WHERE org = $1 AND id = $2 AND deleted_with = $2 AND NOT gone", org, id).Scan(&title); err != nil {
			return missing(err, errNotFound)
		}
		var n int
		if err := tx.QueryRow(ctx, "SELECT wipe_wiki($1, ARRAY(SELECT id FROM wiki_pages WHERE org = $1 AND deleted_with = $2))", org, id).Scan(&n); err != nil {
			return err
		}
		return note(ctx, tx, w, org, entry{Event: wikiForever, Subject: title, Result: fmt.Sprintf("%d pages", n)})
	})
	return err
}

// WikiTrash returns what can be restored, the newest first.
func (s *Service) WikiTrash(ctx context.Context, w Who, org string) (out []api.WikiTrashed, err error) {
	_, err = s.enter(ctx, w, org, false, func(tx pgx.Tx, _ api.Role) error {
		rows, err := tx.Query(ctx, `SELECT p.id, p.title, (SELECT count(*) FROM wiki_pages b WHERE b.org = p.org AND b.deleted_with = p.id AND NOT b.gone) - 1, p.deleted, p.deleted_by
			FROM wiki_pages p WHERE p.org = $1 AND p.deleted_with = p.id AND NOT p.gone ORDER BY p.deleted DESC, p.id LIMIT $2`, org, maxTrashed)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, pgx.RowToStructByPos[api.WikiTrashed])
		return err
	})
	return out, err
}

const revisionColumns = "number, time, editor, agent, title, "

// WikiRevisions returns the ones below before, or the newest if it is 0. Also of a page in the trash, so that somebody can see
// whether to restore it.
func (s *Service) WikiRevisions(ctx context.Context, w Who, org, id string, before int64) (out []api.WikiRevision, err error) {
	_, err = s.enter(ctx, w, org, false, func(tx pgx.Tx, _ api.Role) error {
		var there bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM wiki_pages WHERE org = $1 AND id = $2 AND NOT gone)", org, id).Scan(&there); err != nil {
			return err
		} else if !there {
			return errNotFound
		}
		rows, err := tx.Query(ctx, "SELECT "+revisionColumns+"'', gone FROM wiki_revisions WHERE org = $1 AND page = $2 AND ($3 = 0 OR number < $3) ORDER BY number DESC LIMIT $4", org, id, before, wikiRevisions)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, pgx.RowToStructByPos[api.WikiRevision])
		return err
	})
	return out, err
}

func (s *Service) WikiRevision(ctx context.Context, w Who, org, id string, number int64) (out api.WikiRevision, err error) {
	_, err = s.enter(ctx, w, org, false, func(tx pgx.Tx, _ api.Role) error {
		rows, err := tx.Query(ctx, "SELECT "+revisionColumns+"body, gone FROM wiki_revisions WHERE org = $1 AND page = $2 AND number = $3", org, id, number)
		if err != nil {
			return err
		}
		out, err = pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[api.WikiRevision])
		return missing(err, errNotFound)
	})
	return out, err
}

// WipeWikiRevision removes what an old revision said, for one with a password in it.
func (s *Service) WipeWikiRevision(ctx context.Context, w Who, org, id string, number int64) error {
	_, err := s.enter(ctx, w, org, true, func(tx pgx.Tx, role api.Role) error {
		if role == api.Member {
			return errForbidden
		}
		var title string
		var now, gone bool
		err := tx.QueryRow(ctx, "SELECT p.title, p.revision = r.number, r.gone FROM wiki_revisions r JOIN wiki_pages p ON p.org = r.org AND p.id = r.page WHERE r.org = $1 AND r.page = $2 AND r.number = $3", org, id, number).Scan(&title, &now, &gone)
		if err != nil {
			return missing(err, errNotFound)
		} else if now {
			return errWikiNow
		} else if gone {
			return nil
		}
		if _, err := tx.Exec(ctx, "SELECT wipe_wiki_revision($1, $2, $3)", org, id, number); err != nil {
			return err
		}
		return note(ctx, tx, w, org, entry{Event: wikiRevision, Subject: title, Result: fmt.Sprintf("revision %d", number)})
	})
	return err
}

// ToldWiki writes down what an app says that it has done with the wiki.
func (s *Service) ToldWiki(ctx context.Context, w Who, org string, e api.WikiEvent) error {
	if e.Event != api.WikiExport && e.Event != api.WikiImport || e.Pages < 0 || e.Pages > api.MaxWikiPages {
		return errNoSense
	}
	_, err := s.enter(ctx, w, org, true, func(tx pgx.Tx, _ api.Role) error {
		return note(ctx, tx, w, org, entry{Event: e.Event, Result: fmt.Sprintf("%d pages", e.Pages)})
	})
	return err
}

// EmptyWikiTrash removes what is in the trash of any organization for api.WikiTrashDays, until ctx ends.
func (s *Service) EmptyWikiTrash(ctx context.Context, failed func(error)) {
	t := time.NewTicker(forgetEvery)
	defer t.Stop()
	for {
		if err := s.emptyWikiTrash(ctx); err != nil && ctx.Err() == nil {
			failed(err)
		}
		select {
		case <-t.C:
		case <-ctx.Done():
			return
		}
	}
}

func (s *Service) emptyWikiTrash(ctx context.Context) error {
	for {
		var n int
		if err := s.store.In(ctx, store.Scope{}, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, "SELECT empty_wiki_trash()").Scan(&n)
		}); err != nil || n == 0 {
			return err
		}
	}
}
