package orgs

import (
	"bytes"
	"cmp"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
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
	"foxterm/internal/domain/org"
	"foxterm/internal/usecase/guests"
	"foxterm/protocol/api"
	"foxterm/protocol/cert"
	"foxterm/protocol/revocation"
)

const (
	// renewEvery is how often this computer gets new certificates, which are good for a day.
	renewEvery = time.Hour
	// reportEvery is how often the addresses of this computer are looked at. A change of what is shared is told at once.
	reportEvery = 15 * time.Second
	maxHosts    = 1000
)

// retryAfter is the time between attempts while a server does not answer. The last one repeats.
var retryAfter = []time.Duration{time.Second, 2 * time.Second, 5 * time.Second}

// Sharing keeps what the organizations say about their members. It is package guests.
type Sharing interface {
	Learn(account, org string, root, statement []byte, list revocation.Signed) error
	Trust(account, org string, root []byte, list revocation.Signed) error
	Forget(account string, keep ...string) error
	Only(accounts ...string) error
	Owed(account, org string) []revocation.Signed
	Paid(account, org string) error
	Tell(account, org string, p access.Policy, people map[string]string) error
	// Good reports whether others still take a certificate of this computer.
	Good(org string, der []byte) bool
}

// Wiki keeps the wikis of organizations on this computer. It is package wiki. Package board does the same for the boards.
type Wiki interface {
	// News passes on api.Versions.Wiki, or Boards. It is nil from a server without them. Otherwise err is why the server has not
	// answered. It returns at once: nothing may hold up the news about who was removed.
	News(account string, versions map[string]string, err error)
	// Keep removes all of an account but these organizations, and Only all but these accounts.
	Keep(account string, orgs ...string) error
	Only(accounts ...string) error
	// Rename gives everything of an account to another one of the same person.
	Rename(from, to string) error
}

// Bots has the bots of the user, which one of the servers can have too. It is package bots.
type Bots interface {
	// News passes on api.Versions.Bots, which is nil from a server without bots, or why the server has not answered. It returns
	// at once.
	News(account string, version *string, err error)
	// Hold stops all that goes to the server of an account, while the user signs out of it, or lets it go on.
	Hold(account string, on bool)
	// Leave forgets an account. With remove, it also deletes what the server has.
	Leave(account string, remove bool) error
	Rename(from, to string) error
}

// membership is one organization of an account. It is kept, so that members reach each other while the server is down.
type membership struct {
	Account string           `json:"account"`
	Org     api.Organization `json:"org"`
	Certs   api.Certificates `json:"certs"`
	// Got is when Certs came.
	Got   time.Time  `json:"got"`
	Hosts []api.Host `json:"hosts"`
	// Seen is when the server has last said that the user is a member, see lock.go. Certs can stay old although it does.
	Seen time.Time `json:"seen"`

	problem string
	newKey  *api.Certificates // it has another root, see AcceptKey
	version string            // see api.Versions
	told    []byte            // the last report
	toldAt  time.Time
	kept    time.Time // the Seen on the disk
}

func (m *membership) is(account, org string) bool { return m.Account == account && m.Org.ID == org }

// Membership is what the page shows of an organization.
type Membership struct {
	Account string `json:"account"`
	Address string `json:"address"` // of the server
	Org     string `json:"org"`
	Name    string `json:"name"`
	Member  string `json:"member"` // the user
	// Role is what the server has said last. It checks that itself, so this only says what to offer.
	Role    api.Role `json:"role"`
	Problem string   `json:"problem"`
	// NewKey is the fingerprint of a key that the user has to accept, or "". OldKey is the one of now.
	NewKey string     `json:"newKey"`
	OldKey string     `json:"oldKey"`
	Hosts  []api.Host `json:"hosts"`
}

// Fingerprint is how two people compare the key of an organization.
func Fingerprint(root []byte) string {
	x, err := x509.ParseCertificate(root)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(x.RawSubjectPublicKeyInfo)
	text := fmt.Sprintf("%X", sum[:16])
	var parts []string
	for p := range slices.Chunk([]byte(text), 4) {
		parts = append(parts, string(p))
	}
	return strings.Join(parts, " ")
}

