// Package guests keeps what the owner shares with members of organizations, and what this computer knows about those
// organizations.
//
// The two are in separate files. What a server sends only changes the second, which can only take access away. Only the app
// window changes the first. Nothing here can be reached over MCP or the control socket.
package guests

import (
	"bytes"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"foxterm/internal/domain/access"
	"foxterm/internal/domain/store"
	"foxterm/protocol/cert"
	"foxterm/protocol/proof"
	"foxterm/protocol/revocation"
)

type Config struct {
	// Grants is what the owner shares, and Known the organizations. Their contents must survive a loss of power.
	Grants, Known store.File
	// Met has the devices of guests that have been here. Losing it does no harm.
	Met store.File
	// Internet has who may connect over the internet, see internet.go. Without it, nobody can.
	Internet store.File
	// Screens has who may see the screen, see screens.go. Without it, nobody can.
	Screens store.File
	// Homes has which organization each project belongs to, see homes.go. Losing it does no harm.
	Homes store.File
	Now   func() time.Time
	// OnChange is called when somebody may have lost or got access. The caller holds no lock.
	OnChange func()
}

type Store struct {
	cfg Config

	mu       sync.Mutex
	grants   access.Grants
	known    []organization
	met      []met
	internet internet
	screens  []access.ScreenGrant
	homes    []Home
	// Set when a change counts that could not be written, so that it is tried again.
	grantsUnsaved, knownUnsaved, internetUnsaved, screensUnsaved bool
}

// organization is one that the user belongs to, as a server has said.
type organization struct {
	Account string            `json:"account"`
	Org     string            `json:"org"`
	Root    []byte            `json:"root"`
	Revoked revocation.Signed `json:"revoked"`
	// Before has whoever was out before the server was restored from a backup, which its list may not have anymore. Nobody
	// comes back with the same ID, so it stays.
	Before revocation.List `json:"before,omitzero"`
	// Owed are the lists that the server has lost then, see Owed.
	Owed []revocation.Signed `json:"owed,omitempty"`
	// Suspended means that the organization has a key that the user has not accepted yet. Then the old one is good for
	// nothing: it may have been replaced because somebody else has it.
	Suspended bool `json:"suspended,omitempty"`
	// Policy and People come from the server, see Tell.
	Policy access.Policy     `json:"policy,omitzero"`
	People map[string]string `json:"people,omitempty"`

	root *x509.Certificate
	list revocation.List
}

func (o *organization) revokes(v Visitor) bool {
	return o.list.Revokes(v.Member, v.Generation, v.Device) || o.Before.Revokes(v.Member, v.Generation, v.Device)
}

// adds reports whether a list has somebody who is not out yet.
func (o *organization) adds(l revocation.List) bool {
	for id, generation := range l.Members {
		if max(o.list.Members[id], o.Before.Members[id]) < generation {
			return true
		}
	}
	return slices.ContainsFunc(l.Devices, func(d string) bool {
		return !slices.Contains(o.list.Devices, d) && !slices.Contains(o.Before.Devices, d)
	})
}

func (o *organization) is(account, org string) bool { return o.Account == account && o.Org == org }

// open reads the root and the list, which must be signed by it.
func (o *organization) open() error {
	root, err := x509.ParseCertificate(o.Root)
	if err != nil {
		return err
	}
	key, ok := root.PublicKey.(ed25519.PublicKey)
	if !ok || !root.IsCA || root.Subject.CommonName != o.Org || root.CheckSignatureFrom(root) != nil {
		return errors.New("this is not the key of the organization")
	}
	list, err := revocation.Open(key, o.Org, o.Revoked)
	if err != nil {
		return err
	}
	o.root, o.list = root, list
	return nil
}

// Open reads both files. There is no safe guess for one that cannot be read, so then there are no guests at all.
func Open(cfg Config) (*Store, error) {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.OnChange == nil {
		cfg.OnChange = func() {}
	}
	s := &Store{cfg: cfg}
	if err := read(cfg.Grants, &s.grants); err != nil {
		return nil, fmt.Errorf("the list of what is shared is corrupt: %w", err)
	}
	if err := read(cfg.Known, &s.known); err != nil {
		return nil, fmt.Errorf("the list of organizations is corrupt: %w", err)
	}
	for i := range s.known {
		if err := s.known[i].open(); err != nil {
			return nil, fmt.Errorf("the list of organizations is corrupt: %w", err)
		}
	}
	if err := errors.Join(s.loadInternet(), s.loadScreens()); err != nil {
		return nil, err
	}
	if read(cfg.Met, &s.met) != nil {
		s.met = nil // the owner hears about everyone once more
	}
	s.loadHomes()
	return s, nil
}

