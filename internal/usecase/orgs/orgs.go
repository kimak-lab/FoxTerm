// Package orgs signs in to the servers of organizations, and manages what the user may manage there.
//
// Only the app window may do any of it. Nothing here can be reached over MCP or the control socket.
package orgs

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"foxterm/internal/domain/org"
	"foxterm/internal/domain/store"
	"foxterm/protocol/api"
	"foxterm/protocol/proof"
)

// signInTime is how long the user has in the browser, which is as long as the server gives them.
const signInTime = 10 * time.Minute

type Config struct {
	// Saved has the accounts, with their tokens. Only the user may be able to read it.
	Saved  store.File
	Keys   org.Keys
	Server org.Server
	// Receive waits for the browser on this computer.
	Receive func() (org.Receiver, error)
	// Open shows a page in the browser of the system.
	Open func(address string) error
	// Refuse returns why none of this is available, such as in an AI session.
	Refuse func() error
	// Device is the name of this computer, and System its GOOS.
	Device, System string
	OnChange       func()

	// The rest is for Run. Memberships keeps the certificates and the computers of others.
	Memberships store.File
	Sharing     Sharing
	// Shown keeps which organization the window shows, see shown.go.
	Shown store.File
	// Report says where this computer is, and what it shares with the members of an organization.
	Report func(account, org string) api.HostReport
	// Wiki, Boards, and Bots may be nil.
	Wiki   Wiki
	Boards Wiki
	Bots   Bots
	Now    func() time.Time
}

// Service has the accounts. Nothing talks to a server before the user has signed in to it.
type Service struct {
	cfg Config

	signingIn sync.Mutex
	mu        sync.Mutex
	loaded    bool
	accounts  []org.Account

	shown       shown
	shownLoaded bool

	// See follow.go. They have the same lock.
	membershipsLoaded bool
	memberships       []*membership
	woken             chan struct{}    // closed when Run has to look again
	happened          map[place]*queue // see happened.go
	silent            map[string]bool  // the accounts whose server does not answer, see lock.go
	founding          map[string]founded
}

func New(cfg Config) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Service{cfg: cfg}
}

// Account is what the page may know of one. The token stays here.
type Account struct {
	ID        string     `json:"id"`
	Address   string     `json:"address"`
	Person    api.Person `json:"person"`
	SignedOut bool       `json:"signedOut"`
}

// View is what a server says now.
type View struct {
	Server api.Server `json:"server"`
	Me     api.Me     `json:"me"`
}

// loadLocked reads the accounts once. A list that makes no sense is put aside: signing in again makes a new one.
func (s *Service) loadLocked() error {
	if s.loaded {
		return nil
	}
	body, err := s.cfg.Saved.Read()
	if errors.Is(err, fs.ErrNotExist) {
		s.loaded = true
		return nil
	} else if err != nil {
		return err
	}
	if err := json.Unmarshal(body, &s.accounts); err != nil {
		s.accounts = nil
		if _, err := s.cfg.Saved.SetAside(); err != nil {
			return err
		}
	}
	s.loaded = true
	return nil
}

// changeLocked is on disk before it counts.
func (s *Service) changeLocked(next []org.Account) error {
	body, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if err := s.cfg.Saved.Write(body); err != nil {
		return err
	}
	s.accounts = next
	s.cfg.OnChange()
	go s.wake() // the lock is held here
	return nil
}

func (s *Service) Accounts() ([]Account, error) {
	if err := s.cfg.Refuse(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return nil, err
	}
	out := []Account{}
	for _, a := range s.accounts {
		out = append(out, Account{a.ID, a.Address, a.Person, a.SignedOut})
	}
	return out, nil
}

func (s *Service) find(match func(org.Account) bool) (org.Account, bool, error) {
	if err := s.cfg.Refuse(); err != nil {
		return org.Account{}, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return org.Account{}, false, err
	}
	i := slices.IndexFunc(s.accounts, match)
	if i < 0 {
		return org.Account{}, false, nil
	}
	return s.accounts[i], true, nil
}

