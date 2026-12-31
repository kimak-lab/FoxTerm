package orgs

import (
	"context"
	"crypto/rand"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"foxterm/protocol/api"
	"foxterm/server/internal/login"
	"foxterm/server/internal/signer"
	"foxterm/server/internal/store"
)

const (
	maxGroupName = 64
	maxDays      = 3650
	maxNamed     = 20 // of the members in an entry of the log
)

// roles are the ones in a project. The server only passes them on.
var roles = []string{"viewer", "proposer", "full"}

var (
	errGroupName   = fail(api.CodeInvalid, "A group needs a name with at most %d characters.", maxGroupName)
	errGroupTaken  = fail(api.CodeConflict, "There is a group with this name already.")
	errGroupMember = fail(api.CodeInvalid, "Somebody in this group is not in the organization. Look at the members again.")
	errGroupThere  = fail(api.CodeConflict, "This group comes from the directory of your company. Change it there.")
)

// SaveGroup makes a group if id is empty, and changes that one otherwise.
func (s *Service) SaveGroup(ctx context.Context, w Who, org, id string, r api.GroupRequest) (api.Group, error) {
	g := api.Group{ID: id, Name: login.Line(r.Name), Members: slices.Compact(slices.Sorted(slices.Values(r.Members)))}
	if g.Members == nil {
		g.Members = []string{}
	}
	if n := utf8.RuneCountInString(g.Name); n == 0 || n > maxGroupName {
		return api.Group{}, errGroupName
	}
	// With the lock, two who change groups at the same time take turns.
	_, err := s.enter(ctx, w, org, true, func(tx pgx.Tx, role api.Role) error {
		if role == api.Member {
			return errForbidden
		}
		var old api.Group
		var err error
		if id == "" {
			g.ID = rand.Text()
			_, err = tx.Exec(ctx, "INSERT INTO groups (org, id, name) VALUES ($1, $2, $3)", org, g.ID, g.Name)
		} else if old, err = group(ctx, tx, org, id); err == nil && old.Directory {
			return errGroupThere
		} else if err == nil && old.Name != g.Name {
			_, err = tx.Exec(ctx, "UPDATE groups SET name = $3 WHERE org = $1 AND id = $2", org, id, g.Name)
		}
		if store.Is(err, store.Duplicate) {
			return errGroupTaken
		} else if err != nil {
			return err
		}
		added, removed := without(g.Members, old.Members), without(old.Members, g.Members)
		if err := regroupIn(ctx, tx, org, g.ID, added, removed); err != nil {
			return err
		}
		if id != "" && old.Name != g.Name {
			if err := note(ctx, tx, w, org, entry{Event: groupRename, Subject: g.Name, Result: "was " + old.Name}); err != nil {
				return err
			}
		}
		if id != "" && len(added)+len(removed) == 0 {
			return nil
		}
		e := entry{Event: groupChange, Subject: g.Name}
		if id == "" {
			e.Event = groupCreate
		}
		if e.Result, e.People, err = difference(ctx, tx, org, added, removed); err != nil {
			return err
		}
		return note(ctx, tx, w, org, e)
	})
	if err != nil {
		return api.Group{}, err
	}
	return g, nil
}

// regroupIn changes who is in a group, with everything that follows from it.
func regroupIn(ctx context.Context, tx pgx.Tx, org, id string, added, removed []string) error {
	tag, err := tx.Exec(ctx, "INSERT INTO group_members (org, group_id, member) SELECT m.org, $2, m.id FROM unnest($3::text[]) x (id) JOIN members m ON m.org = $1 AND m.id = x.id", org, id, added)
	if err != nil {
		return err
	} else if tag.RowsAffected() != int64(len(added)) {
		return errGroupMember
	}
	if _, err := tx.Exec(ctx, "DELETE FROM group_members WHERE org = $1 AND group_id = $2 AND member = ANY ($3)", org, id, removed); err != nil {
		return err
	}
	if err := fewGroups(ctx, tx, org, added); err != nil {
		return err
	}
	return regroup(ctx, tx, org, slices.Concat(added, removed))
}

