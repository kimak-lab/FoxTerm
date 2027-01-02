package orgs

import (
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/json"
	"errors"
	"maps"
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"foxterm/protocol/api"
	"foxterm/protocol/cert"
	"foxterm/protocol/revocation"
	"foxterm/server/internal/relay"
	"foxterm/server/internal/store"
)

const (
	// watchTime is shorter than what proxies and the app wait for an answer.
	watchTime    = 15 * time.Second
	maxAddresses = 32
	maxShares    = 2000
	maxProject   = 300 // 64 characters
	// maxWatches is for one device, which needs one, and maybe another one that it has given up.
	maxWatches = 4
	maxSeen    = 1000
)

// Certify returns new certificates for the device that asks, with what it needs to check those of others.
func (s *Service) Certify(ctx context.Context, w Who, org string) (out api.Certificates, err error) {
	id := cert.Identity{Org: org}
	if id.Member, err = s.enter(ctx, w, org, false, func(tx pgx.Tx, _ api.Role) error {
		var review, confirm bool
		if err := tx.QueryRow(ctx, "SELECT root, statement, review, confirm FROM organizations WHERE id = $1", org).Scan(&out.Root, &out.Statement, &review, &confirm); err != nil {
			return missing(err, errNotFound)
		}
		if review {
			return fail(api.CodeReview, "The server was restored from a backup. An Owner has to look at the members before anybody can connect again.")
		} else if confirm {
			return fail(api.CodeReview, "The server was restored from a backup. Whoever runs the server has to confirm the Owners before anybody can connect again.")
		}
		if out.Policy, err = policy(ctx, tx, org); err != nil {
			return err
		}
		// One statement sees one moment. With two, the groups could be from before a change, and the generation from after it: such
		// a certificate would never be revoked.
		return missing(tx.QueryRow(ctx, "SELECT m.generation, ARRAY(SELECT g.group_id FROM group_members g WHERE g.org = m.org AND g.member = m.id) FROM members m WHERE m.org = $1 AND m.person = $2",
			org, w.Person).Scan(&id.Generation, &id.Groups), errNotFound)
	}); err != nil {
		return api.Certificates{}, err
	}
	slices.Sort(id.Groups)
	// If the member is removed or gets other groups from here on, the list of revocations has this generation too.
	for side, to := range map[cert.Side]*[]byte{cert.Client: &out.Client, cert.Host: &out.Host} {
		x, err := s.signer.Issue(ctx, id, ed25519.PublicKey(w.Key), side)
		if err != nil {
			return api.Certificates{}, err
		}
		*to = x.Raw
	}
	out.Revoked, err = s.Revocations(ctx, w, org)
	return out, err
}

// Report says where the device that asks can be reached, and what it shares with whom. Without a share, it is no host.
func (s *Service) Report(ctx context.Context, w Who, org string, r api.HostReport) error {
	if len(r.Addresses) > maxAddresses || len(r.Shares) > maxShares || len(r.Shares) > 0 && (r.Port < 1 || r.Port > 65535) {
		return fail(api.CodeInvalid, "The request makes no sense.")
	}
	for i, a := range r.Addresses {
		// Written the same way by everyone, and never with a zone, which means something else on another computer.
		ip, err := netip.ParseAddr(a)
		if err != nil || ip.Zone() != "" {
			return fail(api.CodeInvalid, "The request makes no sense.")
		}
		r.Addresses[i] = ip.Unmap().String()
	}
	if r.Addresses == nil {
		r.Addresses = []string{}
	}
	var direct, grouped shares
	for _, x := range r.Shares {
		if x.Project == "" || len(x.Project) > maxProject || (x.Member == "") == (x.Group == "") {
			return fail(api.CodeInvalid, "The request makes no sense.")
		}
		if x.Group != "" {
			grouped.add(x.Group, x.Project)
		} else {
			direct.add(x.Member, x.Project)
		}
	}
	return s.store.In(ctx, store.Scope{Person: w.Person, Org: org}, func(tx pgx.Tx) error {
		member, _, err := s.role(ctx, tx, org, w.Person)
		if err != nil {
			return err
		}
		if len(r.Shares) == 0 && !r.Own {
			_, err := tx.Exec(ctx, "DELETE FROM hosts WHERE org = $1 AND device = $2", org, w.Device)
			return err
		}
		// Nothing is written that is there already, so that nobody is woken for nothing.
		if _, err := tx.Exec(ctx, `INSERT INTO hosts AS h (org, device, member, addresses, port, relay, own) VALUES ($1, $2, $3, $4, $5, $6, $7)
			ON CONFLICT (org, device) DO UPDATE SET member = excluded.member, addresses = excluded.addresses, port = excluded.port, relay = excluded.relay, own = excluded.own
			WHERE (h.member, h.addresses, h.port, h.relay, h.own) IS DISTINCT FROM (excluded.member, excluded.addresses, excluded.port, excluded.relay, excluded.own)`, org, w.Device, member, r.Addresses, r.Port, r.Relay, r.Own); err != nil {
			return err
		}
		if err := direct.save(ctx, tx, org, w.Device, "shares", "member", "members"); err != nil {
			return err
		}
		return grouped.save(ctx, tx, org, w.Device, "group_shares", "group_id", "groups")
	})
}