func code(err error) api.Code {
	if e, ok := errors.AsType[*api.Error](err); ok {
		return e.Code
	}
	return ""
}

// SignIn opens the browser and waits until the user has signed in there. It returns the ID of the account.
func (s *Service) SignIn(ctx context.Context, address string) (string, error) {
	address, err := org.ParseAddress(address)
	if err != nil {
		return "", err
	}
	old, known, err := s.find(func(a org.Account) bool { return a.Address == address })
	if err != nil {
		return "", err
	}
	if known && !old.SignedOut {
		return "", errors.New("You are signed in to this server already. Sign out first to use another account.")
	}
	if !s.signingIn.TryLock() {
		return "", errors.New("Finish or cancel the other sign-in first.")
	}
	defer s.signingIn.Unlock()
	ctx, cancel := context.WithTimeout(ctx, signInTime)
	defer cancel()
	about, err := s.cfg.Server.About(ctx, address)
	if err != nil {
		return "", err
	}
	if err := org.Compatible(about); err != nil {
		return "", err
	}
	next := org.Account{ID: strings.ToLower(rand.Text()), Address: address}
	key, err := s.cfg.Keys.NewAccountKey(next.ID)
	if err != nil {
		return "", err
	}
	if err := s.signIn(ctx, &next, key, old.ID); err != nil {
		_ = s.cfg.Keys.RemoveAccountKey(next.ID)
		return "", err
	}
	if known {
		_ = s.cfg.Keys.RemoveAccountKey(old.ID)
	}
	return next.ID, nil
}

// signIn puts next in the place of old, which is "" for none.
func (s *Service) signIn(ctx context.Context, next *org.Account, key ed25519.PrivateKey, old string) error {
	back, err := s.cfg.Receive()
	if err != nil {
		return err
	}
	defer back.Close()
	verifier, state := rand.Text()+rand.Text(), rand.Text()
	thumb := proof.Thumbprint(key.Public().(ed25519.PublicKey))
	if err := s.cfg.Open(org.SignInURL(next.Address, proof.Hash(verifier), thumb, back.Redirect(), state, s.cfg.Device, s.cfg.System)); err != nil {
		return err
	}
	secret, err := back.Wait(ctx, state)
	if errors.Is(err, context.DeadlineExceeded) {
		return errors.New("You have not signed in in the browser in time. Try again.")
	} else if err != nil {
		return err
	}
	as := org.Credentials{Key: key}
	var token api.Token
	err = s.cfg.Server.Call(ctx, next.Address, as, "POST", api.PathToken, api.TokenRequest{Code: secret, Verifier: verifier}, &token)
	if code(err) == api.CodeSignedOut {
		return errors.New("This server has another address for itself. Use the one at the bottom of its page in the browser.")
	} else if err != nil {
		return err
	}
	as.Token = token.Token
	var me api.Me
	if err := s.cfg.Server.Call(ctx, next.Address, as, "GET", api.PathMe, nil, &me); err != nil {
		return err
	}
	next.Token, next.Person = token.Token, me.Person
	if old != "" {
		// The same person goes on with what they have written. What does not belong to them there is removed once the server has
		// said which organizations they are in.
		a, ok, _ := s.find(func(a org.Account) bool { return a.ID == old })
		same := ok && a.Person.ID == next.Person.ID
		if same {
			for _, w := range s.copies() {
				if err := w.Rename(old, next.ID); err != nil {
					return err
				}
			}
		}
		if err := s.drop(old); err != nil {
			return err
		}
		if err := s.replace(*next); err != nil || s.cfg.Bots == nil {
			return err
		}
		if same {
			return s.cfg.Bots.Rename(old, next.ID)
		}
		return s.cfg.Bots.Leave(old, false)
	}
	return s.replace(*next)
}

// replace puts an account in the place of the one with the same address.
func (s *Service) replace(next org.Account) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	others := slices.DeleteFunc(slices.Clone(s.accounts), func(a org.Account) bool { return a.Address == next.Address })
	return s.changeLocked(append(others, next))
}

