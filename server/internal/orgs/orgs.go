// Package orgs is what people do with organizations. It decides who may do it. The database checks once more that nothing
// leaves the organization, see package store.
package orgs

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"foxterm/protocol/api"
	"foxterm/protocol/cert"
	"foxterm/protocol/proof"
	"foxterm/protocol/revocation"
	"foxterm/server/internal/login"
	"foxterm/server/internal/relay"
	"foxterm/server/internal/signer"
	"foxterm/server/internal/store"
)

const (
	inviteTime = 7 * 24 * time.Hour
	// tokenIdle is how long a device can stay away without signing in again.
	tokenIdle = 90 * 24 * time.Hour
	// seenEvery keeps every request from writing.
	seenEvery = 5 * time.Minute
	// keepRevoked is until every certificate has ended, also on a computer whose clock is a little wrong.
	keepRevoked = signer.Lifetime + time.Hour
	maxEmail    = 254
)

// Signer has the keys of the organizations.
type Signer interface {
	CreateOrg(ctx context.Context, org string) ([]byte, error)
	SignRevocations(ctx context.Context, l revocation.List) (revocation.Signed, error)
	Issue(ctx context.Context, id cert.Identity, device ed25519.PublicKey, side cert.Side) (*x509.Certificate, error)
}

type Service struct {
	store    *store.Store
	signer   Signer
	url      string
	provider string
	// role finds out what somebody is in an organization. A test replaces it, to see what the database still refuses
	// when this is broken.
	role    func(ctx context.Context, tx pgx.Tx, org, person string) (member string, role api.Role, err error)
	waiters waiters
	relay   Relay
	// wikiSize is what a wiki can have, or 0.
	wikiSize int64
	// boardSize is what the boards of an organization can have, or 0.
	boardSize int64
	// botSize is what the bots of a person can have, or 0.
	botSize int64
}

// Relay is what the API knows about it. Without a URL, there is none.
type Relay struct {
	URL    string
	Secret relay.Secret
	// Monthly is how many bytes an organization may use in a month, or 0.
	Monthly int64
	// NoScreens asks hosts not to send their screens through it.
	NoScreens bool
}

// SetWikiSize says how many bytes a wiki can have, with all its revisions, or 0. Call it before anything else.
func (s *Service) SetWikiSize(most int64) { s.wikiSize = most }

func New(s *store.Store, sign Signer, url, provider string, relay Relay) *Service {
	return &Service{store: s, signer: sign, url: url, provider: provider, role: roleOf, relay: relay}
}

// Who asks: a device that has proven its key, of a person who has signed in there.
type Who struct {
	Person, Device string
	// Key has the bytes of the public key, of which Device is the thumbprint.
	Key string
	// directory is set if it is no person but the directory of the company, see Directed.
	directory bool
}

func fail(c api.Code, format string, args ...any) error {
	return &api.Error{Code: c, Message: fmt.Sprintf(format, args...)}
}

var (
	errSignedOut = fail(api.CodeSignedOut, "Sign in again.")
	errNotFound  = fail(api.CodeNotFound, "There is no such thing, or you may not see it.")
	errForbidden = fail(api.CodeForbidden, "Your role in the organization does not allow this.")
	errLastOwner = fail(api.CodeLastOwner, "An organization needs an Owner. Make somebody else an Owner first.")
	errInvite    = fail(api.CodeNotFound, "This invitation does not exist, was used, or is too old. Ask for a new one.")
)

func one(tag interface{ RowsAffected() int64 }, err error) error {
	if err == nil && tag.RowsAffected() == 0 {
		return errNotFound
	}
	return err
}

func missing(err, instead error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return instead
	}
	return err
}

// email is what an address is compared as. Only ASCII letters are folded: some others look the same after folding, and
// belong to somebody else.
func email(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, strings.TrimSpace(s))
}

func validEmail(s string) bool {
	name, host, ok := strings.Cut(s, "@")
	return ok && name != "" && host != "" && len(s) <= maxEmail && !strings.ContainsAny(s, " \t\r\n<>\"',;") && !strings.Contains(host, "@") && login.Line(s) == s
}

func unregistered(address string) error {
	if address = login.Line(address); address == "" {
		return fail(api.CodeForbidden, "Your account gives no email address, so it cannot have been invited to this server.")
	}
	return fail(api.CodeForbidden, "%s has not been invited to this server. Ask an Owner or Admin to invite this address.", address)
}

// Devices