func read(f store.File, out any) error {
	body, err := f.Read()
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	return json.Unmarshal(body, out)
}

func write(f store.File, v any) error {
	body, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return f.Write(body)
}

// Learn takes the root and the list of an organization from its server. statement is what the old key says about a new one,
// or nil. Whoever was removed once stays out, whatever a later list says, and an older list can only add to them. A new key that the old one does not vouch for is refused with cert.ErrNewKey, and nobody
// gets in until Trust.
func (s *Store) Learn(account, org string, root, statement []byte, list revocation.Signed) error {
	next := organization{Account: account, Org: org, Root: root, Revoked: list}
	if account == "" || org == "" {
		return errors.New("an organization needs an account and an ID")
	}
	if err := next.open(); err != nil {
		return err
	}
	s.mu.Lock()
	i := slices.IndexFunc(s.known, func(o organization) bool { return o.is(account, org) })
	err := s.learnLocked(i, next, statement)
	suspended := false
	if errors.Is(err, cert.ErrNewKey) && !s.known[i].Suspended {
		all := slices.Clone(s.known)
		all[i].Suspended = true
		suspended = true
		if e := s.keepLocked(all); e != nil {
			err = e
		}
	}
	counts := err == nil || suspended || s.knownUnsaved
	s.mu.Unlock()
	if errors.Is(err, errSame) {
		return nil
	}
	if counts {
		s.cfg.OnChange()
	}
	return err
}

var errSame = errors.New("nothing new")

func (s *Store) learnLocked(i int, next organization, statement []byte) error {
	all := slices.Clone(s.known)
	if i < 0 {
		return s.keepLocked(append(all, next))
	}
	old := all[i]
	if !bytes.Equal(old.Root, next.Root) {
		var said *x509.Certificate
		if len(statement) > 0 {
			var err error
			if said, err = x509.ParseCertificate(statement); err != nil {
				return cert.ErrNewKey
			}
		}
		if err := cert.Follow(old.root, next.root, said, s.cfg.Now()); err != nil {
			return err
		}
		// Under the new key, the list must not be older either: that would let somebody back in.
		if old.list.Newer(next.list) {
			return errors.New("the organization has a new key, but an older list of removed members")
		}
	} else if !next.list.Newer(old.list) {
		back := old.Suspended && !old.list.Newer(next.list) // the server has the old key after all
		more := old.adds(next.list)
		if !back && !more && !s.knownUnsaved {
			return errSame
		}
		if back {
			old.Suspended = false
		}
		if more { // a database that was put back without the command for it counts from an older number
			old.Before = both(old.Before, next.list)
		}
		all[i] = old
		return s.keepLocked(all)
	}
	// Nobody comes back: a member who is invited again has another ID, and a device another key.
	next.Before, next.Owed = both(old.Before, old.list), old.Owed
	next.Policy, next.People = old.Policy, old.People
	if next.list.Epoch != old.list.Epoch {
		next.Owed = append(slices.Clone(old.Owed), old.Revoked)
		next.Owed = next.Owed[max(0, len(next.Owed)-maxOwed):]
	}
	all[i] = next
	return s.keepLocked(all)
}

// maxOwed is for a server that is restored again and again.
const maxOwed = 8

func both(a, b revocation.List) revocation.List {
	out := revocation.List{Members: map[string]int64{}, Devices: slices.Concat(a.Devices, b.Devices)}
	for _, l := range []revocation.List{a, b} {
		for id, generation := range l.Members {
			out.Members[id] = max(out.Members[id], generation)
		}
	}
	slices.Sort(out.Devices)
	out.Devices = slices.Compact(out.Devices)
	return out
}

// Trust takes a new key that the old one does not vouch for, once the user has compared its fingerprint. What is shared stays.
func (s *Store) Trust(account, org string, root []byte, list revocation.Signed) error {
	next := organization{Account: account, Org: org, Root: root, Revoked: list}
	if err := next.open(); err != nil {
		return err
	}
	s.mu.Lock()
	all := slices.Clone(s.known)
	i := slices.IndexFunc(all, func(o organization) bool { return o.is(account, org) })
	err := ErrUnknown
	if i >= 0 {
		// Whoever has the old key can have signed the old list, but it can only take access away.
		next.Before = both(all[i].Before, all[i].list)
		next.Policy, next.People = all[i].Policy, all[i].People
		all[i] = next
		err = s.keepLocked(all)
	}
	s.mu.Unlock()
	if err == nil {
		s.cfg.OnChange()
	}
	return err
}