// loadMembershipsLocked reads them once. They can be asked for again, so a file that makes no sense counts as none.
func (s *Service) loadMembershipsLocked() {
	if s.membershipsLoaded || s.cfg.Memberships == nil {
		return
	}
	s.membershipsLoaded = true
	body, err := s.cfg.Memberships.Read()
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err != nil || json.Unmarshal(body, &s.memberships) != nil {
		s.memberships = nil
	}
	s.memberships = slices.DeleteFunc(s.memberships, func(m *membership) bool { return m == nil || m.Org.ID == "" })
}

func (s *Service) keepMembershipsLocked() {
	if body, err := json.Marshal(s.memberships); err == nil {
		_ = s.cfg.Memberships.Write(body) // without it, only a restart needs the server
		for _, m := range s.memberships {
			m.kept = m.Seen
		}
	}
}

func (s *Service) membershipLocked(account, org string) *membership {
	s.loadMembershipsLocked()
	if i := slices.IndexFunc(s.memberships, func(m *membership) bool { return m.is(account, org) }); i >= 0 {
		return s.memberships[i]
	}
	return nil
}

// Memberships returns the organizations of all accounts, without asking a server.
func (s *Service) Memberships() ([]Membership, error) {
	accounts, err := s.Accounts()
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadMembershipsLocked()
	out := []Membership{}
	for _, a := range accounts {
		for _, m := range s.memberships {
			if m.Account != a.ID {
				continue
			}
			one := Membership{Account: a.ID, Address: a.Address, Org: m.Org.ID, Name: m.Org.Name, Member: m.Org.Member, Role: m.Org.Role, Problem: m.problem, OldKey: Fingerprint(m.Certs.Root), Hosts: slices.Clone(m.Hosts)}
			// The server does not know this device anymore, for example because it was removed from another one.
			if one.Hosts == nil || a.SignedOut {
				one.Hosts = []api.Host{}
			}
			if m.newKey != nil {
				one.NewKey = Fingerprint(m.newKey.Root)
			}
			out = append(out, one)
		}
	}
	return out, nil
}

// Certificate returns the key and the certificate of this computer on one side of a connection. Without an account, it
// is the first one that knows the organization.
func (s *Service) Certificate(account, organization string, side cert.Side) (ed25519.PrivateKey, []byte, error) {
	if err := s.cfg.Refuse(); err != nil {
		return nil, nil, err
	}
	s.mu.Lock()
	err := s.loadLocked()
	s.loadMembershipsLocked()
	var found *membership
	for _, a := range s.accounts {
		if m := s.membershipLocked(a.ID, organization); m != nil && (account == "" || account == a.ID) && len(m.Certs.Host) > 0 {
			found = m
			break
		}
	}
	var id string
	var der []byte
	if found != nil {
		id, der = found.Account, found.Certs.Client
		if side == cert.Host {
			der = found.Certs.Host
		}
	}
	s.mu.Unlock()
	if err != nil {
		return nil, nil, err
	}
	if id == "" {
		return nil, nil, errors.New("This computer has no certificate of the organization yet.")
	}
	key, err := s.cfg.Keys.AccountKey(id)
	return key, der, err
}

// ShareChanged is called when what is shared may be different, so that the others find it.
func (s *Service) ShareChanged() { s.wake() }

func (s *Service) wake() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.woken != nil {
		close(s.woken)
	}
	s.woken = make(chan struct{})
}

func (s *Service) waker() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.woken == nil {
		s.woken = make(chan struct{})
	}
	return s.woken
}