// SignIn remembers the person and the device, and returns the token for it.
func (s *Service) SignIn(ctx context.Context, r login.Result) (string, error) {
	var person string
	err := s.store.In(ctx, store.Scope{Login: r.Who.Login}, func(tx pgx.Tx) error {
		var may bool
		if err := tx.QueryRow(ctx, "SELECT may_sign_in($1, $2)", r.Who.Login, r.Who.Email).Scan(&may); err != nil {
			return err
		} else if !may {
			return unregistered(r.Who.Email)
		}
		return tx.QueryRow(ctx, `INSERT INTO persons (id, login, name, email, verified) VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (login) DO UPDATE SET name = excluded.name, email = excluded.email, verified = excluded.verified, confirmed = now() RETURNING id`,
			rand.Text(), r.Who.Login, r.Who.Name, r.Who.Email, r.Who.Verified).Scan(&person)
	})
	if err != nil {
		return "", err
	}
	token := rand.Text() + rand.Text()
	err = s.store.In(ctx, store.Scope{Person: person}, func(tx pgx.Tx) error {
		// The key of a device that was revoked, or is of somebody else, cannot sign in. PostgreSQL sets xmax only for a row that
		// was there before.
		var added bool
		if err := tx.QueryRow(ctx, `INSERT INTO devices AS d (id, person, name, system, token) VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (id) DO UPDATE SET name = excluded.name, system = excluded.system, token = excluded.token, seen = now() WHERE d.revoked IS NULL RETURNING xmax = 0`,
			r.Key, person, r.Device, r.System, proof.Hash(token)).Scan(&added); err != nil || !added {
			return missing(err, errNotFound)
		}
		return noteEverywhere(ctx, tx, Who{Person: person, Device: r.Key}, entry{Event: deviceAdd, Subject: r.Device})
	})
	if errors.Is(err, errNotFound) || store.Is(err, store.Denied) {
		return "", fail(api.CodeForbidden, "This key was used before. FoxTerm needs a new one.")
	} else if err != nil {
		return "", err
	}
	return token, s.arrive(ctx, Who{Person: person, Device: r.Key})
}

// Authenticate finds out who has this token. device is the thumbprint of the key that has signed the request.
func (s *Service) Authenticate(ctx context.Context, token, device string) (Who, error) {
	w := Who{Device: device}
	var seen time.Time
	err := s.store.In(ctx, store.Scope{Token: proof.Hash(token)}, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, "SELECT person, seen FROM devices WHERE token = $1 AND id = $2 AND revoked IS NULL AND seen > $3", proof.Hash(token), device, time.Now().Add(-tokenIdle)).Scan(&w.Person, &seen)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Who{}, s.signedOut(ctx, device)
	} else if err != nil {
		return Who{}, err
	}
	if time.Since(seen) > seenEvery {
		err = s.store.In(ctx, store.Scope{Person: w.Person}, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, "UPDATE devices SET seen = now() WHERE id = $1", device)
			return err
		})
	}
	return w, err
}

// signedOut says why a device has to sign in again. It has proven its key.
func (s *Service) signedOut(ctx context.Context, device string) error {
	var revoked bool
	if err := s.store.In(ctx, store.Scope{}, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, "SELECT was_revoked($1)", device).Scan(&revoked)
	}); err != nil {
		return err
	}
	return &api.Error{Code: api.CodeSignedOut, Message: "Sign in again.", Revoked: revoked}
}

func devices(ctx context.Context, tx pgx.Tx, person, this string) ([]api.Device, error) {
	rows, err := tx.Query(ctx, "SELECT id, name, system, id = $2, added, seen FROM devices WHERE person = $1 AND revoked IS NULL ORDER BY added", person, this)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[api.Device])
}

func (s *Service) Me(ctx context.Context, w Who) (api.Me, error) {
	me := api.Me{}
	err := s.store.In(ctx, store.Scope{Person: w.Person}, func(tx pgx.Tx) (err error) {
		if err := tx.QueryRow(ctx, "SELECT id, name, email FROM persons WHERE id = $1", w.Person).Scan(&me.Person.ID, &me.Person.Name, &me.Person.Email); err != nil {
			return err
		}
		if me.Devices, err = devices(ctx, tx, w.Person, w.Device); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, "SELECT o.id, o.name, o.created, m.id, m.role FROM organizations o JOIN members m ON m.org = o.id AND m.person = $1 ORDER BY lower(o.name), o.id", w.Person)
		if err != nil {
			return err
		}
		if me.Organizations, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (o api.Organization, err error) {
			return o, r.Scan(&o.ID, &o.Name, &o.Created, &o.Member, &o.Role)
		}); err != nil {
			return err
		}
		return tx.QueryRow(ctx, "SELECT is_operator(), claimable()").Scan(&me.Operator, &me.Claimable)
	})
	return me, err
}