// Tell takes what else the server says about an organization: its policy, and what its members are called, by ID. Neither can
// give access. Without a server that says so, the policy is the last one.
func (s *Store) Tell(account, org string, p access.Policy, people map[string]string) error {
	clean := make(map[string]string, len(people))
	for id, name := range people {
		clean[id] = access.CleanName(name)
	}
	s.mu.Lock()
	all := slices.Clone(s.known)
	i := slices.IndexFunc(all, func(o organization) bool { return o.is(account, org) })
	if i < 0 {
		s.mu.Unlock()
		return ErrUnknown
	}
	policy := all[i].Policy != p
	if !policy && maps.Equal(all[i].People, clean) && !s.knownUnsaved {
		s.mu.Unlock()
		return nil
	}
	all[i].Policy, all[i].People = p, clean
	err := s.keepLocked(all)
	s.mu.Unlock()
	if policy {
		s.cfg.OnChange()
	}
	return err
}

// Policy returns the one of an organization.
func (s *Store) Policy(account, org string) access.Policy {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.policyLocked(account, org)
}

func (s *Store) policyLocked(account, org string) access.Policy {
	for _, o := range s.known {
		if o.is(account, org) {
			return o.Policy
		}
	}
	return access.Policy{}
}

// AgentsConfirm reports whether a project is shared in an organization that wants agents to ask before they send there.
// Unlike for guests, the folder does not matter: an agent could move the project away and back.
func (s *Store) AgentsConfirm(project string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.ContainsFunc(s.grants, func(g access.Grant) bool {
		return g.Project == project && s.policyLocked(g.Account, g.Org).ConfirmAgents && s.countsLocked(g)
	})
}

// countsLocked reports whether a grant still gives something.
func (s *Store) countsLocked(g access.Grant) bool {
	return g.Under(s.policyLocked(g.Account, g.Org)).Check(s.cfg.Now()) == nil
}

// Owed returns the lists that the server of an organization has lost in a restore, and Paid is called once it has them again.
func (s *Store) Owed(account, org string) []revocation.Signed {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, o := range s.known {
		if o.is(account, org) {
			return slices.Clone(o.Owed)
		}
	}
	return nil
}

func (s *Store) Paid(account, org string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	all := slices.Clone(s.known)
	for i := range all {
		if all[i].is(account, org) && len(all[i].Owed) > 0 {
			all[i].Owed = nil
			return s.keepLocked(all)
		}
	}
	return nil
}

// keepLocked counts also if it cannot be written: what a server says can only take access away, and a full disk must not
// let somebody stay.
func (s *Store) keepLocked(next []organization) error {
	s.known = next
	err := write(s.cfg.Known, next)
	s.knownUnsaved = err != nil
	return err
}

// Version returns the epoch and number of the newest list of an organization, or zeros if it is not known.
func (s *Store) Version(account, org string) (epoch, number int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, o := range s.known {
		if o.is(account, org) {
			return o.list.Epoch, o.list.Number
		}
	}
	return 0, 0
}

// Forget ends everything with the organizations of an account that keep does not have, such as after signing out.
func (s *Store) Forget(account string, keep ...string) error {
	gone := func(a, org string) bool { return a == account && !slices.Contains(keep, org) }
	// The grants go first: without them, the rest gives no access. Each counts also if it cannot be written.
	// What is left on the disk then is taken by Only.
	failed := errors.Join(
		s.Take(func(g access.Grant) bool { return gone(g.Account, g.Org) }),
		s.TakeScreen(func(g access.ScreenGrant) bool { return gone(g.Account, g.Org) }),
		s.forgetInternet(gone), s.forgetHomes(gone))
	s.mu.Lock()
	next := slices.DeleteFunc(slices.Clone(s.known), func(o organization) bool { return gone(o.Account, o.Org) })
	left := len(next) != len(s.known)
	var err error
	if left {
		err = s.keepLocked(next)
	}
	s.mu.Unlock()
	if left {
		s.cfg.OnChange() // the computers of the user that came in through it, see Gone
	}
	return errors.Join(failed, err)
}

// Only ends everything with other accounts than these. One can be left if the app was killed while the user signed out, and
// then nobody would hear who is removed from its organizations.
func (s *Store) Only(accounts ...string) error {
	var gone []string
	s.mu.Lock()
	for _, g := range s.grants {
		gone = append(gone, g.Account)
	}
	for _, o := range s.known {
		gone = append(gone, o.Account)
	}
	for _, g := range s.screens {
		gone = append(gone, g.Account)
	}
	for _, p := range slices.Concat(s.internet.On, s.internet.NotOwn) {
		gone = append(gone, p.Account)
	}
	for _, a := range s.internet.Approved {
		gone = append(gone, a.Account)
	}
	for _, h := range s.homes {
		gone = append(gone, h.Account)
	}
	s.mu.Unlock()
	slices.Sort(gone)
	var err error
	for _, a := range slices.Compact(gone) {
		if !slices.Contains(accounts, a) {
			err = errors.Join(err, s.Forget(a))
		}
	}
	return err
}

