package orgs

import (
	"context"

	"github.com/jackc/pgx/v5"

	"foxterm/protocol/api"
)

var (
	errComment     = fail(api.CodeInvalid, "A comment can have at most %d KB of text.", api.MaxComment>>10)
	errCommentMany = fail(api.CodeConflict, "An issue can have at most %d comments.", api.MaxComments)
	errCommentMine = fail(api.CodeForbidden, "Only who has written a comment can change it.")
	errImage       = fail(api.CodeInvalid, "This image does not work. Use a smaller PNG or JPEG.")
	errImageMany   = fail(api.CodeConflict, "An issue can have at most %d images.", api.MaxIssueImages)
)

// AddComment adds a comment. One whose ID is there already is this one, sent again.
func (s *Service) AddComment(ctx context.Context, w Who, org, issue string, r api.NewComment) error {
	body, ok := api.CommentBody(r.Body)
	if !ok {
		return errComment
	}
	if !api.BoardID(r.ID) || r.Agent != "" && !api.WikiAgent(r.Agent) {
		return errNoSense
	}
	_, err := s.enter(ctx, w, org, true, func(tx pgx.Tx, _ api.Role) error {
		if _, err := issueNow(ctx, tx, org, issue); err != nil {
			return err
		}
		var known bool
		var n int
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM issue_comments WHERE org = $1 AND id = $3), (SELECT count(*) FROM issue_comments WHERE org = $1 AND issue = $2)", org, issue, r.ID).Scan(&known, &n); err != nil {
			return err
		}
		if known {
			return nil
		} else if n >= api.MaxComments {
			return errCommentMany
		}
		if _, err := tx.Exec(ctx, "SELECT write_comment($1, $2, $3, $4, $5)", org, issue, r.ID, r.Agent, body); err != nil {
			return err
		}
		if err := useImages(ctx, tx, org, issue, r.ID, body); err != nil {
			return err
		}
		return s.roomInBoards(ctx, tx, org)
	})
	return err
}

// commentNow returns who has written a comment of an issue that is not in the trash.
func commentNow(ctx context.Context, tx pgx.Tx, org, issue, id string) (person string, err error) {
	err = tx.QueryRow(ctx, `SELECT c.person FROM issue_comments c JOIN issues i ON i.org = c.org AND i.id = c.issue WHERE c.org = $1 AND c.issue = $2 AND c.id = $3 AND NOT c.gone AND i.deleted IS NULL`, org, issue, id).Scan(&person)
	return person, missing(err, errNotFound)
}

// SaveComment changes a comment of who asks. Not even an Owner can change what another one says.
func (s *Service) SaveComment(ctx context.Context, w Who, org, issue, id string, r api.SaveComment) error {
	body, ok := api.CommentBody(r.Body)
	if !ok {
		return errComment
	}
	_, err := s.enter(ctx, w, org, true, func(tx pgx.Tx, _ api.Role) error {
		if person, err := commentNow(ctx, tx, org, issue, id); err != nil {
			return err
		} else if person != w.Person {
			return errCommentMine
		}
		if _, err := tx.Exec(ctx, "SELECT edit_comment($1, $2, $3, $4)", org, id, body, api.ImagesIn(body)); err != nil {
			return err
		}
		if err := useImages(ctx, tx, org, issue, id, body); err != nil {
			return err
		}
		return s.roomInBoards(ctx, tx, org)
	})
	return err
}

// DeleteComment removes what a comment says, for good.
func (s *Service) DeleteComment(ctx context.Context, w Who, org, issue, id string) error {
	_, err := s.enter(ctx, w, org, true, func(tx pgx.Tx, role api.Role) error {
		person, err := commentNow(ctx, tx, org, issue, id)
		if err != nil {
			return err
		}
		if person != w.Person && role == api.Member {
			return errForbidden
		}
		if _, err := tx.Exec(ctx, "SELECT wipe_comment($1, $2)", org, id); err != nil {
			return err
		}
		if person == w.Person {
			return nil
		}
		return noteIssue(ctx, tx, w, org, issue, commentDelete)
	})
	return err
}

// noteIssue writes into the log what was done with something of an issue.
func noteIssue(ctx context.Context, tx pgx.Tx, w Who, org, issue, event string) error {
	var key string
	if err := tx.QueryRow(ctx, "SELECT b.key || '-' || i.number FROM issues i JOIN boards b ON b.org = i.org AND b.id = i.board WHERE i.org = $1 AND i.id = $2", org, issue).Scan(&key); err != nil {
		return missing(err, errNotFound)
	}
	return note(ctx, tx, w, org, entry{Event: event, Subject: key})
}

// AddImage takes an image for a text that comes next. What it is comes from what is in it.
func (s *Service) AddImage(ctx context.Context, w Who, org, board string, r api.NewImage) error {
	name, ok := api.WikiTitle(r.Name)
	if !ok || !api.BoardID(r.ID) {
		return errNoSense
	}
	kind, width, height, ok := api.CheckImage(r.Data)
	if !ok {
		return errImage
	}
	_, err := s.enter(ctx, w, org, true, func(tx pgx.Tx, _ api.Role) error {
		if err := boardThere(ctx, tx, org, board); err != nil {
			return err
		}
		var known bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM issue_images WHERE org = $1 AND id = $2)", org, r.ID).Scan(&known); err != nil || known {
			return err
		}
		if _, err := tx.Exec(ctx, "SELECT add_image($1, $2, $3, $4, $5, $6, $7, $8)", org, board, r.ID, name, kind, width, height, r.Data); err != nil {
			return err
		}
		return s.roomInBoards(ctx, tx, org)
	})
	return err
}

// useImages gives the images in a text to the issue or comment that has it.
func useImages(ctx context.Context, tx pgx.Tx, org, issue, comment, body string) error {
	list := api.ImagesIn(body)
	if len(list) == 0 {
		return nil
	}
	var n int
	if err := tx.QueryRow(ctx, "SELECT use_images($1, $2, $3, $4)", org, issue, comment, list).Scan(&n); err != nil {
		return err
	}
	if n > api.MaxIssueImages {
		return errImageMany
	}
	return nil
}

func (s *Service) Image(ctx context.Context, w Who, org, id string) (out api.ImageData, err error) {
	_, err = s.enter(ctx, w, org, false, func(tx pgx.Tx, _ api.Role) error {
		return missing(tx.QueryRow(ctx, `SELECT m.type, m.data FROM issue_images m JOIN issues i ON i.org = m.org AND i.id = m.issue WHERE m.org = $1 AND m.id = $2 AND NOT m.gone AND i.deleted IS NULL`, org, id).Scan(&out.Type, &out.Data), errNotFound)
	})
	return out, err
}

// WipeImage removes what an image shows, for one with a password in it.
func (s *Service) WipeImage(ctx context.Context, w Who, org, id string) error {
	_, err := s.enter(ctx, w, org, true, func(tx pgx.Tx, role api.Role) error {
		if role == api.Member {
			return errForbidden
		}
		var issue string
		if err := tx.QueryRow(ctx, "SELECT issue FROM issue_images WHERE org = $1 AND id = $2 AND issue IS NOT NULL AND NOT gone", org, id).Scan(&issue); err != nil {
			return missing(err, errNotFound)
		}
		if _, err := tx.Exec(ctx, "SELECT wipe_image($1, $2)", org, id); err != nil {
			return err
		}
		return noteIssue(ctx, tx, w, org, issue, imageDelete)
	})
	return err
}