// Run keeps certificates, the lists of removed members, and the computers of others up to date, until ctx ends. It talks only
// to servers that the user is signed in to.
func (s *Service) Run(ctx context.Context) {
	if s.cfg.Refuse() != nil {
		return
	}
	running := map[string]context.CancelFunc{}
	var all sync.WaitGroup
	defer all.Wait()
	defer func() {
		for _, stop := range running {
			stop()
		}
	}()
	for {
		woken := s.waker()
		accounts, err := s.Accounts()
		now := map[string]bool{}
		for _, a := range accounts {
			if a.SignedOut {
				continue
			}
			now[a.ID] = true
			if running[a.ID] == nil {
				one, stop := context.WithCancel(ctx)
				running[a.ID] = stop
				all.Go(func() { s.follow(one, a.ID) })
				all.Go(func() { s.reports(one, a.ID) })
				all.Go(func() { s.tellHappened(one, a.ID) })
			}
		}
		if err == nil {
			for id, stop := range running {
				if !now[id] {
					stop()
					delete(running, id)
				}
			}
		}
		select {
		case <-woken:
		case <-ctx.Done():
			return
		}
	}
}

func (s *Service) follow(ctx context.Context, account string) {
	seen := map[string]string{}
	wiki := map[string]string{} // not nil, so that the server tells about it
	var boards map[string]string
	if s.cfg.Boards != nil {
		boards = map[string]string{}
	}
	bots := new(string) // the same
	tidied := "\x00"    // for which organizations the wikis were tidied up
	for attempt := 0; ctx.Err() == nil; {
		now, err := get[api.Versions](ctx, s, account, "POST", api.PathWatch, api.Versions{Organizations: seen, Wiki: wiki, Boards: boards, Bots: bots})
		if ctx.Err() != nil {
			return
		}
		s.answered(account, now.Organizations, err)
		silent := err
		if err == nil {
			seen, err = s.took(ctx, account, seen, now.Organizations)
			// Only after that: files that cannot be deleted must not hold up who was removed, or the certificates.
			if ids := s.organizationsOf(account); ctx.Err() == nil && tidied != strings.Join(ids, " ") {
				if e := s.keep(account, ids...); e != nil {
					err = errors.Join(err, e)
				} else {
					tidied = strings.Join(ids, " ")
				}
			}
		}
		if s.cfg.Wiki != nil && ctx.Err() == nil {
			s.cfg.Wiki.News(account, now.Wiki, silent) // after took, which forgets the organizations that the user has left
		}
		if s.cfg.Boards != nil && ctx.Err() == nil {
			s.cfg.Boards.News(account, now.Boards, silent)
		}
		if s.cfg.Bots != nil && ctx.Err() == nil {
			s.cfg.Bots.News(account, now.Bots, silent)
		}
		if err == nil {
			attempt = 0
			if bots = now.Bots; bots == nil {
				bots = new(string)
			}
			if wiki = now.Wiki; wiki == nil {
				wiki = map[string]string{}
			}
			if boards = now.Boards; boards == nil && s.cfg.Boards != nil {
				boards = map[string]string{}
			}
			continue
		}
		select {
		case <-time.After(retryAfter[min(attempt, len(retryAfter)-1)]):
		case <-ctx.Done():
		}
		attempt++
	}
}

// organizationsOf returns the IDs of the organizations that the user is in with an account, as far as this computer knows.
func (s *Service) organizationsOf(account string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadMembershipsLocked()
	var ids []string
	for _, m := range s.memberships {
		if m.Account == account {
			ids = append(ids, m.Org.ID)
		}
	}
	slices.Sort(ids)
	return ids
}

// took brings the organizations of an account up to date, and returns what need not be told again.
func (s *Service) took(ctx context.Context, account string, seen, now map[string]string) (map[string]string, error) {
	if !maps.Equal(seen, now) || len(seen) == 0 {
		me, err := get[api.Me](ctx, s, account, "GET", api.PathMe, nil)
		if err != nil {
			return seen, err
		}
		if err := s.belongs(account, me.Organizations); err != nil {
			return seen, err
		}
	}
	next := map[string]string{}
	var failed error
	for id, version := range now {
		if err := s.refresh(ctx, account, id, seen[id] != version); err != nil {
			failed = errors.Join(failed, err)
			continue
		}
		next[id] = version
	}
	return next, failed
}