// Grants returns all grants, also those that are over.
func (s *Store) Grants() access.Grants {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.grants)
}

// Give shares a project, only with the organization that it belongs to. One that belongs to none does from then on. It
// replaces the grant that the guest or group has for it. It does not give Full, see GiveFull.
func (s *Store) Give(g access.Grant) error {
	if g.Role == access.Full {
		return errTypeName
	}
	return s.give(g)
}

var errTypeName = errors.New("Type the name of the person to give them full access.")

// GiveFull lets a person type in the terminals of a project. typed is the name that the owner has typed for that.
func (s *Store) GiveFull(g access.Grant, typed string) error {
	if !sameName(typed, g.Name) {
		return errTypeName
	}
	g.Role = access.Full
	return s.give(g)
}

func sameName(typed, name string) bool {
	plain := func(name string) string { return strings.ToLower(strings.Join(strings.Fields(name), " ")) }
	return plain(typed) != "" && plain(typed) == plain(access.CleanName(name))
}

var (
	errUnknownYet = errors.New("This computer does not know the organization yet. Try again once it is connected to the server.")
	errPolicy     = errors.New("The policy of the organization does not allow this. Choose something lower.")
)

func (s *Store) give(g access.Grant) error {
	now := s.cfg.Now().UTC().Truncate(time.Second)
	g.Name, g.Email, g.Created, g.Expires = access.CleanName(g.Name), access.CleanName(g.Email), now, g.Expires.UTC()
	if err := g.Check(now); err != nil {
		return err
	}
	return s.change(false, func(list access.Grants) (access.Grants, error) {
		if !slices.ContainsFunc(s.known, func(o organization) bool { return o.is(g.Account, g.Org) }) {
			return nil, errUnknownYet
		}
		home, place := s.homeLocked(g.Project), Place{g.Account, g.Org}
		if home != (Place{}) && home != place {
			return nil, errHome
		}
		left := g.Under(s.policyLocked(g.Account, g.Org))
		if left.Role != g.Role {
			return nil, errPolicy
		}
		g = left // it can end earlier
		// Before the grant, which must not be there without it.
		if err := s.setHomeLocked(g.Project, place); err != nil {
			return nil, err
		}
		return append(slices.DeleteFunc(list, g.Same), g), nil
	})
}

// Take ends the grants that match.
func (s *Store) Take(match func(access.Grant) bool) error {
	return s.change(true, func(list access.Grants) (access.Grants, error) { return slices.DeleteFunc(list, match), nil })
}

// change is on disk before it returns: a grant that was taken must not come back after a crash. If it cannot be written, only
// taking counts anyway, and the caller hears that it can come back.
func (s *Store) change(takes bool, fn func(access.Grants) (access.Grants, error)) error {
	s.mu.Lock()
	next, err := fn(slices.Clone(s.grants))
	same := err == nil && slices.Equal(next, s.grants)
	if err == nil && (!same || s.grantsUnsaved) {
		if next == nil {
			next = access.Grants{}
		}
		if err = write(s.cfg.Grants, next); err == nil || takes {
			s.grants, s.grantsUnsaved = next, err != nil
		}
	}
	s.mu.Unlock()
	if !same && (err == nil || takes) {
		s.cfg.OnChange()
	}
	return err
}

// Visitor is a guest with one of their devices, and how long the certificate that said so is good.
type Visitor struct {
	access.Guest
	Generation int64
	Groups     []string
	// Device is the thumbprint of the key.
	Device string
	Until  time.Time
}

var (
	// ErrRemoved means that a member or a device was removed, or that their groups have changed since the certificate.
	ErrRemoved = errors.New("This device is no longer let in by the organization. Connect again, or ask an Admin.")
	// ErrSuspended means that the user has not accepted the new key of the organization.
	ErrSuspended = errors.New("The organization has a new key, which has not been accepted on both computers yet.")
	// ErrUnknown means that this computer does not belong to the organization.
	ErrUnknown = errors.New("The other computer does not belong to this organization.")
)

