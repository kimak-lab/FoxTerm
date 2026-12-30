package orgs

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"

	"foxterm/protocol/api"
	"foxterm/protocol/proof"
	"foxterm/server/internal/store"
)

// This is the directory of a company, as people see it: an Owner turns it on, and whoever it knows joins. directed.go has what
// the directory itself does.

// DirectoryPath is where the directory of an organization calls, followed by the ID of the organization.
const DirectoryPath = "/scim/v2/"

const maxApart = 100

// Directory says whether the directory is on, and who it does not manage although it knows their address.
func (s *Service) Directory(ctx context.Context, w Who, org string) (d api.Directory, err error) {
	_, err = s.enter(ctx, w, org, false, func(tx pgx.Tx, role api.Role) error {
		if role != api.Owner {
			return errForbidden
		}
		d, err = s.directory(ctx, tx, org)
		return err
	})
	return d, err
}

func (s *Service) directory(ctx context.Context, tx pgx.Tx, org string) (d api.Directory, err error) {
	err = tx.QueryRow(ctx, `SELECT d.token IS NULL, coalesce(p.name, ''), d.since, coalesce(d.called, '0001-01-01 00:00:00+00'),
		(SELECT count(*) FILTER (WHERE active) FROM directory_users WHERE org = d.org), (SELECT count(member) FROM directory_users WHERE org = d.org), (SELECT count(*) FROM directory_groups WHERE org = d.org)
		FROM directories d LEFT JOIN members m ON m.org = d.org AND m.person = d.maker AND m.role = 'owner' LEFT JOIN persons p ON p.id = m.person WHERE d.org = $1`, org).
		Scan(&d.NoToken, &d.Maker, &d.Since, &d.Called, &d.Users, &d.Joined, &d.Groups)
	if err != nil {
		return api.Directory{}, missing(err, nil)
	}
	d.On, d.URL, d.Called = true, s.url+DirectoryPath+org, d.Called.UTC()
	rows, err := tx.Query(ctx, `SELECT m.id, p.name, p.email, NOT u.active FROM directory_users u JOIN members m ON m.org = u.org JOIN persons p ON p.id = m.person AND folded(p.email) = u.address
		WHERE u.org = $1 AND u.member IS NULL AND NOT EXISTS (SELECT FROM directory_users x WHERE x.org = u.org AND x.member = m.id) ORDER BY u.active, lower(p.name), m.id LIMIT $2`, org, maxApart)
	if err != nil {
		return d, err
	}
	d.Apart, err = pgx.CollectRows(rows, pgx.RowToStructByPos[api.Apart])
	return d, err
}

// TurnOnDirectory returns the only copy of the token that there is.
func (s *Service) TurnOnDirectory(ctx context.Context, w Who, org string) (api.Directory, error) {
	return s.token(ctx, w, org, directoryOn, func(tx pgx.Tx, hash string) error {
		_, err := tx.Exec(ctx, "INSERT INTO directories (org, token, maker) VALUES ($1, $2, $3)", org, hash, w.Person)
		if store.Is(err, store.Duplicate) {
			return fail(api.CodeConflict, "The directory is turned on already.")
		}
		return err
	})
}

// NewDirectoryToken ends the old one at once.
func (s *Service) NewDirectoryToken(ctx context.Context, w Who, org string) (api.Directory, error) {
	return s.token(ctx, w, org, directoryToken, func(tx pgx.Tx, hash string) error {
		tag, err := tx.Exec(ctx, "UPDATE directories SET token = $2, maker = $3 WHERE org = $1", org, hash, w.Person)
		if err == nil && tag.RowsAffected() == 0 {
			return errDirectoryOff
		}
		return err
	})
}

var errDirectoryOff = fail(api.CodeConflict, "The directory is not turned on.")