// call sends a request to the server of one account, and to no other.
func (s *Service) call(ctx context.Context, id, method, path string, in, out any) error {
	a, ok, err := s.find(func(a org.Account) bool { return a.ID == id })
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("You are not signed in to this server anymore.")
	}
	key, err := s.cfg.Keys.AccountKey(id)
	if err != nil {
		return err
	}
	err = s.cfg.Server.Call(ctx, a.Address, org.Credentials{Key: key, Token: a.Token}, method, path, in, out)
	if code(err) == api.CodeSignedOut {
		s.markSignedOut(id)
	}
	return err
}

func (s *Service) markSignedOut(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := slices.Clone(s.accounts)
	if i := slices.IndexFunc(next, func(a org.Account) bool { return a.ID == id }); i >= 0 && !next[i].SignedOut {
		next[i].SignedOut = true
		_ = s.changeLocked(next) // the next request finds out again
	}
}

// Call is for the packages wiki and bots.
func (s *Service) Call(ctx context.Context, account, method, path string, in, out any) error {
	return s.call(ctx, account, method, path, in, out)
}

func get[T any](ctx context.Context, s *Service, id, method, path string, in any) (out T, err error) {
	err = s.call(ctx, id, method, path, in, &out)
	return out, err
}

// Look asks a server who the user is there, and what they may do.
func (s *Service) Look(ctx context.Context, id string) (View, error) {
	me, err := get[api.Me](ctx, s, id, "GET", api.PathMe, nil)
	if err != nil {
		return View{}, err
	}
	a, ok, err := s.find(func(a org.Account) bool { return a.ID == id })
	if err != nil || !ok {
		return View{}, errors.Join(err, errors.New("You are not signed in to this server anymore."))
	}
	about, err := s.cfg.Server.About(ctx, a.Address)
	return View{Server: about, Me: me}, err
}

// SignOut revokes this computer on the server, and forgets the account. If the server does not answer, the account stays:
// Forget removes it only here. removeBots also deletes the chats with bots on this computer that the server has.
func (s *Service) SignOut(ctx context.Context, id string, removeBots bool) error {
	if s.cfg.Bots != nil {
		// Otherwise it looks as if somebody had removed this computer.
		s.cfg.Bots.Hold(id, true)
		defer s.cfg.Bots.Hold(id, false)
	}
	if err := s.call(ctx, id, "DELETE", api.PathMe, nil, nil); err != nil && code(err) != api.CodeSignedOut {
		return err
	}
	return s.Forget(id, removeBots)
}

// Forget removes an account from this computer. What is shared through it ends first.
func (s *Service) Forget(id string, removeBots bool) error {
	_, ok, err := s.find(func(a org.Account) bool { return a.ID == id })
	if err != nil || !ok {
		return err
	}
	// While there is an account, this can be tried again.
	if err := s.drop(id); err != nil {
		return err
	}
	if err := s.cfg.Keys.RemoveAccountKey(id); err != nil {
		return err
	}
	s.mu.Lock()
	err = s.changeLocked(slices.DeleteFunc(slices.Clone(s.accounts), func(a org.Account) bool { return a.ID == id }))
	s.mu.Unlock()
	if err != nil {
		return err
	}
	if s.cfg.Bots != nil {
		err = s.cfg.Bots.Leave(id, removeBots)
	}
	return errors.Join(err, s.drop(id)) // a request that was under way can have brought something back
}

// Tidy ends what is shared through accounts that are gone. Call it before anybody is let in.
func (s *Service) Tidy() error {
	accounts, err := s.Accounts()
	if err != nil {
		return err
	}
	ids := make([]string, len(accounts))
	for i, a := range accounts {
		ids[i] = a.ID
	}
	if s.cfg.Sharing == nil {
		return nil
	}
	return s.cfg.Sharing.Only(ids...)
}

// copies returns what this computer has copies of.
func (s *Service) copies() (out []Wiki) {
	for _, w := range []Wiki{s.cfg.Wiki, s.cfg.Boards} {
		if w != nil {
			out = append(out, w)
		}
	}
	return out
}

