package orgs

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"foxterm/protocol/api"
	"foxterm/protocol/proof"
	"foxterm/server/internal/login"
	"foxterm/server/internal/signer"
	"foxterm/server/internal/store"
)

// This is what the directory of a company can do. Package scim speaks its language. It only says who may be a member: it
// never makes anybody an Admin or Owner, never removes an Owner, and never touches a group that was made in FoxTerm.

const (
	// MaxDirectoryPage is how many people or groups are in one answer.
	MaxDirectoryPage = 100

	maxDirectoryUsers  = 10_000
	maxDirectoryGroups = 1_000
	// maxDirectoryLog is how much the directory can add to the log in a day, by letting people in. Taking access away always works.
	maxDirectoryLog = 50_000
	maxExternal     = 256
	// maxListed is how many members the groups in one answer have together, if it is not a single one. Then the page is shorter.
	maxListed = 20_000
)

// Directed is a directory that has shown the token of its organization.
type Directed struct{ org, hash string }

func (d Directed) Org() string { return d.org }

// DirectoryUser is somebody in the directory of a company.
type DirectoryUser struct {
	ID, UserName, External string
	// Email is empty if UserName is the address.
	Email                  string
	Display, Given, Family string
	Active                 bool
	Created, Changed       time.Time
}

func (u DirectoryUser) address() string {
	if u.Email != "" {
		return email(u.Email)
	}
	return email(u.UserName)
}

// DirectoryGroup is a group that the directory has made.
type DirectoryGroup struct {
	ID, Name, External string
	// Members are the names of the users by their IDs.
	Members          map[string]string
	Created, Changed time.Time
}

// DirectoryFind is what a directory looks for. By is empty for all, or one of the constants below.
type DirectoryFind struct {
	By, Value string
	// Skip and Limit are for pages.
	Skip, Limit int
	// Bare leaves out the members of groups.
	Bare bool
}

const (
	ByUserName = "userName"
	ByExternal = "externalId"
	ByDisplay  = "displayName"
)

var (
	errNoDirectory   = fail(api.CodeSignedOut, "The token is not the one of this organization.")
	errUserTaken     = fail(api.CodeConflict, "There is somebody with this userName or email address already.")
	errNameTaken     = fail(api.CodeConflict, "The organization has a group with this name already, from the directory or made in FoxTerm. Give one of them another name.")
	errDirectoryUser = fail(api.CodeInvalid, "There is no user with one of these IDs.")
	errDirectoryFull = fail(api.CodeLimit, "The directory has changed too much today. People can still be deactivated.")
)

// DirectoryTaken says whether the directory was refused because there is something with that name already.
func DirectoryTaken(err error) bool {
	return errors.Is(err, errUserTaken) || errors.Is(err, errNameTaken)
}

// ForDirectory checks the token of a directory. The answer is the same if there is no such organization.
func (s *Service) ForDirectory(ctx context.Context, org, token string) (Directed, error) {
	d := Directed{org: org, hash: proof.Hash(token)}
	err := s.store.In(ctx, store.Scope{Org: org, Directory: d.hash}, func(tx pgx.Tx) error {
		var hash *string
		if err := tx.QueryRow(ctx, "SELECT directory_token($1)", org).Scan(&hash); err != nil {
			return err
		}
		none := proof.Hash("") // compared too, so that the time does not say whether there is a directory
		if hash == nil {
			hash = &none
		}
		if subtle.ConstantTimeCompare([]byte(*hash), []byte(d.hash)) != 1 || *hash == none {
			return errNoDirectory
		}
		_, err := tx.Exec(ctx, "SELECT directory_called()")
		return err
	})
	if err != nil {
		return Directed{}, err
	}
	return d, nil
}

var theDirectory = Who{directory: true}

// directed runs fn for the directory, if its token is still good. With lock, nobody else changes the organization meanwhile.
func (s *Service) directed(ctx context.Context, d Directed, lock bool, fn func(pgx.Tx) error) error {
	return s.store.In(ctx, store.Scope{Org: d.org, Directory: d.hash}, func(tx pgx.Tx) error {
		q := "SELECT id FROM organizations WHERE id = $1 AND id = directed()"
		if lock {
			q += " FOR UPDATE"
		}
		var id string
		if err := tx.QueryRow(ctx, q, d.org).Scan(&id); err != nil {
			return missing(err, errNoDirectory)
		}
		if lock { // again, because an Owner may have made another token while this has waited
			if err := tx.QueryRow(ctx, "SELECT id FROM organizations WHERE id = directed()").Scan(&id); err != nil {
				return missing(err, errNoDirectory)
			}
		}
		return fn(tx)
	})
}