// belongs keeps the organizations that the user is in, and forgets the others with all that was shared there.
func (s *Service) belongs(account string, list []api.Organization) error {
	ids := make([]string, len(list))
	for i, o := range list {
		ids[i] = o.ID
	}
	if err := s.cfg.Sharing.Forget(account, ids...); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !slices.ContainsFunc(s.accounts, func(a org.Account) bool { return a.ID == account }) {
		return errors.New("You are not signed in to this server anymore.") // it was forgotten meanwhile
	}
	s.loadMembershipsLocked()
	s.memberships = slices.DeleteFunc(s.memberships, func(m *membership) bool { return m.Account == account && !slices.Contains(ids, m.Org.ID) })
	for _, o := range list {
		m := s.membershipLocked(account, o.ID)
		if m == nil {
			m = &membership{Account: account}
			s.memberships = append(s.memberships, m)
		}
		if m.Org.Member != o.Member { // somebody who comes back is somebody new
			m.Certs, m.Got, m.told = api.Certificates{}, time.Time{}, nil
		}
		m.Org, m.Seen = o, s.cfg.Now()
	}
	s.keepMembershipsLocked()
	s.cfg.OnChange()
	return nil
}

// refresh asks for what is new in one organization: the list always when something has changed, and first, because it can
// end the access of somebody.
func (s *Service) refresh(ctx context.Context, account, id string, changed bool) error {
	s.mu.Lock()
	m := s.membershipLocked(account, id)
	var had api.Certificates
	due := false
	if m != nil {
		had = m.Certs
		age := s.cfg.Now().Sub(m.Got)
		due = age >= renewEvery || age < 0 || changed && (m.newKey != nil || m.problem != "")
	}
	s.mu.Unlock()
	if m == nil || !changed && !due {
		return nil
	}
	problem := ""
	if changed && len(had.Root) > 0 {
		list, err := get[revocation.Signed](ctx, s, account, "GET", org.Path(api.PathRevocations, id), nil)
		if err != nil {
			return err
		}
		if s.cfg.Sharing.Learn(account, id, had.Root, nil, list) != nil {
			due = true // the organization has another key
		}
		// The groups of the user have changed, so the others have ended their connections.
		due = due || !s.cfg.Sharing.Good(id, had.Client)
	}
	owed := s.cfg.Sharing.Owed(account, id)
	// The server was restored from a backup. The user may have to look at the members first, which it says now.
	due = due || len(owed) > 0
	if due {
		next, err := get[api.Certificates](ctx, s, account, "POST", org.Path(api.PathCertificates, id), nil)
		switch {
		case err == nil:
			problem, err = s.learn(account, id, next)
			if err != nil {
				return err
			}
		case code(err) == api.CodeReview:
			problem = err.Error()
		default:
			return err
		}
	}
	if len(owed) > 0 {
		for _, list := range owed {
			// The server refuses one that another key has signed, which cannot be helped.
			if err := s.call(ctx, account, "POST", org.Path(api.PathMissed, id), list, nil); err != nil && code(err) != api.CodeInvalid {
				return err
			}
		}
		if err := s.cfg.Sharing.Paid(account, id); err != nil {
			return err
		}
		// Nor does it know what this computer shares.
		s.mu.Lock()
		if m := s.membershipLocked(account, id); m != nil {
			m.told = nil
		}
		s.mu.Unlock()
		s.wake()
	}
	var hosts []api.Host
	if changed {
		details, err := get[api.OrganizationDetails](ctx, s, account, "GET", org.Path(api.PathOrg, id), nil)
		if err != nil {
			return err
		}
		if err := s.tell(account, id, details); err != nil && !errors.Is(err, guests.ErrUnknown) {
			return err
		}
		if hosts, err = get[[]api.Host](ctx, s, account, "GET", org.Path(api.PathHosts, id), nil); err != nil {
			return err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if m := s.membershipLocked(account, id); m != nil {
		if changed {
			m.Hosts = hosts[:min(len(hosts), maxHosts)]
		}
		if due {
			m.problem = problem
		}
		s.keepMembershipsLocked()
	}
	s.cfg.OnChange()
	return nil
}

// tell passes on the policy, and what the members are called.
func (s *Service) tell(account, id string, d api.OrganizationDetails) error {
	people := make(map[string]string, len(d.List))
	for _, m := range d.List {
		name := cmp.Or(m.Name, m.Email)
		if m.Email != "" {
			name = m.Name + " <" + m.Email + ">"
		}
		people[m.ID] = name
	}
	return s.cfg.Sharing.Tell(account, id, access.Policy{MaxRole: access.Role(d.Policy.MaxRole), MaxDays: d.Policy.MaxDays, ConfirmAgents: d.Policy.ConfirmAgents, NoScreens: d.Policy.NoScreens, NoWikiAgents: d.Policy.NoWikiAgents}, people)
}

const newKeyProblem = "This organization has a new key. Until you accept it, nothing is shared there. Compare it with an Owner first."

// learn takes new certificates. It returns what the user has to do first, if there is something.
func (s *Service) learn(account, id string, next api.Certificates) (problem string, err error) {
	err = s.cfg.Sharing.Learn(account, id, next.Root, next.Statement, next.Revoked)
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.membershipLocked(account, id)
	if m == nil {
		return "", nil
	}
	m.newKey = nil
	switch {
	case err == nil:
	case errors.Is(err, cert.ErrNewKey):
		m.newKey, m.problem = &next, newKeyProblem
		return newKeyProblem, nil
	default:
		return "", err
	}
	s.useLocked(m, next)
	return "", nil
}

func (s *Service) useLocked(m *membership, next api.Certificates) {
	m.Certs, m.Got, m.problem = next, s.cfg.Now(), ""
}

// AcceptKey takes the new key of an organization, once the user has compared its fingerprint with an Owner.
func (s *Service) AcceptKey(account, id, fingerprint string) error {
	if err := s.cfg.Refuse(); err != nil {
		return err
	}
	s.mu.Lock()
	m := s.membershipLocked(account, id)
	if m == nil || m.newKey == nil || Fingerprint(m.newKey.Root) != fingerprint {
		s.mu.Unlock()
		return errors.New("The organization has another key by now. Compare it again.")
	}
	next := *m.newKey
	s.mu.Unlock()
	if err := s.cfg.Sharing.Trust(account, id, next.Root, next.Revoked); err != nil {
		return err
	}
	s.mu.Lock()
	if m := s.membershipLocked(account, id); m != nil {
		m.newKey = nil
		s.useLocked(m, next)
		s.keepMembershipsLocked()
	}
	s.mu.Unlock()
	s.cfg.OnChange()
	return nil
}

// reports tells the others where this computer is, and what is shared with each.
func (s *Service) reports(ctx context.Context, account string) {
	for ctx.Err() == nil {
		woken := s.waker()
		s.mu.Lock()
		s.loadMembershipsLocked()
		var ids []string
		for _, m := range s.memberships {
			if m.Account == account {
				ids = append(ids, m.Org.ID)
			}
		}
		s.mu.Unlock()
		for _, id := range ids {
			s.report(ctx, account, id)
		}
		select {
		case <-woken:
		case <-time.After(reportEvery):
		case <-ctx.Done():
		}
	}
}

func (s *Service) report(ctx context.Context, account, id string) {
	r := s.cfg.Report(account, id)
	body, err := json.Marshal(r)
	if err != nil {
		return
	}
	s.mu.Lock()
	m := s.membershipLocked(account, id)
	// Now and then also without a change: the server can have been restored. The first one is always sent, because this
	// computer may have shared something when it was closed.
	same := m == nil || bytes.Equal(m.told, body) && s.cfg.Now().Sub(m.toldAt) < renewEvery
	s.mu.Unlock()
	if same || s.call(ctx, account, "PUT", org.Path(api.PathHost, id), r, nil) != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if m := s.membershipLocked(account, id); m != nil {
		m.told, m.toldAt = body, s.cfg.Now()
	}
}