// RevokeDevice signs a device out for good, in all organizations of its owner.
func (s *Service) RevokeDevice(ctx context.Context, w Who, id string) error {
	return s.store.In(ctx, store.Scope{Person: w.Person}, func(tx pgx.Tx) error {
		var name string
		if err := tx.QueryRow(ctx, "UPDATE devices SET revoked = now(), token = NULL WHERE id = $1 AND person = $2 AND revoked IS NULL RETURNING name", id, w.Person).Scan(&name); err != nil {
			return missing(err, errNotFound)
		}
		if _, err := tx.Exec(ctx, "DELETE FROM hosts WHERE device = $1", id); err != nil {
			return err
		}
		// In the order of their IDs, so that two of these never wait for each other.
		rows, err := tx.Query(ctx, "SELECT id FROM organizations WHERE id IN (SELECT org FROM members WHERE person = $1) ORDER BY id FOR UPDATE", w.Person)
		if err != nil {
			return err
		}
		list, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		for _, org := range list {
			if err := revoke(ctx, tx, org, "device", id, revocation.All); err != nil {
				return err
			}
			if err := note(ctx, tx, w, org, entry{Event: deviceRevoke, Subject: name}); err != nil {
				return err
			}
		}
		return nil
	})
}

func revoke(ctx context.Context, tx pgx.Tx, org, kind, id string, generation int64) error {
	if _, err := tx.Exec(ctx, `INSERT INTO revoked AS r (org, kind, id, generation, until) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (org, kind, id) DO UPDATE SET generation = greatest(r.generation, excluded.generation), until = excluded.until`,
		org, kind, id, generation, time.Now().Add(keepRevoked)); err != nil {
		return err
	}
	return one(tx.Exec(ctx, "UPDATE organizations SET number = number + 1 WHERE id = $1", org))
}

// Revocations returns the newest list, signed. The signature is only made now, so that somebody can be removed while the
// signer is down.
func (s *Service) Revocations(ctx context.Context, w Who, org string) (revocation.Signed, error) {
	var out revocation.Signed
	l := revocation.List{Org: org, Members: map[string]int64{}}
	fresh := false
	_, err := s.enter(ctx, w, org, false, func(tx pgx.Tx, _ api.Role) error {
		var old []byte
		if err := tx.QueryRow(ctx, "SELECT epoch, number, signed, epoch = signed_epoch AND number = signed_number FROM organizations WHERE id = $1", org).Scan(&l.Epoch, &l.Number, &old, &fresh); err != nil {
			return err
		}
		if fresh {
			return json.Unmarshal(old, &out)
		}
		rows, err := tx.Query(ctx, "SELECT kind, id, generation FROM revoked WHERE org = $1 AND until > now() ORDER BY id", org)
		if err != nil {
			return err
		}
		var kind, id string
		var generation int64
		_, err = pgx.ForEachRow(rows, []any{&kind, &id, &generation}, func() error {
			if kind == "device" {
				l.Devices = append(l.Devices, id)
			} else {
				l.Members[id] = generation
			}
			return nil
		})
		return err
	})
	if err != nil || fresh {
		return out, err
	}
	if out, err = s.signer.SignRevocations(ctx, l); err != nil {
		return out, err
	}
	body, err := json.Marshal(out)
	if err != nil {
		return out, err
	}
	_, err = s.enter(ctx, w, org, false, func(tx pgx.Tx, _ api.Role) error {
		// Another request may have signed a newer one by now.
		_, err := tx.Exec(ctx, "UPDATE organizations SET signed = $2, signed_epoch = $3, signed_number = $4 WHERE id = $1 AND (signed_epoch, signed_number) < ($3, $4)", org, body, l.Epoch, l.Number)
		return err
	})
	return out, err
}

// Organizations

// enter is the way to everything in an organization. It says which role the person has there. With lock, nobody else
// changes its members meanwhile.
func (s *Service) enter(ctx context.Context, w Who, org string, lock bool, fn func(tx pgx.Tx, role api.Role) error) (member string, err error) {
	err = s.store.In(ctx, store.Scope{Person: w.Person, Org: org}, func(tx pgx.Tx) error {
		if lock {
			if err := tx.QueryRow(ctx, "SELECT id FROM organizations WHERE id = $1 FOR UPDATE", org).Scan(&org); err != nil {
				return missing(err, errNotFound)
			}
		}
		var role api.Role
		if member, role, err = s.role(ctx, tx, org, w.Person); err != nil {
			return err
		}
		return fn(tx, role)
	})
	return member, err
}

func roleOf(ctx context.Context, tx pgx.Tx, org, person string) (member string, role api.Role, err error) {
	err = tx.QueryRow(ctx, "SELECT id, role FROM members WHERE org = $1 AND person = $2", org, person).Scan(&member, &role)
	return member, role, missing(err, errNotFound)
}

// manages says whether somebody may invite, change, or remove a member with another role.
func manages(role, other api.Role) bool {
	return role == api.Owner || role == api.Admin && other == api.Member
}