// keep removes the copies of an account but those of these organizations.
func (s *Service) keep(account string, orgs ...string) (err error) {
	for _, w := range s.copies() {
		err = errors.Join(err, w.Keep(account, orgs...))
	}
	return err
}

// TidyWiki removes the wikis and boards of accounts that are gone. It is not a part of Tidy: if it fails, others can still be let
// in.
func (s *Service) TidyWiki() error {
	accounts, err := s.Accounts()
	if err != nil {
		return err
	}
	ids := make([]string, len(accounts))
	for i, a := range accounts {
		ids[i] = a.ID
	}
	for _, w := range s.copies() {
		err = errors.Join(err, w.Only(ids...))
	}
	return err
}

// drop forgets the organizations of an account, and ends all that was shared there. A later sign-in to the same address is
// another account: the server could be another one by then.
func (s *Service) drop(id string) error {
	err := s.unshare(id)
	return errors.Join(err, s.keep(id)) // whatever happens to the files, nothing is shared anymore
}

func (s *Service) unshare(id string) error {
	if s.cfg.Sharing == nil {
		return nil
	}
	s.mu.Lock()
	s.loadMembershipsLocked()
	s.memberships = slices.DeleteFunc(s.memberships, func(m *membership) bool { return m.Account == id })
	s.keepMembershipsLocked()
	s.mu.Unlock()
	return s.cfg.Sharing.Forget(id)
}

func (s *Service) RevokeDevice(ctx context.Context, id, device string) error {
	return s.call(ctx, id, "DELETE", org.Path(api.PathDevice, device), nil, nil)
}

// Invited is an invitation that the user can accept with an account.
type Invited struct {
	Account string             `json:"account"`
	Info    api.InvitationInfo `json:"info"`
}

// InvitationState has no Invited as long as the user is not signed in to the server at Address.
type InvitationState struct {
	Address string   `json:"address"`
	Invited *Invited `json:"invited"`
}

// LookAtInvitation says what a link invites to.
func (s *Service) LookAtInvitation(ctx context.Context, link string) (InvitationState, error) {
	address, secret, err := org.ParseInvitation(link)
	if err != nil {
		return InvitationState{}, err
	}
	out := InvitationState{Address: address}
	a, ok, err := s.find(func(a org.Account) bool { return a.Address == address && !a.SignedOut })
	if err != nil || !ok {
		return out, err
	}
	info, err := get[api.InvitationInfo](ctx, s, a.ID, "POST", api.PathInvitation, api.InvitationRequest{Secret: secret})
	if code(err) == api.CodeSignedOut {
		return out, nil
	} else if err != nil {
		return out, err
	}
	out.Invited = &Invited{Account: a.ID, Info: info}
	return out, nil
}

// Accept joins the organization of an invitation, or waits for an Admin.
func (s *Service) Accept(ctx context.Context, id, link string) (api.Accepted, error) {
	address, secret, err := org.ParseInvitation(link)
	if err != nil {
		return api.Accepted{}, err
	}
	// The secret is only for the server that has made it.
	if a, ok, err := s.find(func(a org.Account) bool { return a.ID == id }); err != nil {
		return api.Accepted{}, err
	} else if ok && a.Address != address {
		return api.Accepted{}, errors.New("This invitation is for another server.")
	}
	return get[api.Accepted](ctx, s, id, "POST", api.PathAccept, api.InvitationRequest{Secret: secret})
}

func (s *Service) Organization(ctx context.Context, id, organization string) (api.OrganizationDetails, error) {
	return get[api.OrganizationDetails](ctx, s, id, "GET", org.Path(api.PathOrg, organization), nil)
}

func (s *Service) DeleteOrganization(ctx context.Context, id, organization string) error {
	return s.call(ctx, id, "DELETE", org.Path(api.PathOrg, organization), nil, nil)
}

func (s *Service) Reviewed(ctx context.Context, id, organization string) error {
	return s.call(ctx, id, "POST", org.Path(api.PathReviewed, organization), nil, nil)
}

func (s *Service) Invite(ctx context.Context, id, organization string, who api.InviteRequest) (api.Invitation, error) {
	return get[api.Invitation](ctx, s, id, "POST", org.Path(api.PathInvitations, organization), who)
}