// DeleteGroup also ends what is shared with it.
func (s *Service) DeleteGroup(ctx context.Context, w Who, org, id string) error {
	_, err := s.enter(ctx, w, org, true, func(tx pgx.Tx, role api.Role) error {
		if role == api.Member {
			return errForbidden
		}
		old, err := group(ctx, tx, org, id)
		if err != nil {
			return err
		} else if old.Directory {
			return errGroupThere
		}
		return deleteGroup(ctx, tx, w, org, old)
	})
	return err
}

func deleteGroup(ctx context.Context, tx pgx.Tx, w Who, org string, old api.Group) error {
	if err := one(tx.Exec(ctx, "DELETE FROM groups WHERE org = $1 AND id = $2", org, old.ID)); err != nil {
		return err
	}
	if err := regroup(ctx, tx, org, old.Members); err != nil {
		return err
	}
	e := entry{Event: groupDelete, Subject: old.Name}
	var err error
	if _, e.People, err = difference(ctx, tx, org, []string{}, old.Members); err != nil {
		return err
	}
	return note(ctx, tx, w, org, e)
}

func group(ctx context.Context, tx pgx.Tx, org, id string) (api.Group, error) {
	list, err := groups(ctx, tx, org, id)
	if err == nil && len(list) == 0 {
		err = errNotFound
	}
	if err != nil {
		return api.Group{}, err
	}
	return list[0], nil
}

// groups returns the one with this ID, or all if it is empty.
func groups(ctx context.Context, tx pgx.Tx, org, id string) ([]api.Group, error) {
	rows, err := tx.Query(ctx, `SELECT g.id, g.name, ARRAY(SELECT m.member FROM group_members m WHERE m.org = g.org AND m.group_id = g.id ORDER BY m.member COLLATE "C"),
		EXISTS (SELECT FROM directory_groups d WHERE d.org = g.org AND d.id = g.id) FROM groups g WHERE g.org = $1 AND ($2 = '' OR g.id = $2) ORDER BY lower(g.name), g.id`, org, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[api.Group])
}

func without(list, others []string) []string {
	out := []string{} // for PostgreSQL, nil is not an empty list
	for _, x := range list {
		if !slices.Contains(others, x) {
			out = append(out, x)
		}
	}
	return out
}

// fewGroups keeps the certificates of these members small.
func fewGroups(ctx context.Context, tx pgx.Tx, org string, members []string) error {
	// In two steps, because PostgreSQL does not know yet how many there are now, and would count again for each of them.
	rows, err := tx.Query(ctx, "SELECT member FROM group_members WHERE org = $1 GROUP BY member HAVING count(*) > $2", org, signer.MaxGroups)
	if err != nil {
		return err
	}
	full, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	i := slices.IndexFunc(full, func(m string) bool { return slices.Contains(members, m) })
	if i < 0 {
		return nil
	}
	_, name, _, err := find(ctx, tx, org, full[i])
	if err != nil {
		return err
	}
	return fail(api.CodeConflict, "%s is in %d groups already, which is the most.", name, signer.MaxGroups)
}

// regroup ends the certificates of members whose groups have changed: they have the old ones in them. It belongs into the
// transaction of the change, so that nobody ever sees the new groups with the old generation, or the other way round.
func regroup(ctx context.Context, tx pgx.Tx, org string, members []string) error {
	// In one statement, because a directory can have groups with thousands of members.
	tag, err := tx.Exec(ctx, `WITH m AS (UPDATE members SET generation = generation + 1 WHERE org = $1 AND id = ANY ($2) RETURNING id, generation - 1 AS last)
		INSERT INTO revoked AS r (org, kind, id, generation, until) SELECT $1, 'member', id, last, $3 FROM m
		ON CONFLICT (org, kind, id) DO UPDATE SET generation = greatest(r.generation, excluded.generation), until = excluded.until`, org, members, time.Now().Add(keepRevoked))
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	return one(tx.Exec(ctx, "UPDATE organizations SET number = number + 1 WHERE id = $1", org))
}