// Claim makes the first operator, with the code from the log of the server.
func (s *Service) Claim(ctx context.Context, w Who, code string) error {
	return s.store.In(ctx, store.Scope{Person: w.Person}, func(tx pgx.Tx) error {
		var ok bool
		if err := tx.QueryRow(ctx, "SELECT claim_operator($1)", proof.Hash(strings.TrimSpace(code))).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return fail(api.CodeForbidden, "This code is wrong, or was used. The server writes a new one to its log when it starts, as long as nobody has used one.")
		}
		return nil
	})
}

// NewClaimCode returns a code for the first operator, or nothing if there is one.
func (s *Service) NewClaimCode(ctx context.Context) (string, error) {
	code := rand.Text()
	ok := false
	err := s.store.In(ctx, store.Scope{}, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, "SELECT set_claim_code($1)", proof.Hash(code)).Scan(&ok)
	})
	if err != nil || !ok {
		return "", err
	}
	return code, nil
}

func (s *Service) operator(ctx context.Context, tx pgx.Tx) error {
	var ok bool
	if err := tx.QueryRow(ctx, "SELECT is_operator()").Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return fail(api.CodeForbidden, "Only an operator of this server can do this.")
	}
	return nil
}

// All lists the organizations of the server for an operator, without who is in them. After a restore, it has their Owners.
func (s *Service) All(ctx context.Context, w Who) (out []api.Organization, err error) {
	err = s.store.In(ctx, store.Scope{Person: w.Person}, func(tx pgx.Tx) error {
		if err := s.operator(ctx, tx); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT id, name, created, review, confirm, (SELECT coalesce(sum(u.bytes), 0)::bigint FROM relay_usage u WHERE u.org = organizations.id AND u.day >= date_trunc('month', now() AT TIME ZONE 'UTC')::date)
			FROM organizations ORDER BY lower(name), id`)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (o api.Organization, err error) {
			var review, confirm bool
			o.RelayLimit = s.relay.Monthly
			if err = r.Scan(&o.ID, &o.Name, &o.Created, &review, &confirm, &o.Relayed); confirm {
				o.Restored = &api.Restored{Reviewed: !review}
			}
			return o, err
		})
		if err != nil {
			return err
		}
		for _, o := range out {
			if o.Restored == nil {
				continue
			}
			rows, err := tx.Query(ctx, "SELECT name, email FROM restored_owners($1)", o.ID)
			if err != nil {
				return err
			}
			if o.Restored.Owners, err = pgx.CollectRows(rows, pgx.RowToStructByPos[api.OwnerInfo]); err != nil {
				return err
			}
		}
		return nil
	})
	return out, err
}

// Confirm says that an operator knows the Owners after a restore, once one of them has looked at the members.
func (s *Service) Confirm(ctx context.Context, w Who, org string) error {
	return s.store.In(ctx, store.Scope{Person: w.Person}, func(tx pgx.Tx) error {
		if err := s.operator(ctx, tx); err != nil {
			return err
		}
		var ok bool
		if err := tx.QueryRow(ctx, "SELECT confirm_owners($1)", org).Scan(&ok); err != nil {
			return err
		} else if !ok {
			return fail(api.CodeConflict, "There is nothing to confirm, or an Owner has to look at the members first.")
		}
		return note(ctx, tx, w, org, entry{Event: restoreConfirm})
	})
}

// Create makes an organization, and an invitation for its first Owner.
func (s *Service) Create(ctx context.Context, w Who, n api.NewOrganization) (api.Invitation, error) {
	name := login.Line(n.Name)
	if name == "" {
		return api.Invitation{}, fail(api.CodeInvalid, "The organization needs a name.")
	}
	org := rand.Text()
	scope := store.Scope{Person: w.Person, Org: org}
	if err := s.store.In(ctx, scope, func(tx pgx.Tx) error { return s.operator(ctx, tx) }); err != nil {
		return api.Invitation{}, err
	}
	if !validEmail(email(n.Owner)) { // before there is a key
		return api.Invitation{}, errEmail
	}
	root, err := s.signer.CreateOrg(ctx, org)
	if err != nil {
		return api.Invitation{}, err
	}
	var inv api.Invitation
	err = s.store.In(ctx, scope, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "INSERT INTO organizations (id, name, root) VALUES ($1, $2, $3)", org, name, root); err != nil {
			return err
		}
		if err := note(ctx, tx, w, org, entry{Event: orgCreate, Subject: name}); err != nil {
			return err
		}
		inv, err = s.invite(ctx, tx, w, org, api.InviteRequest{Email: n.Owner, Role: api.Owner})
		return err
	})
	return inv, err
}

// Appoint invites an Owner again, as long as nobody has joined.
func (s *Service) Appoint(ctx context.Context, w Who, org, address string) (inv api.Invitation, err error) {
	err = s.store.In(ctx, store.Scope{Person: w.Person, Org: org}, func(tx pgx.Tx) error {
		if err := s.operator(ctx, tx); err != nil {
			return err
		}
		members := fail(api.CodeForbidden, "This organization has members, so its Owners invite others.")
		// The policies of the database also let members write invitations, and an operator can be one, without any other right.
		var ok bool
		if err := tx.QueryRow(ctx, "SELECT appoints($1)", org).Scan(&ok); err != nil {
			return err
		} else if !ok {
			return members
		}
		if err := cancel(ctx, tx, w, org, "true", nil); err != nil {
			return err
		}
		inv, err = s.invite(ctx, tx, w, org, api.InviteRequest{Email: address, Role: api.Owner})
		if store.Is(err, store.Denied) {
			return members // somebody has joined just now
		}
		return err
	})
	return inv, err
}

var errEmail = fail(api.CodeInvalid, "This is not an email address.")

func (s *Service) invite(ctx context.Context, tx pgx.Tx, by Who, org string, r api.InviteRequest) (api.Invitation, error) {
	address := email(r.Email)
	if !validEmail(address) {
		return api.Invitation{}, errEmail
	}
	if !r.Role.Valid() {
		return api.Invitation{}, fail(api.CodeInvalid, "There is no such role.")
	}
	secret := rand.Text() + rand.Text()
	inv := api.Invitation{ID: rand.Text(), Org: org, Email: address, Role: r.Role, Expires: time.Now().Add(inviteTime).UTC().Truncate(time.Second), Link: s.url + api.PathInvite + "#" + secret}
	_, err := tx.Exec(ctx, "INSERT INTO invitations (id, org, email, role, secret, expires, inviter) VALUES ($1, $2, $3, $4, $5, $6, $7)", inv.ID, org, address, r.Role, proof.Hash(secret), inv.Expires, by.Person)
	if err != nil {
		return api.Invitation{}, err
	}
	return inv, note(ctx, tx, by, org, entry{Event: invitationCreate, Subject: address, Role: string(r.Role)})
}

// Details is what the members of an organization know about each other.
func (s *Service) Details(ctx context.Context, w Who, org string) (d api.OrganizationDetails, err error) {
	d.Member, err = s.enter(ctx, w, org, false, func(tx pgx.Tx, role api.Role) error {
		d.Role = role
		if err := tx.QueryRow(ctx, "SELECT id, name, created, review, confirm FROM organizations WHERE id = $1", org).Scan(&d.ID, &d.Name, &d.Created, &d.Review, &d.Confirm); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT m.id, p.id, p.name, p.email, m.role, m.joined, count(d.id), coalesce(max(d.added), 'epoch') FROM members m JOIN persons p ON p.id = m.person
			LEFT JOIN devices d ON d.person = p.id AND d.revoked IS NULL WHERE m.org = $1 GROUP BY m.id, p.id ORDER BY lower(p.name), m.id`, org)
		if err != nil {
			return err
		}
		if d.List, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (m api.MemberInfo, err error) {
			err = r.Scan(&m.ID, &m.Person, &m.Name, &m.Email, &m.Role, &m.Joined, &m.Devices, &m.NewestDevice)
			if m.Devices == 0 {
				m.NewestDevice = time.Time{}
			}
			return m, err
		}); err != nil {
			return err
		}
		if d.Groups, err = groups(ctx, tx, org, ""); err != nil {
			return err
		}
		if d.Policy, err = policy(ctx, tx, org); err != nil || role == api.Member {
			return err
		}
		rows, err = tx.Query(ctx, `SELECT i.id, i.org, i.email, i.role, i.expires, p.name, p.email FROM invitations i LEFT JOIN persons p ON p.id = i.waiting
			WHERE i.org = $1 AND (i.expires > now() OR i.waiting IS NOT NULL) ORDER BY i.created`, org)
		if err != nil {
			return err
		}
		d.Invitations, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (i api.Invitation, err error) {
			var name, email *string
			if err = r.Scan(&i.ID, &i.Org, &i.Email, &i.Role, &i.Expires, &name, &email); err == nil && name != nil {
				i.Waiting = &api.Waiting{Name: *name, Email: *email, Provider: s.provider}
			}
			return i, err
		})
		if err != nil {
			return err
		}
		more, err := s.arrived(ctx, tx, org)
		d.Invitations = append(d.Invitations, more...)
		return err
	})
	d.Members = len(d.List)
	return d, err
}