// room refuses more, so that a token that was stolen does not fill the disk.
func room(ctx context.Context, tx pgx.Tx, org string) error {
	var full bool
	if err := tx.QueryRow(ctx, "SELECT day = current_date AND noted >= $2 FROM directories WHERE org = $1", org, maxDirectoryLog).Scan(&full); err != nil {
		return err
	} else if full {
		return errDirectoryFull
	}
	return nil
}

// Users

const userColumns = "id, user_name, external, email, display, given, family, active, created, changed"

func scanUser(r pgx.CollectableRow) (DirectoryUser, error) {
	return pgx.RowToStructByPos[DirectoryUser](r)
}

func (f DirectoryFind) page() (skip, limit int) {
	return max(f.Skip, 0), min(max(f.Limit, 0), MaxDirectoryPage)
}

// DirectoryUsers returns a page, and how many there are.
func (s *Service) DirectoryUsers(ctx context.Context, d Directed, f DirectoryFind) (list []DirectoryUser, all int, err error) {
	where, ok := map[string]string{"": "$2 = ''", ByUserName: "lower(user_name) = lower($2)", ByExternal: "$2 <> '' AND external = $2", ByDisplay: "$2 <> '' AND lower(display) = lower($2)"}[f.By]
	if !ok {
		return nil, 0, fail(api.CodeInvalid, "Users cannot be looked for with this.")
	}
	where = " FROM directory_users WHERE org = $1 AND " + where
	skip, limit := f.page()
	err = s.directed(ctx, d, false, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, "SELECT count(*)"+where, d.org, f.Value).Scan(&all); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, "SELECT "+userColumns+where+" ORDER BY created, id OFFSET $3 LIMIT $4", d.org, f.Value, skip, limit)
		if err != nil {
			return err
		}
		list, err = pgx.CollectRows(rows, scanUser)
		return err
	})
	return list, all, err
}

// directoryUser returns a user, and who that is among the members, if they have joined.
func directoryUser(ctx context.Context, tx pgx.Tx, org, id string) (DirectoryUser, error) {
	rows, err := tx.Query(ctx, "SELECT "+userColumns+" FROM directory_users WHERE org = $1 AND id = $2", org, id)
	if err != nil {
		return DirectoryUser{}, err
	}
	u, err := pgx.CollectExactlyOneRow(rows, scanUser)
	return u, missing(err, errNotFound)
}

func (s *Service) DirectoryUser(ctx context.Context, d Directed, id string) (u DirectoryUser, err error) {
	err = s.directed(ctx, d, false, func(tx pgx.Tx) error {
		u, err = directoryUser(ctx, tx, d.org, id)
		return err
	})
	return u, err
}

// check cleans what the directory says about somebody.
func (u *DirectoryUser) check() error {
	u.UserName, u.Email = strings.TrimSpace(u.UserName), strings.TrimSpace(u.Email)
	u.Display, u.Given, u.Family = login.Line(u.Display), login.Line(u.Given), login.Line(u.Family)
	if u.UserName == "" || login.Line(u.UserName) != u.UserName { // never cut off: it says who this is
		return fail(api.CodeInvalid, "A user needs a userName, of one line with at most 128 characters.")
	}
	if !validEmail(u.address()) {
		return fail(api.CodeInvalid, "A user needs an email address, in emails or as the userName. It must be the one that they sign in with.")
	}
	return external(u.External)
}

func external(s string) error {
	if len(s) > maxExternal || !utf8.ValidString(s) || slices.Contains([]byte(s), 0) {
		return fail(api.CodeInvalid, "The externalId is too long.")
	}
	return nil
}