func (s *Service) token(ctx context.Context, w Who, org, event string, save func(tx pgx.Tx, hash string) error) (d api.Directory, err error) {
	token := rand.Text() + rand.Text()
	_, err = s.enter(ctx, w, org, true, func(tx pgx.Tx, role api.Role) error {
		if role != api.Owner {
			return errForbidden
		}
		// Somebody who was removed after the backup can be an Owner again until the others have looked, and would keep the token.
		if err := looked(ctx, tx, org); err != nil {
			return err
		}
		if err := save(tx, proof.Hash(token)); err != nil {
			return err
		}
		if err := note(ctx, tx, w, org, entry{Event: event}); err != nil {
			return err
		}
		d, err = s.directory(ctx, tx, org)
		return err
	})
	if err != nil {
		return api.Directory{}, err
	}
	d.Token = token
	return d, nil
}

// looked says whether the members were looked at since a restore.
func looked(ctx context.Context, tx pgx.Tx, org string) error {
	var waits bool
	if err := tx.QueryRow(ctx, "SELECT review OR confirm FROM organizations WHERE id = $1", org).Scan(&waits); err != nil {
		return missing(err, errNotFound)
	}
	if waits {
		return fail(api.CodeReview, "The server was restored from a backup. An Owner has to look at the members, and whoever runs the server has to confirm the Owners, before the directory gets a token.")
	}
	return nil
}

// TurnOffDirectory leaves members and groups as they are. From then on, FoxTerm manages them.
func (s *Service) TurnOffDirectory(ctx context.Context, w Who, org string) error {
	_, err := s.enter(ctx, w, org, true, func(tx pgx.Tx, role api.Role) error {
		if role != api.Owner {
			return errForbidden
		}
		tag, err := tx.Exec(ctx, "DELETE FROM directories WHERE org = $1", org)
		if err != nil {
			return err
		} else if tag.RowsAffected() == 0 {
			return errDirectoryOff
		}
		return note(ctx, tx, w, org, entry{Event: directoryOff})
	})
	return err
}

// arrive lets who has just signed in into the organizations that have invited their address, or whose directory knows it,
// or lets them wait there. Invitations come first, because they can give another role than Member.
//
// It only happens while somebody signs in, because only then the provider has just said whose the address is. A person who is
// signed in for long can have an address that belongs to somebody else by now.
func (s *Service) arrive(ctx context.Context, w Who) error {
	if err := s.invited(ctx, w); err != nil {
		return err
	}
	var list []string
	if err := s.store.In(ctx, store.Scope{Person: w.Person}, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, "SELECT promises()")
		if err != nil {
			return err
		}
		list, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	}); err != nil {
		return err
	}
	for _, org := range slices.Sorted(slices.Values(list)) {
		err := s.store.In(ctx, store.Scope{Person: w.Person, Org: org}, func(tx pgx.Tx) error {
			var verified, in, may bool
			if err := tx.QueryRow(ctx, "SELECT verified, me_in($2) IS NOT NULL, promised($2) FROM persons WHERE id = $1", w.Person, org).Scan(&verified, &in, &may); err != nil {
				return err
			}
			switch {
			case !verified && in:
				return nil // an Owner sees that they are apart
			case !verified:
				_, err := tx.Exec(ctx, "SELECT wait_for_directory($1, $2)", org, rand.Text())
				return err
			case !in && !may:
				return nil
			case !in:
				if err := join(ctx, tx, w, org, w.Person, api.Member); err != nil {
					return err
				}
			}
			ok, err := connect(ctx, tx, w, org, link{person: w.Person, again: in, joined: !in})
			if err == nil && !ok && !in {
				return errNotFound // the directory has changed its mind just now, so they must not stay
			}
			return err
		})
		// Whatever the organization does not allow is no reason not to sign in.
		if _, refused := errors.AsType[*api.Error](err); err != nil && !refused && !store.Is(err, store.Denied) {
			return err
		}
	}
	return nil
}