func (s *Service) Delete(ctx context.Context, w Who, org string) error {
	_, err := s.enter(ctx, w, org, true, func(tx pgx.Tx, role api.Role) error {
		if role != api.Owner {
			return errForbidden
		}
		return one(tx.Exec(ctx, "DELETE FROM organizations WHERE id = $1", org))
	})
	return err
}

// Reviewed says that an Owner has looked at the members after a backup was restored.
func (s *Service) Reviewed(ctx context.Context, w Who, org string) error {
	_, err := s.enter(ctx, w, org, true, func(tx pgx.Tx, role api.Role) error {
		if role != api.Owner {
			return errForbidden
		}
		tag, err := tx.Exec(ctx, "UPDATE organizations SET review = false WHERE id = $1 AND review", org)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		return note(ctx, tx, w, org, entry{Event: restoreReview})
	})
	return err
}

// Invitations

func (s *Service) Invite(ctx context.Context, w Who, org string, r api.InviteRequest) (inv api.Invitation, err error) {
	_, err = s.enter(ctx, w, org, false, func(tx pgx.Tx, role api.Role) error {
		if !manages(role, r.Role) {
			return errForbidden
		}
		inv, err = s.invite(ctx, tx, w, org, r)
		return err
	})
	return inv, err
}

// managed finds an invitation that this role may decide about.
func managed(ctx context.Context, tx pgx.Tx, org, id string, role api.Role) (i invitation, err error) {
	if role == api.Member {
		return i, errForbidden
	}
	err = tx.QueryRow(ctx, "SELECT email, role, waiting FROM invitations WHERE org = $1 AND id = $2", org, id).Scan(&i.email, &i.role, &i.waiting)
	if err != nil {
		return i, missing(err, errNotFound)
	}
	if !manages(role, i.role) {
		return i, errForbidden
	}
	return i, nil
}