// difference says for the log who has come and gone, and which persons they are.
func difference(ctx context.Context, tx pgx.Tx, org string, added, removed []string) (text string, people []string, err error) {
	rows, err := tx.Query(ctx, `SELECT m.id = ANY ($2), m.person, p.name FROM members m JOIN persons p ON p.id = m.person
		WHERE m.org = $1 AND (m.id = ANY ($2) OR m.id = ANY ($3)) ORDER BY 1 DESC, lower(p.name), m.id`, org, added, removed)
	if err != nil {
		return "", nil, err
	}
	var names []string
	var in bool
	var person, name string
	_, err = pgx.ForEachRow(rows, []any{&in, &person, &name}, func() error {
		people = append(people, person)
		if in {
			names = append(names, "+"+name)
		} else {
			names = append(names, "-"+name)
		}
		return nil
	})
	if n := len(names) - maxNamed; n > 0 {
		names = append(names[:maxNamed], fmt.Sprintf("and %d more", n))
	}
	return strings.Join(names, ", "), people, err
}

// Policy is for every member: their computers hold on to it.
func (s *Service) Policy(ctx context.Context, w Who, org string) (p api.Policy, err error) {
	_, err = s.enter(ctx, w, org, false, func(tx pgx.Tx, _ api.Role) error {
		p, err = policy(ctx, tx, org)
		return err
	})
	return p, err
}

func policy(ctx context.Context, tx pgx.Tx, org string) (p api.Policy, err error) {
	err = tx.QueryRow(ctx, "SELECT max_role, max_days, confirm_agents, no_screens, no_wiki_agents FROM policies WHERE org = $1", org).Scan(&p.MaxRole, &p.MaxDays, &p.ConfirmAgents, &p.NoScreens, &p.NoWikiAgents)
	return p, missing(err, nil)
}

// NewPolicy is a Policy from an app. One that does not say something about NoWikiAgents is too old to know it, and must not
// turn it off.
type NewPolicy struct {
	api.Policy
	NoWikiAgents *bool `json:"noWikiAgents"`
}

func (s *Service) SetPolicy(ctx context.Context, w Who, org string, r NewPolicy) error {
	p := r.Policy
	if p.MaxRole != "" && !slices.Contains(roles, p.MaxRole) {
		return fail(api.CodeInvalid, "There is no such role.")
	}
	if p.MaxDays < 0 || p.MaxDays > maxDays {
		return fail(api.CodeInvalid, "The number of days must be between 0 and %d.", maxDays)
	}
	_, err := s.enter(ctx, w, org, true, func(tx pgx.Tx, role api.Role) error {
		if role == api.Member {
			return errForbidden
		}
		// Nothing is written that is there already, so that nobody is woken for nothing.
		old, err := policy(ctx, tx, org)
		if err != nil {
			return err
		}
		if p.NoWikiAgents = old.NoWikiAgents; r.NoWikiAgents != nil {
			p.NoWikiAgents = *r.NoWikiAgents
		}
		if old == p {
			return nil
		}
		if _, err := tx.Exec(ctx, `INSERT INTO policies (org, max_role, max_days, confirm_agents, no_screens, no_wiki_agents) VALUES ($1, $2, $3, $4, $5, $6)
			ON CONFLICT (org) DO UPDATE SET max_role = excluded.max_role, max_days = excluded.max_days, confirm_agents = excluded.confirm_agents, no_screens = excluded.no_screens, no_wiki_agents = excluded.no_wiki_agents`, org, p.MaxRole, p.MaxDays, p.ConfirmAgents, p.NoScreens, p.NoWikiAgents); err != nil {
			return err
		}
		return note(ctx, tx, w, org, entry{Event: policyChange, Role: p.MaxRole, Result: fmt.Sprintf("maxRole=%s maxDays=%d confirmAgents=%t noScreens=%t noWikiAgents=%t", p.MaxRole, p.MaxDays, p.ConfirmAgents, p.NoScreens, p.NoWikiAgents)})
	})
	return err
}