// shares are pairs of who and which project.
type shares struct{ with, projects []string }

func (x *shares) add(with, project string) {
	x.with, x.projects = append(x.with, with), append(x.projects, project)
}

// save makes these the only ones of a host in the table, where the column with refers to the table of.
func (x shares) save(ctx context.Context, tx pgx.Tx, org, device, table, with, of string) error {
	const given = "SELECT * FROM unnest($3::text[], $4::text[]) AS g (id, project)"
	if _, err := tx.Exec(ctx, "DELETE FROM "+table+" WHERE org = $1 AND device = $2 AND ("+with+", project) NOT IN ("+given+")", org, device, x.with, x.projects); err != nil {
		return err
	}
	// Somebody may have left, or a group may be gone, that the host still knows.
	_, err := tx.Exec(ctx, "INSERT INTO "+table+" (org, device, "+with+", project) SELECT $1, $2, g.id, g.project FROM ("+given+") g JOIN "+of+" m ON m.org = $1 AND m.id = g.id ON CONFLICT DO NOTHING",
		org, device, x.with, x.projects)
	return err
}

// Hosts returns the computers that share something with who asks.
func (s *Service) Hosts(ctx context.Context, w Who, org string) (out []api.Host, err error) {
	out = []api.Host{}
	_, err = s.enter(ctx, w, org, false, func(tx pgx.Tx, _ api.Role) error {
		rows, err := tx.Query(ctx, `SELECT h.device, d.name, d.system, h.member, p.name, p.email, h.addresses, h.port, h.relay, h.own AND h.member = me_in(h.org)
			FROM hosts h JOIN devices d ON d.id = h.device JOIN persons p ON p.id = d.person
			WHERE h.org = $1 AND h.device <> $2 AND d.revoked IS NULL AND (shared_with_me(h.org, h.device) OR h.own AND h.member = me_in(h.org)) ORDER BY lower(p.name), lower(d.name), h.device`, org, w.Device)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, pgx.RowToStructByPos[api.Host])
		return err
	})
	return out, err
}

// Watch returns the version of each organization of who asks, once one of them is not in seen, or after a while. A version
// is different when the members, their names, the groups, or the policy have changed, when somebody or a device was revoked, when
// an Owner has looked at the members after a restore, or when a computer that shares something with them has changed. The
// wiki has versions of its own, which are only looked at if seen has any, see api.Versions.
func (s *Service) Watch(ctx context.Context, w Who, seen api.Versions) (api.Versions, error) {
	ctx, cancel := context.WithTimeout(ctx, watchTime)
	defer cancel()
	if len(seen.Organizations) > maxSeen || len(seen.Wiki) > maxSeen || len(seen.Boards) > maxSeen || !s.waiters.enter(w.Device) {
		return api.Versions{}, fail(api.CodeLimit, "Too many requests. Wait a moment.")
	}
	defer s.waiters.exit(w.Device)
	for {
		// Before looking, so that nothing is missed in between.
		woken, leave := s.waiters.join(append(slices.Collect(maps.Keys(seen.Organizations)), w.Person)...)
		now, err := s.versions(ctx, w)
		if seen.Wiki == nil {
			now.Wiki = nil
		}
		if seen.Boards == nil {
			now.Boards = nil
		}
		if seen.Bots == nil {
			now.Bots = nil
		}
		if err != nil || !maps.Equal(now.Organizations, seen.Organizations) || !maps.Equal(now.Wiki, seen.Wiki) || !maps.Equal(now.Boards, seen.Boards) || now.Bots != nil && *now.Bots != *seen.Bots {
			leave()
			if ctx.Err() != nil {
				return seen, nil
			}
			return now, err
		}
		select {
		case <-woken:
			leave()
		case <-ctx.Done():
			leave()
			return now, nil
		}
	}
}