// Cancel takes an invitation back, or refuses who waits.
func (s *Service) Cancel(ctx context.Context, w Who, org, id string) error {
	_, err := s.enter(ctx, w, org, false, func(tx pgx.Tx, role api.Role) error {
		i, err := managed(ctx, tx, org, id, role)
		if errors.Is(err, errNotFound) {
			return refuse(ctx, tx, w, org, id)
		} else if err != nil {
			return err
		}
		if err := one(tx.Exec(ctx, "DELETE FROM invitations WHERE org = $1 AND id = $2", org, id)); err != nil {
			return err
		}
		e := entry{Event: invitationCancel, Subject: i.email, Role: string(i.role)}
		if i.waiting != nil {
			e.Event = invitationRefuse
		}
		return note(ctx, tx, w, org, e)
	})
	return err
}

// Approve lets in who has opened an invitation without a verified address, or whose unverified address the directory knows.
func (s *Service) Approve(ctx context.Context, w Who, org, id string) error {
	_, err := s.enter(ctx, w, org, true, func(tx pgx.Tx, role api.Role) error {
		i, err := managed(ctx, tx, org, id, role)
		if errors.Is(err, errNotFound) {
			return admit(ctx, tx, w, org, id, role)
		} else if err != nil {
			return err
		}
		if i.waiting == nil {
			return fail(api.CodeConflict, "Nobody has opened this invitation yet.")
		}
		if err := note(ctx, tx, w, org, entry{Event: invitationAccept, Subject: i.email, Role: string(i.role), People: []string{*i.waiting}}); err != nil {
			return err
		}
		if err := join(ctx, tx, w, org, *i.waiting, i.role); err != nil {
			return err
		}
		if _, err := connect(ctx, tx, w, org, link{person: *i.waiting, again: true, joined: true}); err != nil {
			return err
		}
		return one(tx.Exec(ctx, "DELETE FROM invitations WHERE org = $1 AND id = $2", org, id))
	})
	return err
}

func join(ctx context.Context, tx pgx.Tx, w Who, org, person string, role api.Role) error {
	_, err := tx.Exec(ctx, "INSERT INTO members (id, org, person, role) VALUES ($1, $2, $3, $4)", rand.Text(), org, person, role)
	if store.Is(err, store.Duplicate) {
		return fail(api.CodeConflict, "This person is in the organization already.")
	} else if err != nil {
		return err
	}
	var name string
	if err := tx.QueryRow(ctx, "SELECT name FROM persons WHERE id = $1", person).Scan(&name); err != nil {
		return err
	}
	return note(ctx, tx, w, org, entry{Event: memberJoin, Subject: name, Role: string(role), People: []string{person}})
}

type invitation struct {
	id, org, name, email string
	role                 api.Role
	waiting              *string
	expires              time.Time
}