// link says who may be the same: a user of the directory and a person, of which one can be empty.
type link struct {
	user, person string
	// again is also for somebody who was removed since the directory has sent them, and is back.
	again bool
	// joined is for a member who is new in this transaction. They have no certificate yet, and there is an entry in the log.
	joined bool
	// leaves is for a member who goes, for whom an address that was confirmed long ago is enough.
	leaves bool
}

// connect finds out who a user of the directory is, and gives them their groups. The database decides whether it is the same
// person, see connect_directory in migrations/005.sql.
func connect(ctx context.Context, tx pgx.Tx, w Who, org string, l link) (bool, error) {
	var member, person string
	var added int64
	err := tx.QueryRow(ctx, "SELECT connected, who, added FROM connect_directory($1, nullif($2, ''), nullif($3, ''), $4, $5)", org, l.user, l.person, l.again, l.leaves).Scan(&member, &person, &added)
	if err != nil {
		return false, missing(err, nil)
	}
	if l.joined || l.leaves {
		return true, nil
	}
	if added > 0 {
		if err := fewGroups(ctx, tx, org, []string{member}); err != nil {
			return false, err
		}
		if err := regroup(ctx, tx, org, []string{member}); err != nil {
			return false, err
		}
	}
	var name string
	if err := tx.QueryRow(ctx, "SELECT name FROM persons WHERE id = $1", person).Scan(&name); err != nil {
		return false, err
	}
	return true, note(ctx, tx, w, org, entry{Event: directoryConnect, Subject: name, People: []string{person}})
}

// arrived are the ones that wait for an Admin, because nobody has verified that the address is theirs.
func (s *Service) arrived(ctx context.Context, tx pgx.Tx, org string) ([]api.Invitation, error) {
	rows, err := tx.Query(ctx, "SELECT u.waits, u.org, u.address, p.name, p.email FROM directory_users u JOIN persons p ON p.id = u.waiting WHERE u.org = $1 ORDER BY u.created, u.id", org)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (api.Invitation, error) {
		i := api.Invitation{Role: api.Member, Directory: true, Waiting: &api.Waiting{Provider: s.provider}}
		return i, r.Scan(&i.ID, &i.Org, &i.Email, &i.Waiting.Name, &i.Waiting.Email)
	})
}

// admit lets in who waits. waits is the ID of that, and role the one of who decides.
func admit(ctx context.Context, tx pgx.Tx, w Who, org, waits string, role api.Role) error {
	var user, address, person string
	var is *api.Role
	err := tx.QueryRow(ctx, `SELECT u.id, u.address, u.waiting, m.role FROM directory_users u LEFT JOIN members m ON m.org = u.org AND m.person = u.waiting
		WHERE u.org = $1 AND u.waits = $2 AND u.waiting IS NOT NULL`, org, waits).Scan(&user, &address, &person, &is)
	if err != nil {
		return missing(err, errNotFound)
	}
	if err := note(ctx, tx, w, org, entry{Event: invitationAccept, Subject: address, Role: string(api.Member), People: []string{person}}); err != nil {
		return err
	}
	if is == nil {
		if err := join(ctx, tx, w, org, person, api.Member); err != nil {
			return err
		}
	} else if !manages(role, *is) { // they have joined with an invitation meanwhile
		return errForbidden
	}
	ok, err := connect(ctx, tx, w, org, link{user: user, person: person, again: true, joined: is == nil})
	if err == nil && !ok {
		return errNotFound
	}
	return err
}

// refuse does not let in who waits. Another person with that address still can.
func refuse(ctx context.Context, tx pgx.Tx, w Who, org, waits string) error {
	var address string
	if err := tx.QueryRow(ctx, "UPDATE directory_users SET refused = array_append(refused, waiting), waiting = NULL WHERE org = $1 AND waits = $2 AND waiting IS NOT NULL RETURNING address", org, waits).Scan(&address); err != nil {
		return missing(err, errNotFound)
	}
	return note(ctx, tx, w, org, entry{Event: invitationRefuse, Subject: address, Role: string(api.Member)})
}