func (s *Service) CancelInvitation(ctx context.Context, id, organization, invitation string) error {
	return s.call(ctx, id, "DELETE", org.Path(api.PathOneInvitation, organization, invitation), nil, nil)
}

func (s *Service) Approve(ctx context.Context, id, organization, invitation string) error {
	return s.call(ctx, id, "POST", org.Path(api.PathApprove, organization, invitation), nil, nil)
}

func (s *Service) SetRole(ctx context.Context, id, organization, member string, role api.Role) error {
	return s.call(ctx, id, "PATCH", org.Path(api.PathMember, organization, member), api.ChangeMember{Role: role}, nil)
}

// RemoveMember removes somebody, or lets the user leave.
func (s *Service) RemoveMember(ctx context.Context, id, organization, member string) error {
	return s.call(ctx, id, "DELETE", org.Path(api.PathMember, organization, member), nil, nil)
}

func (s *Service) MemberDevices(ctx context.Context, id, organization, member string) ([]api.Device, error) {
	return get[[]api.Device](ctx, s, id, "GET", org.Path(api.PathMemberDevice, organization, member), nil)
}

// SaveGroup makes a group if group is empty. Otherwise it changes one, which counts at once on all computers.
func (s *Service) SaveGroup(ctx context.Context, id, organization, group string, r api.GroupRequest) (api.Group, error) {
	if group == "" {
		return get[api.Group](ctx, s, id, "POST", org.Path(api.PathGroups, organization), r)
	}
	return get[api.Group](ctx, s, id, "PUT", org.Path(api.PathGroup, organization, group), r)
}

func (s *Service) DeleteGroup(ctx context.Context, id, organization, group string) error {
	return s.call(ctx, id, "DELETE", org.Path(api.PathGroup, organization, group), nil, nil)
}

func (s *Service) SetPolicy(ctx context.Context, id, organization string, p api.Policy) error {
	return s.call(ctx, id, "PUT", org.Path(api.PathPolicy, organization), p, nil)
}

// Directory is the state of the directory of the company. Only an Owner may ask, and change it.
func (s *Service) Directory(ctx context.Context, id, organization string) (api.Directory, error) {
	return get[api.Directory](ctx, s, id, "GET", org.Path(api.PathDirectory, organization), nil)
}

// ConnectDirectory turns it on, or makes a new token if it is on. The token is only in this answer.
func (s *Service) ConnectDirectory(ctx context.Context, id, organization string, again bool) (api.Directory, error) {
	path := api.PathDirectory
	if again {
		path = api.PathDirectoryToken
	}
	return get[api.Directory](ctx, s, id, "POST", org.Path(path, organization), nil)
}

func (s *Service) DisconnectDirectory(ctx context.Context, id, organization string) error {
	return s.call(ctx, id, "DELETE", org.Path(api.PathDirectory, organization), nil, nil)
}

// Log returns the entries before one, or the newest ones if before is 0.
func (s *Service) Log(ctx context.Context, id, organization string, before int64, limit int) ([]api.LogEntry, error) {
	q := url.Values{api.ParamLimit: {strconv.Itoa(limit)}}
	if before > 0 {
		q.Set(api.ParamBefore, strconv.FormatInt(before, 10))
	}
	return get[[]api.LogEntry](ctx, s, id, "GET", org.Path(api.PathLog, organization)+"?"+q.Encode(), nil)
}

// WriteLog writes the whole log that the user may see, the newest entry first, with one JSON object on each line.
func (s *Service) WriteLog(ctx context.Context, id, organization string, w io.Writer) error {
	out := json.NewEncoder(w)
	for before := int64(0); ; {
		page, err := s.Log(ctx, id, organization, before, api.MaxLogPage)
		if err != nil || len(page) == 0 {
			return err
		}
		for _, e := range page {
			if err := out.Encode(e); err != nil {
				return err
			}
		}
		last := page[len(page)-1].ID
		if before > 0 && last >= before || last <= 0 {
			return errors.New("The server sent the log in the wrong order.")
		}
		before = last
	}
}