// opened runs fn with the invitation that the secret belongs to.
func (s *Service) opened(ctx context.Context, w Who, secret string, fn func(pgx.Tx, invitation) error) error {
	// People paste the whole link.
	if _, after, ok := strings.Cut(secret, "#"); ok {
		secret = after
	}
	return s.invitation(ctx, w, proof.Hash(strings.TrimSpace(secret)), fn)
}

// invitation is opened for who knows the hash of the secret.
func (s *Service) invitation(ctx context.Context, w Who, hash string, fn func(pgx.Tx, invitation) error) error {
	return s.store.In(ctx, store.Scope{Person: w.Person, Invitation: hash}, func(tx pgx.Tx) error {
		var i invitation
		err := tx.QueryRow(ctx, "SELECT i.id, i.org, o.name, i.email, i.role, i.waiting, i.expires FROM invitations i JOIN organizations o ON o.id = i.org WHERE i.secret = $1 AND i.expires > now()", hash).
			Scan(&i.id, &i.org, &i.name, &i.email, &i.role, &i.waiting, &i.expires)
		if err != nil {
			return missing(err, errInvite)
		}
		return fn(tx, i)
	})
}

func (s *Service) Look(ctx context.Context, w Who, secret string) (out api.InvitationInfo, err error) {
	err = s.opened(ctx, w, secret, func(_ pgx.Tx, i invitation) error {
		out = api.InvitationInfo{Organization: i.name, Role: i.role, Expires: i.expires}
		return nil
	})
	return out, err
}

func (s *Service) Accept(ctx context.Context, w Who, secret string) (out api.Accepted, err error) {
	err = s.opened(ctx, w, secret, func(tx pgx.Tx, i invitation) error {
		out, err = accept(ctx, tx, w, i)
		return err
	})
	return out, err
}

// invited takes the invitations for the address of who has just signed in, as if they had opened each link.
func (s *Service) invited(ctx context.Context, w Who) error {
	var hashes []string
	if err := s.store.In(ctx, store.Scope{Person: w.Person}, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, "SELECT my_invitations()")
		if err != nil {
			return err
		}
		hashes, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	}); err != nil {
		return err
	}
	for _, hash := range hashes {
		err := s.invitation(ctx, w, hash, func(tx pgx.Tx, i invitation) error {
			var verified, in bool
			if err := tx.QueryRow(ctx, "SELECT verified, EXISTS (SELECT FROM members WHERE org = $2 AND person = $1) FROM persons WHERE id = $1", w.Person, i.org).Scan(&verified, &in); err != nil {
				return err
			}
			if !in {
				_, err := accept(ctx, tx, w, i)
				return err
			} else if !verified {
				return nil
			}
			// Invited twice, or in another way meanwhile: there is nothing left to join.
			if err := note(ctx, tx, w, i.org, entry{Event: invitationCancel, Subject: i.email, Role: string(i.role)}); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, "DELETE FROM invitations WHERE id = $1", i.id)
			return err
		})
		// As in arrive: none of this is a reason not to sign in.
		if _, refused := errors.AsType[*api.Error](err); err != nil && !refused && !store.Is(err, store.Denied) {
			return err
		}
	}
	return nil
}

func accept(ctx context.Context, tx pgx.Tx, w Who, i invitation) (out api.Accepted, err error) {
	err = func() error {
		var address string
		var verified bool
		if err := tx.QueryRow(ctx, "SELECT email, verified FROM persons WHERE id = $1", w.Person).Scan(&address, &verified); err != nil {
			return err
		}
		switch {
		case verified && email(address) != i.email:
			return fail(api.CodeForbidden, "This invitation is for another email address than the one that you have signed in with.")
		case verified:
			out.Organization = i.org
			if err := join(ctx, tx, w, i.org, w.Person, i.role); err != nil {
				return err
			}
			if _, err := connect(ctx, tx, w, i.org, link{person: w.Person, again: true, joined: true}); err != nil {
				return err
			}
			// Two devices at once: the second one finds nothing to delete, and joins nothing.
			return one(tx.Exec(ctx, "DELETE FROM invitations WHERE id = $1", i.id))
		case i.waiting != nil && *i.waiting != w.Person:
			return errInvite
		}
		var in bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM members WHERE org = $1 AND person = $2)", i.org, w.Person).Scan(&in); err != nil {
			return err
		}
		if in {
			return fail(api.CodeConflict, "You are in this organization already.")
		}
		out.Waiting = true
		if i.waiting != nil {
			return nil
		}
		if err := one(tx.Exec(ctx, "UPDATE invitations SET waiting = $2 WHERE id = $1", i.id, w.Person)); err != nil {
			return errInvite // somebody else was faster
		}
		return nil
	}()
	return out, err
}

// Members

func (s *Service) otherOwner(ctx context.Context, tx pgx.Tx, org, member string) error {
	var ok bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM members WHERE org = $1 AND role = 'owner' AND id <> $2)", org, member).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return errLastOwner
	}
	return nil
}