// AddDirectoryUser lets somebody join, or finds out that they have already.
func (s *Service) AddDirectoryUser(ctx context.Context, d Directed, u DirectoryUser) (DirectoryUser, error) {
	if err := u.check(); err != nil {
		return DirectoryUser{}, err
	}
	u.ID = rand.Text()
	var owner entry
	err := s.directed(ctx, d, true, func(tx pgx.Tx) error {
		if err := room(ctx, tx, d.org); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM directory_users WHERE org = $1", d.org).Scan(&n); err != nil {
			return err
		} else if n >= maxDirectoryUsers {
			return fail(api.CodeConflict, "The directory of an organization can have at most %d users.", maxDirectoryUsers)
		}
		// They begin as an active one, so that a member who is not is found and removed, as if it had happened later.
		if err := tx.QueryRow(ctx, "INSERT INTO directory_users (org, id, user_name, external, email, address, display, given, family, active) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, true) RETURNING created, changed",
			d.org, u.ID, u.UserName, u.External, u.Email, u.address(), u.Display, u.Given, u.Family).Scan(&u.Created, &u.Changed); store.Is(err, store.Duplicate) {
			return errUserTaken
		} else if err != nil {
			return err
		}
		if u.Active {
			return expect(ctx, tx, d.org, u)
		}
		var err error
		if owner, err = expel(ctx, tx, d.org, u); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "UPDATE directory_users SET active = false WHERE org = $1 AND id = $2", d.org, u.ID)
		return err
	})
	if err != nil {
		return DirectoryUser{}, s.refusal(ctx, d, owner, err)
	}
	return u, nil
}

// expect writes down that somebody may join, and looks whether they are a member already.
func expect(ctx context.Context, tx pgx.Tx, org string, u DirectoryUser) error {
	e := entry{Event: directoryAdd, Subject: u.address(), Role: string(api.Member)}
	var err error
	if e.Result, err = unverified(ctx, tx, org, u); err != nil {
		return err
	}
	if err := note(ctx, tx, theDirectory, org, e); err != nil {
		return err
	}
	_, err = connect(ctx, tx, theDirectory, org, link{user: u.ID, again: true})
	return err
}

// unverified says for the log that a member has this address, but nobody knows whether it is theirs.
func unverified(ctx context.Context, tx pgx.Tx, org string, u DirectoryUser) (string, error) {
	var is bool
	err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM members m JOIN persons p ON p.id = m.person WHERE m.org = $1 AND folded(p.email) = $2 AND NOT p.verified)", org, u.address()).Scan(&is)
	if err != nil || !is {
		return "", err
	}
	return "a member has this address, but it is not verified", nil
}

// expel removes somebody who was active until now, with all of their devices. If it is an Owner, it refuses with an entry for the log.
func expel(ctx context.Context, tx pgx.Tx, org string, u DirectoryUser) (entry, error) {
	// They may have got this address after they have joined. Nothing else has to follow from it now, because they go.
	if _, err := connect(ctx, tx, theDirectory, org, link{user: u.ID, again: true, leaves: true}); err != nil {
		return entry{}, err
	}
	// An invitation that is still open would let them in again, as whatever it says.
	if err := cancel(ctx, tx, theDirectory, org, "folded(email) = $2", u.address()); err != nil {
		return entry{}, err
	}
	var member *string
	if err := tx.QueryRow(ctx, "SELECT member FROM directory_users WHERE org = $1 AND id = $2", org, u.ID).Scan(&member); err != nil {
		return entry{}, err
	}
	if member == nil {
		result, err := unverified(ctx, tx, org, u)
		if err != nil {
			return entry{}, err
		}
		return entry{}, note(ctx, tx, theDirectory, org, entry{Event: directoryEnd, Subject: u.address(), Result: result})
	}
	person, name, role, err := find(ctx, tx, org, *member)
	if err != nil {
		return entry{}, err
	}
	if role == api.Owner {
		return entry{Event: directoryRefuse, Subject: name, Role: string(role), Result: "an Owner cannot be removed by the directory", People: []string{person}},
			fail(api.CodeForbidden, "This person is an Owner of the organization in FoxTerm. The directory cannot remove an Owner: another Owner has to change their role first.")
	}
	return entry{}, remove(ctx, tx, theDirectory, org, *member, person, name, role)
}

// refusal writes down what the directory was refused, after everything else of it was undone.
func (s *Service) refusal(ctx context.Context, d Directed, e entry, err error) error {
	if e.Event == "" {
		return err
	}
	if e := s.directed(ctx, d, true, func(tx pgx.Tx) error { return note(ctx, tx, theDirectory, d.org, e) }); e != nil {
		return e
	}
	return err
}