// Identify says who a certificate belongs to. In the handshake, TLS has made sure that the other computer has its key. More
// than one account can know an organization by the same ID, so the signature decides which one it is.
func (s *Store) Identify(org string, shown []*x509.Certificate, side cert.Side) (Visitor, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	err := ErrUnknown
	for _, o := range s.known {
		if o.Org != org {
			continue
		}
		id, wrong := cert.Verify(shown, o.root, side, s.cfg.Now())
		if wrong != nil {
			if !errors.Is(err, cert.ErrClock) { // this one helps the user
				err = wrong
			}
			continue
		}
		v := Visitor{Guest: access.Guest{Account: o.Account, Org: o.Org, Member: id.Member}, Generation: id.Generation, Groups: id.Groups,
			Device: proof.Thumbprint(shown[0].PublicKey.(ed25519.PublicKey)), Until: shown[0].NotAfter.Add(cert.Tolerance)}
		return v, s.lookLocked(v)
	}
	return Visitor{}, err
}

// lookLocked returns why somebody is no member anymore, whatever is shared with them.
func (s *Store) lookLocked(v Visitor) error {
	if s.cfg.Now().After(v.Until) {
		return cert.ErrClock
	}
	for _, o := range s.known {
		if o.is(v.Account, v.Org) {
			if o.revokes(v) {
				return ErrRemoved
			}
			if o.Suspended {
				return ErrSuspended
			}
			return nil
		}
	}
	return ErrUnknown
}

// Good reports whether a certificate that this computer connects with is still taken by the others in the organization.
func (s *Store) Good(org string, der []byte) bool {
	x, err := x509.ParseCertificate(der)
	if err != nil {
		return false
	}
	_, err = s.Identify(org, []*x509.Certificate{x}, cert.Client)
	return !errors.Is(err, ErrRemoved)
}

// Look returns why a visitor who was identified before is not good anymore, or nil.
func (s *Store) Look(v Visitor) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lookLocked(v)
}

func (s *Store) callerLocked(v Visitor) access.Caller {
	return access.Caller{Guest: v.Guest, Groups: v.Groups, Approved: s.approvedLocked(v)}
}

// Can returns why a visitor may not do something now, or nil if they may do it in some project.
func (s *Store) Can(v Visitor, op string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.lookLocked(v); err != nil {
		return err
	}
	err := s.grants.Can(s.callerLocked(v), s.policyLocked(v.Account, v.Org), op, s.cfg.Now())
	if err != nil && s.screenAllowsLocked(s.callerLocked(v), op) {
		return nil
	}
	return err
}

// Allows reports whether a visitor may do something in a project that is in a folder now.
func (s *Store) Allows(v Visitor, op, project, path string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lookLocked(v) == nil && s.grants.Allows(s.callerLocked(v), s.policyLocked(v.Account, v.Org), op, project, path, s.cfg.Now())
}

// RoleIn returns the role of a visitor in a project that is in a folder now, or "".
func (s *Store) RoleIn(v Visitor, project, path string) access.Role {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lookLocked(v) != nil {
		return ""
	}
	return s.grants.RoleIn(s.callerLocked(v), s.policyLocked(v.Account, v.Org), project, path, s.cfg.Now())
}

// NeedsApproval reports whether the owner has to approve the device of a visitor, however it is connected.
func (s *Store) NeedsApproval(v Visitor) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	who := s.callerLocked(v)
	return !who.Approved && s.screenAllowsLocked(who, "projects") || s.grants.NeedsApproval(who, s.policyLocked(v.Account, v.Org), s.cfg.Now())
}

// Shares reports whether anything is shared with anybody now.
func (s *Store) Shares() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.ContainsFunc(s.grants, s.countsLocked) || slices.ContainsFunc(s.screens, s.screenCountsLocked)
}

// Name returns the name and address of a guest that the owner has seen, or the one that the server says if they are only here
// because of a group.
func (s *Store) Name(g access.Guest) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, o := range slices.Backward(s.grants) {
		if o.Guest == g && o.Group == "" {
			return withEmail(o.Name, o.Email)
		}
	}
	for _, o := range s.screens {
		if o.Guest == g {
			return withEmail(o.Name, o.Email)
		}
	}
	for _, o := range s.known {
		if o.is(g.Account, g.Org) {
			return o.People[g.Member]
		}
	}
	return ""
}

func withEmail(name, email string) string {
	if email == "" {
		return name
	}
	return name + " <" + email + ">"
}

// met is a device that has been here.
type met struct {
	access.Guest
	Device string `json:"device"`
}

// Meet reports whether a device of a guest is here for the first time. If that cannot be saved, it is the first time again.
func (s *Store) Meet(v Visitor) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	one := met{v.Guest, v.Device}
	if slices.Contains(s.met, one) {
		return false
	}
	if next := append(slices.Clone(s.met), one); write(s.cfg.Met, next) == nil {
		s.met = next
	}
	return true
}