// The rest is for whoever runs the server.

// Claim makes the user the first operator of a server.
func (s *Service) Claim(ctx context.Context, id, secret string) error {
	return s.call(ctx, id, "POST", api.PathOperator, api.ClaimRequest{Code: strings.TrimSpace(secret)}, nil)
}

func (s *Service) AllOrganizations(ctx context.Context, id string) ([]api.Organization, error) {
	return get[[]api.Organization](ctx, s, id, "GET", api.PathOperatorOrgs, nil)
}

func (s *Service) CreateOrganization(ctx context.Context, id string, o api.NewOrganization) (api.Invitation, error) {
	return get[api.Invitation](ctx, s, id, "POST", api.PathOperatorOrgs, o)
}

// founded is an organization that the user has made for themselves, and has not joined yet.
type founded struct{ name, link string }

// Found makes an organization with the user as its Owner. They have to run the server, or become the one who does with the code
// from its log. If only the last step has failed, trying again does not make another organization.
func (s *Service) Found(ctx context.Context, id, secret, name string) (api.Accepted, error) {
	if strings.TrimSpace(secret) != "" {
		if err := s.Claim(ctx, id, secret); err != nil {
			return api.Accepted{}, err
		}
	}
	name = strings.TrimSpace(name)
	s.mu.Lock()
	made := s.founding[id]
	s.mu.Unlock()
	if made.link == "" || made.name != name {
		me, err := get[api.Me](ctx, s, id, "GET", api.PathMe, nil)
		if err != nil {
			return api.Accepted{}, err
		}
		invitation, err := s.CreateOrganization(ctx, id, api.NewOrganization{Name: name, Owner: me.Person.Email})
		if err != nil {
			return api.Accepted{}, err
		}
		made = founded{name, invitation.Link}
		s.mu.Lock()
		if s.founding == nil {
			s.founding = map[string]founded{}
		}
		s.founding[id] = made
		s.mu.Unlock()
	}
	out, err := s.Accept(ctx, id, made.link)
	if err == nil {
		s.mu.Lock()
		delete(s.founding, id)
		s.mu.Unlock()
	}
	return out, err
}

// KnowOwners says that the user, who runs the server, knows the Owners of an organization after a restore.
func (s *Service) KnowOwners(ctx context.Context, id, organization string) error {
	return s.call(ctx, id, "POST", org.Path(api.PathOperatorConfirm, organization), nil, nil)
}

// Appoint invites another Owner, as long as nobody has joined.
func (s *Service) Appoint(ctx context.Context, id, organization, email string) (api.Invitation, error) {
	return get[api.Invitation](ctx, s, id, "POST", org.Path(api.PathOperatorOwner, organization), api.InviteRequest{Email: email, Role: api.Owner})
}

// Ticket lets this computer use the relay of a server: as a host, or to connect to another one. Only something that the user has turned on may call this.
func (s *Service) Ticket(ctx context.Context, account, organization, host string) (api.Ticket, error) {
	if err := s.cfg.Refuse(); err != nil {
		return api.Ticket{}, err
	}
	return get[api.Ticket](ctx, s, account, "POST", org.Path(api.PathTicket, organization), api.TicketRequest{Host: host})
}

// IsNotFound reports whether a server has answered that there is no such thing.
func IsNotFound(err error) bool { return code(err) == api.CodeNotFound }

// About asks the server of an account what it can do.
func (s *Service) About(ctx context.Context, account string) (api.Server, error) {
	a, ok, err := s.find(func(a org.Account) bool { return a.ID == account })
	if err != nil || !ok {
		return api.Server{}, errors.Join(err, errors.New("You are not signed in to this server anymore."))
	}
	return s.cfg.Server.About(ctx, a.Address)
}

// Key returns the key of this computer for an account. It has to prove each use of a ticket.
func (s *Service) Key(account string) (ed25519.PrivateKey, error) {
	if err := s.cfg.Refuse(); err != nil {
		return nil, err
	}
	return s.cfg.Keys.AccountKey(account)
}