// ChangeDirectoryUser runs change with a user, and does what follows from it.
func (s *Service) ChangeDirectoryUser(ctx context.Context, d Directed, id string, change func(*DirectoryUser) error) (u DirectoryUser, err error) {
	var owner entry
	err = s.directed(ctx, d, true, func(tx pgx.Tx) error {
		old, err := directoryUser(ctx, tx, d.org, id)
		if err != nil {
			return err
		}
		u = old
		if err := change(&u); err != nil {
			return err
		}
		if err := u.check(); err != nil {
			return err
		}
		u.ID, u.Created, u.Changed = old.ID, old.Created, old.Changed
		if u == old {
			return nil
		}
		moved := u.address() != old.address()
		if u.Active && (moved || !old.Active) {
			if err := room(ctx, tx, d.org); err != nil {
				return err
			}
		}
		if old.Active && !u.Active {
			if owner, err = expel(ctx, tx, d.org, old); err != nil {
				return err
			}
		}
		// Whoever is made active again may join again, and whoever waits with another address does not any more.
		err = tx.QueryRow(ctx, `UPDATE directory_users SET user_name = $3, external = $4, email = $5, address = $6, display = $7, given = $8, family = $9, active = $10, changed = now(),
			gone = gone AND NOT $11, waiting = CASE WHEN $10 AND NOT $11 AND NOT $12 THEN waiting END, refused = CASE WHEN $11 OR $12 THEN '{}' ELSE refused END WHERE org = $1 AND id = $2 RETURNING changed`,
			d.org, id, u.UserName, u.External, u.Email, u.address(), u.Display, u.Given, u.Family, u.Active, u.Active && !old.Active, moved).Scan(&u.Changed)
		if store.Is(err, store.Duplicate) {
			return errUserTaken
		} else if err != nil || !u.Active {
			return err
		}
		if !old.Active {
			return expect(ctx, tx, d.org, u)
		} else if !moved {
			return nil
		}
		if err := note(ctx, tx, theDirectory, d.org, entry{Event: directoryAddress, Subject: u.address(), Result: "was " + old.address()}); err != nil {
			return err
		}
		_, err = connect(ctx, tx, theDirectory, d.org, link{user: id, again: true})
		return err
	})
	if err != nil {
		return DirectoryUser{}, s.refusal(ctx, d, owner, err)
	}
	return u, nil
}

// DeleteDirectoryUser removes somebody as if they were made inactive first.
func (s *Service) DeleteDirectoryUser(ctx context.Context, d Directed, id string) error {
	var owner entry
	err := s.directed(ctx, d, true, func(tx pgx.Tx) error {
		u, err := directoryUser(ctx, tx, d.org, id)
		if err != nil {
			return err
		}
		if u.Active {
			if owner, err = expel(ctx, tx, d.org, u); err != nil {
				return err
			}
		}
		return one(tx.Exec(ctx, "DELETE FROM directory_users WHERE org = $1 AND id = $2", d.org, id))
	})
	return s.refusal(ctx, d, owner, err)
}

// Groups

// DirectoryGroups returns a page, and how many there are. It never has a group that was made in FoxTerm.
func (s *Service) DirectoryGroups(ctx context.Context, d Directed, f DirectoryFind) (list []DirectoryGroup, all int, err error) {
	where, ok := map[string]string{"": "$2 = ''", ByExternal: "$2 <> '' AND d.external = $2", ByDisplay: "lower(g.name) = lower($2)"}[f.By]
	if !ok {
		return nil, 0, fail(api.CodeInvalid, "Groups cannot be looked for with this.")
	}
	skip, limit := f.page()
	err = s.directed(ctx, d, false, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM directory_groups d JOIN groups g ON g.org = d.org AND g.id = d.id WHERE d.org = $1 AND "+where, d.org, f.Value).Scan(&all); err != nil {
			return err
		}
		list, err = directoryGroups(ctx, tx, d.org, where, f.Value, skip, limit, f.Bare)
		return err
	})
	return list, all, err
}

func directoryGroups(ctx context.Context, tx pgx.Tx, org, where, value string, skip, limit int, bare bool) ([]DirectoryGroup, error) {
	rows, err := tx.Query(ctx, "SELECT d.id, g.name, d.external, d.created, d.changed FROM directory_groups d JOIN groups g ON g.org = d.org AND g.id = d.id WHERE d.org = $1 AND "+where+
		" ORDER BY d.created, d.id OFFSET $3 LIMIT $4", org, value, skip, limit)
	if err != nil {
		return nil, err
	}
	at := map[string]map[string]string{}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (DirectoryGroup, error) {
		g := DirectoryGroup{Members: map[string]string{}}
		err := r.Scan(&g.ID, &g.Name, &g.External, &g.Created, &g.Changed)
		at[g.ID] = g.Members
		return g, err
	})
	if err != nil || bare {
		return list, err
	}
	if len(list) > 1 {
		if list, err = fitting(ctx, tx, org, list); err != nil {
			return nil, err
		}
		keep := map[string]map[string]string{}
		for _, g := range list {
			keep[g.ID] = at[g.ID]
		}
		at = keep
	}
	if rows, err = tx.Query(ctx, "SELECT m.group_id, u.id, u.user_name FROM directory_group_members m JOIN directory_users u ON u.org = m.org AND u.id = m.user_id WHERE m.org = $1 AND m.group_id = ANY ($2)",
		org, slices.Collect(maps.Keys(at))); err != nil {
		return nil, err
	}
	var group, user, name string
	_, err = pgx.ForEachRow(rows, []any{&group, &user, &name}, func() error { at[group][user] = name; return nil })
	return list, err
}