func (s *Service) versions(ctx context.Context, w Who) (api.Versions, error) {
	out := api.Versions{Organizations: map[string]string{}, Wiki: map[string]string{}, Boards: map[string]string{}}
	err := s.store.In(ctx, store.Scope{Person: w.Person}, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT o.id, o.epoch || '.' || o.number || '.' || o.changes || '.' || o.review || o.confirm || '.' || left(md5(o.root), 8) || '.' || left(md5(coalesce((SELECT string_agg(concat_ws(' ', h.device, h.member, h.addresses, h.port, h.relay, x.project), '|' ORDER BY h.device, x.project)
			FROM hosts h CROSS JOIN LATERAL shared_with(h.org, h.device, m.id) x (project) WHERE h.org = o.id), '')), 16)
				|| '.' || left(md5(coalesce((SELECT string_agg(h.device, '|' ORDER BY h.device) FROM hosts h WHERE h.org = o.id AND h.own AND h.member = m.id), '')), 16), o.wiki_tag || '.' || o.wiki, o.board_tag || '.' || o.board
			FROM organizations o JOIN members m ON m.org = o.id AND m.person = $1`, w.Person)
		if err != nil {
			return err
		}
		var id, v, wiki, boards string
		_, err = pgx.ForEachRow(rows, []any{&id, &v, &wiki, &boards}, func() error {
			out.Organizations[id], out.Wiki[id], out.Boards[id] = v, wiki, boards
			return nil
		})
		if err != nil {
			return err
		}
		bots, err := botVersion(ctx, tx, w.Person)
		out.Bots = &bots
		return err
	})
	return out, err
}

// Run wakes those who wait in Watch, until ctx ends.
func (s *Service) Run(ctx context.Context) { s.store.Listen(ctx, s.waiters.wake) }

// waiters are the requests that wait, by the IDs that they wait for.
type waiters struct {
	mu sync.Mutex
	by map[string]map[chan struct{}]bool
	of map[string]int // how many each device has
}

func (q *waiters) enter(device string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.of == nil {
		q.of = map[string]int{}
	}
	if q.of[device] >= maxWatches {
		return false
	}
	q.of[device]++
	return true
}

func (q *waiters) exit(device string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.of[device]--; q.of[device] == 0 {
		delete(q.of, device)
	}
}

func (q *waiters) join(ids ...string) (<-chan struct{}, func()) {
	c := make(chan struct{}, 1)
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.by == nil {
		q.by = map[string]map[chan struct{}]bool{}
	}
	for _, id := range ids {
		if q.by[id] == nil {
			q.by[id] = map[chan struct{}]bool{}
		}
		q.by[id][c] = true
	}
	return c, func() {
		q.mu.Lock()
		defer q.mu.Unlock()
		for _, id := range ids {
			delete(q.by[id], c)
			if len(q.by[id]) == 0 {
				delete(q.by, id)
			}
		}
	}
}

func (q *waiters) wake(id string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for key, list := range q.by {
		if id != "" && key != id {
			continue
		}
		for c := range list {
			select {
			case c <- struct{}{}:
			default:
			}
		}
	}
}

// Missed takes a list of revocations that a computer has from before the server was restored from a backup, and removes
// whoever was removed then. The organization has signed it, so nobody can make one up. The last Owner stays, because nobody
// could manage the organization otherwise.
func (s *Service) Missed(ctx context.Context, w Who, org string, signed revocation.Signed) error {
	return s.store.In(ctx, store.Scope{Person: w.Person, Org: org}, func(tx pgx.Tx) error {
		if _, _, err := s.role(ctx, tx, org, w.Person); err != nil {
			return err
		}
		var der []byte
		var epoch int64
		if err := tx.QueryRow(ctx, "SELECT root, epoch FROM organizations WHERE id = $1 FOR UPDATE", org).Scan(&der, &epoch); err != nil {
			return missing(err, errNotFound)
		}
		root, err := x509.ParseCertificate(der)
		if err != nil {
			return err
		}
		key, _ := root.PublicKey.(ed25519.PublicKey)
		l, err := revocation.Open(key, org, signed)
		if err != nil {
			return fail(api.CodeInvalid, "The list is not signed by the organization.")
		}
		if l.Epoch >= epoch {
			return nil // it is one of this server as it is now
		}
		has := func(kind, id string, generation int64) (known bool, err error) {
			return known, tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM revoked WHERE org = $1 AND kind = $2 AND id = $3 AND generation >= $4)", org, kind, id, generation).Scan(&known)
		}
		for _, id := range slices.Sorted(maps.Keys(l.Members)) {
			generation := l.Members[id]
			if known, err := has("member", id, generation); err != nil {
				return err
			} else if known {
				continue
			}
			if generation == revocation.All {
				if err := s.missing(ctx, tx, w, org, id); err != nil {
					return err
				}
			} else if _, err := tx.Exec(ctx, "UPDATE members SET generation = greatest(generation, $3) WHERE org = $1 AND id = $2", org, id, generation+1); err != nil {
				return err // otherwise they would only get certificates that are revoked already
			}
			if err := revoke(ctx, tx, org, "member", id, generation); err != nil {
				return err
			}
		}
		for _, id := range l.Devices {
			if known, err := has("device", id, revocation.All); err != nil {
				return err
			} else if known {
				continue
			}
			if err := revoke(ctx, tx, org, "device", id, revocation.All); err != nil {
				return err
			}
			var name, person string
			err := tx.QueryRow(ctx, "SELECT d.name, d.person FROM devices d JOIN members m ON m.person = d.person AND m.org = $1 WHERE d.id = $2 AND d.revoked IS NULL", org, id).Scan(&name, &person)
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			} else if err != nil {
				return err
			}
			if err := note(ctx, tx, w, org, entry{Event: deviceRevoke, Subject: name, Result: beforeRestore, People: []string{person}}); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, "SELECT end_revoked_devices($1)", org)
		return err
	})
}

// beforeRestore is in the log for what whoever has brought the list did not decide: it was so before.
const beforeRestore = "from before the restore"

// missing removes a member who was removed before the restore, unless they are the last Owner.
func (s *Service) missing(ctx context.Context, tx pgx.Tx, w Who, org, id string) error {
	person, name, role, err := find(ctx, tx, org, id)
	if errors.Is(err, errNotFound) {
		return nil
	} else if err != nil {
		return err
	}
	if role == api.Owner {
		if err := s.otherOwner(ctx, tx, org, id); errors.Is(err, errLastOwner) {
			return nil
		} else if err != nil {
			return err
		}
	}
	// Before they are out: it can be the one who asks.
	if err := note(ctx, tx, w, org, entry{Event: memberRemove, Subject: name, Role: string(role), Result: beforeRestore, People: []string{person}, Gone: id, GonePerson: person}); err != nil {
		return err
	}
	return one(tx.Exec(ctx, "DELETE FROM members WHERE org = $1 AND id = $2", org, id))
}

// Ticket lets the device that asks use the relay: as a host, or to connect to one that shares something with who asks.
func (s *Service) Ticket(ctx context.Context, w Who, org, host string) (api.Ticket, error) {
	if s.relay.URL == "" {
		return api.Ticket{}, fail(api.CodeNotFound, "This server does not connect computers over the internet.")
	}
	p := relay.Pair{Org: org, Host: w.Device}
	if host != "" {
		p.Host, p.Client = host, w.Device
	}
	if _, err := s.enter(ctx, w, org, false, func(tx pgx.Tx, _ api.Role) error {
		end, err := s.refused(ctx, tx, []relay.Pair{p})
		if err == nil && len(end) > 0 {
			return errNotFound
		}
		return err
	}); err != nil {
		return api.Ticket{}, err
	}
	return api.Ticket{URL: s.relay.URL, Ticket: s.relay.Secret.Ticket(p, time.Now()), NoScreens: s.relay.NoScreens}, nil
}

func (s *Service) refused(ctx context.Context, tx pgx.Tx, pairs []relay.Pair) ([]int, error) {
	list, err := json.Marshal(pairs)
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, "SELECT relay_refuses($1::jsonb, $2)", string(list), s.relay.Monthly)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int])
}

// CheckRelay is for the relay: which connections have to end, and how much it has copied.
func (s *Service) CheckRelay(ctx context.Context, c relay.Check) (out relay.Checked, err error) {
	if c.Pairs == nil {
		c.Pairs = []relay.Pair{}
	}
	used, err := json.Marshal(c.Bytes)
	if err != nil {
		return out, err
	}
	err = s.store.In(ctx, store.Scope{}, func(tx pgx.Tx) error {
		if len(c.Bytes) > 0 {
			if _, err := tx.Exec(ctx, "SELECT relay_used($1::jsonb)", string(used)); err != nil {
				return err
			}
		}
		out.End, err = s.refused(ctx, tx, c.Pairs)
		return err
	})
	return out, err
}