func (s *Service) SetRole(ctx context.Context, w Who, org, member string, to api.Role) error {
	if !to.Valid() {
		return fail(api.CodeInvalid, "There is no such role.")
	}
	_, err := s.enter(ctx, w, org, true, func(tx pgx.Tx, role api.Role) error {
		if role != api.Owner {
			return errForbidden
		}
		person, name, old, err := find(ctx, tx, org, member)
		if err != nil || old == to {
			return err
		}
		if to != api.Owner {
			if err := s.otherOwner(ctx, tx, org, member); err != nil {
				return err
			}
			if err := uninvite(ctx, tx, w, org, person); err != nil {
				return err
			}
		}
		if err := one(tx.Exec(ctx, "UPDATE members SET role = $3 WHERE org = $1 AND id = $2", org, member, to)); err != nil {
			return err
		}
		return note(ctx, tx, w, org, entry{Event: memberRole, Subject: name, Role: string(to), Result: "was " + string(old), People: []string{person}})
	})
	return err
}

func find(ctx context.Context, tx pgx.Tx, org, member string) (person, name string, role api.Role, err error) {
	err = tx.QueryRow(ctx, "SELECT m.person, p.name, m.role FROM members m JOIN persons p ON p.id = m.person WHERE m.org = $1 AND m.id = $2", org, member).Scan(&person, &name, &role)
	return person, name, role, missing(err, errNotFound)
}

// uninvite cancels what somebody has invited others with, or they could come back with another account.
func uninvite(ctx context.Context, tx pgx.Tx, w Who, org, person string) error {
	return cancel(ctx, tx, w, org, "inviter = $2", person)
}

// cancel removes the invitations of an organization for which where is true, with arg as $2 if it has one.
func cancel(ctx context.Context, tx pgx.Tx, w Who, org, where string, arg any) error {
	args := []any{org}
	if arg != nil {
		args = append(args, arg)
	}
	rows, err := tx.Query(ctx, "DELETE FROM invitations WHERE org = $1 AND "+where+" RETURNING email, role", args...)
	if err != nil {
		return err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (i invitation, err error) { return i, r.Scan(&i.email, &i.role) })
	if err != nil {
		return err
	}
	for _, i := range list {
		if err := note(ctx, tx, w, org, entry{Event: invitationCancel, Subject: i.email, Role: string(i.role)}); err != nil {
			return err
		}
	}
	return nil
}

// Remove takes somebody out, with all of their devices. Everybody can remove themselves.
func (s *Service) Remove(ctx context.Context, w Who, org, member string) error {
	_, err := s.enter(ctx, w, org, true, func(tx pgx.Tx, role api.Role) error {
		person, name, other, err := find(ctx, tx, org, member)
		if err != nil {
			return err
		}
		if person != w.Person && !manages(role, other) {
			return errForbidden
		}
		if other == api.Owner {
			if err := s.otherOwner(ctx, tx, org, member); err != nil {
				return err
			}
		}
		return remove(ctx, tx, w, org, member, person, name, other)
	})
	return err
}

func remove(ctx context.Context, tx pgx.Tx, w Who, org, member, person, name string, role api.Role) error {
	if err := uninvite(ctx, tx, w, org, person); err != nil {
		return err
	}
	// And what they were invited with themselves, or they would be back at once.
	if err := cancel(ctx, tx, w, org, "(waiting = $2 OR folded(email) = (SELECT folded(p.email) FROM persons p WHERE p.id = $2 AND p.verified))", person); err != nil {
		return err
	}
	if err := revoke(ctx, tx, org, "member", member, revocation.All); err != nil {
		return err
	}
	e := entry{Event: memberRemove, Subject: name, Role: string(role), People: []string{person}, Gone: member, GonePerson: person}
	if person == w.Person {
		e.Event = memberLeave
	}
	// Before they are out, because only a member writes into the log.
	if err := note(ctx, tx, w, org, e); err != nil {
		return err
	}
	return one(tx.Exec(ctx, "DELETE FROM members WHERE org = $1 AND id = $2", org, member))
}

// Devices of a member, for those who decide about them.
func (s *Service) Devices(ctx context.Context, w Who, org, member string) (out []api.Device, err error) {
	_, err = s.enter(ctx, w, org, false, func(tx pgx.Tx, role api.Role) error {
		var person string
		if err := tx.QueryRow(ctx, "SELECT person FROM members WHERE org = $1 AND id = $2", org, member).Scan(&person); err != nil {
			return missing(err, errNotFound)
		}
		if role == api.Member && person != w.Person {
			return errForbidden
		}
		out, err = devices(ctx, tx, person, w.Device)
		return err
	})
	return out, err
}