// fitting leaves out the last groups of a page if all of them together have too many members.
func fitting(ctx context.Context, tx pgx.Tx, org string, list []DirectoryGroup) ([]DirectoryGroup, error) {
	var ids []string
	for _, g := range list {
		ids = append(ids, g.ID)
	}
	rows, err := tx.Query(ctx, "SELECT group_id, count(*)::int FROM directory_group_members WHERE org = $1 AND group_id = ANY ($2) GROUP BY group_id", org, ids)
	if err != nil {
		return nil, err
	}
	size := map[string]int{}
	var id string
	var n, all int
	if _, err := pgx.ForEachRow(rows, []any{&id, &n}, func() error { size[id] = n; return nil }); err != nil {
		return nil, err
	}
	for i, g := range list {
		if all += size[g.ID]; i > 0 && all > maxListed {
			return list[:i], nil
		}
	}
	return list, nil
}

func directoryGroup(ctx context.Context, tx pgx.Tx, org, id string) (DirectoryGroup, error) {
	list, err := directoryGroups(ctx, tx, org, "d.id = $2", id, 0, 1, false)
	if err == nil && len(list) == 0 {
		err = errNotFound
	}
	if err != nil {
		return DirectoryGroup{}, err
	}
	return list[0], nil
}

func (s *Service) DirectoryGroup(ctx context.Context, d Directed, id string) (g DirectoryGroup, err error) {
	err = s.directed(ctx, d, false, func(tx pgx.Tx) error {
		g, err = directoryGroup(ctx, tx, d.org, id)
		return err
	})
	return g, err
}

func (g *DirectoryGroup) check() error {
	g.Name = login.Line(g.Name)
	if n := utf8.RuneCountInString(g.Name); n == 0 || n > maxGroupName {
		return errGroupName
	}
	return external(g.External)
}

// AddDirectoryGroup never takes over a group that was made in FoxTerm. If one has the same name, it refuses.
func (s *Service) AddDirectoryGroup(ctx context.Context, d Directed, g DirectoryGroup) (DirectoryGroup, error) {
	if err := g.check(); err != nil {
		return DirectoryGroup{}, err
	}
	g.ID = rand.Text()
	err := s.directed(ctx, d, true, func(tx pgx.Tx) error {
		if err := room(ctx, tx, d.org); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM directory_groups WHERE org = $1", d.org).Scan(&n); err != nil {
			return err
		} else if n >= maxDirectoryGroups {
			return fail(api.CodeConflict, "The directory of an organization can have at most %d groups.", maxDirectoryGroups)
		}
		if _, err := tx.Exec(ctx, "INSERT INTO groups (org, id, name) VALUES ($1, $2, $3)", d.org, g.ID, g.Name); store.Is(err, store.Duplicate) {
			return errNameTaken
		} else if err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, "INSERT INTO directory_groups (org, id, external) VALUES ($1, $2, $3) RETURNING created, changed", d.org, g.ID, g.External).Scan(&g.Created, &g.Changed); err != nil {
			return err
		}
		return regroupUsers(ctx, tx, d.org, g, nil, groupCreate)
	})
	if err != nil {
		return DirectoryGroup{}, err
	}
	return s.DirectoryGroup(ctx, d, g.ID) // with the names of its members
}

// ChangeDirectoryGroup runs change with a group, and does what follows from it. The names of members that it adds do not matter.
func (s *Service) ChangeDirectoryGroup(ctx context.Context, d Directed, id string, change func(*DirectoryGroup) error) (g DirectoryGroup, err error) {
	err = s.directed(ctx, d, true, func(tx pgx.Tx) error {
		old, err := directoryGroup(ctx, tx, d.org, id)
		if err != nil {
			return err
		}
		g = old
		g.Members = maps.Clone(old.Members)
		if err := change(&g); err != nil {
			return err
		}
		if err := g.check(); err != nil {
			return err
		}
		g.ID, g.Created, g.Changed = old.ID, old.Created, old.Changed
		same := maps.EqualFunc(g.Members, old.Members, func(string, string) bool { return true })
		if same && g.Name == old.Name && g.External == old.External {
			return nil
		}
		if err := tx.QueryRow(ctx, "UPDATE directory_groups SET external = $3, changed = now() WHERE org = $1 AND id = $2 RETURNING changed", d.org, id, g.External).Scan(&g.Changed); err != nil {
			return err
		}
		if g.Name != old.Name {
			if err := room(ctx, tx, d.org); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "UPDATE groups SET name = $3 WHERE org = $1 AND id = $2", d.org, id, g.Name); store.Is(err, store.Duplicate) {
				return errNameTaken
			} else if err != nil {
				return err
			}
			if err := note(ctx, tx, theDirectory, d.org, entry{Event: groupRename, Subject: g.Name, Result: "was " + old.Name}); err != nil {
				return err
			}
		}
		if same {
			return nil
		}
		return regroupUsers(ctx, tx, d.org, g, old.Members, groupChange)
	})
	return g, err
}

// regroupUsers changes who is in a group from the directory. Those who are members already are in it at once, and the others
// when they join.
func regroupUsers(ctx context.Context, tx pgx.Tx, org string, g DirectoryGroup, old map[string]string, event string) error {
	diff := func(a, b map[string]string) []string {
		out := []string{} // for PostgreSQL, nil is not an empty list
		for id := range a {
			if _, ok := b[id]; !ok {
				out = append(out, id)
			}
		}
		return out
	}
	added, removed := diff(g.Members, old), diff(old, g.Members)
	if len(added) > 0 {
		if err := room(ctx, tx, org); err != nil {
			return err
		}
	}
	tag, err := tx.Exec(ctx, "INSERT INTO directory_group_members (org, group_id, user_id) SELECT u.org, $2, u.id FROM unnest($3::text[]) x (id) JOIN directory_users u ON u.org = $1 AND u.id = x.id", org, g.ID, added)
	if err != nil {
		return err
	} else if tag.RowsAffected() != int64(len(added)) {
		return errDirectoryUser
	}
	if _, err := tx.Exec(ctx, "DELETE FROM directory_group_members WHERE org = $1 AND group_id = $2 AND user_id = ANY ($3)", org, g.ID, removed); err != nil {
		return err
	}
	// Otherwise they could not join later.
	var full string
	if err := tx.QueryRow(ctx, "SELECT user_id FROM directory_group_members WHERE org = $1 GROUP BY user_id HAVING count(*) > $2 LIMIT 1", org, signer.MaxGroups).Scan(&full); err == nil {
		u, err := directoryUser(ctx, tx, org, full)
		if err != nil {
			return err
		}
		return fail(api.CodeConflict, "%s is in %d groups already, which is the most.", u.UserName, signer.MaxGroups)
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	members := func(users []string) ([]string, error) {
		rows, err := tx.Query(ctx, "SELECT member FROM directory_users WHERE org = $1 AND id = ANY ($2) AND member IS NOT NULL", org, users)
		if err != nil {
			return nil, err
		}
		return pgx.CollectRows(rows, pgx.RowTo[string])
	}
	in, err := members(added)
	if err != nil {
		return err
	}
	out, err := members(removed)
	if err != nil {
		return err
	}
	if err := regroupIn(ctx, tx, org, g.ID, in, out); err != nil {
		return err
	}
	e := entry{Event: event, Subject: g.Name}
	if e.Result, e.People, err = difference(ctx, tx, org, in, out); err != nil {
		return err
	}
	if a, r := len(added)-len(in), len(removed)-len(out); a+r > 0 {
		if e.Result != "" {
			e.Result += ", "
		}
		e.Result += fmt.Sprintf("and of those who are no members yet, +%d and -%d", a, r)
	}
	return note(ctx, tx, theDirectory, org, e)
}

// DeleteDirectoryGroup also ends what is shared with it.
func (s *Service) DeleteDirectoryGroup(ctx context.Context, d Directed, id string) error {
	return s.directed(ctx, d, true, func(tx pgx.Tx) error {
		if _, err := directoryGroup(ctx, tx, d.org, id); err != nil {
			return err
		}
		old, err := group(ctx, tx, d.org, id)
		if err != nil {
			return err
		}
		return deleteGroup(ctx, tx, theDirectory, d.org, old)
	})
}
