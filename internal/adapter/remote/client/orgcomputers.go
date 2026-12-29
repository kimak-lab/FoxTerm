package client

import (
	"cmp"
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/h3"
	"foxterm/internal/adapter/remote/wire"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/session"
	"foxterm/internal/domain/store"
	"foxterm/internal/usecase/guests"
	"foxterm/protocol/cert"
	"foxterm/protocol/proof"
)

// Computers of other members of an organization, who share projects with the user. They are apart from Computers, which are
// the user's own: agents, editors, and notifications use only those.

const (
	// orgPrefix starts the IDs of these computers. An ID of Hosts never has a "-".
	orgPrefix = "org-"
	// maxOrgTried is how many addresses of one computer are tried. A list can have some of containers in it.
	maxOrgTried = 16
	maxOrgID    = 100
	// trustEvery is how often the certificates of an open connection are looked at.
	trustEvery = 5 * time.Second
)

// OrgHost is a computer as the server of an organization describes it. None of that is trusted, but its certificate is.
type OrgHost struct {
	Account, Org string
	// Organization, Name, Person, and Email are only to show.
	Organization, Name, Person, Email string
	// Member is whose computer it is, and Device the thumbprint of its key.
	Member, Device string
	Addresses      []string
	Port           int
	// Relay means that the owner allows connections over the internet.
	Relay bool
}

func (h OrgHost) id() string {
	return orgPrefix + strings.ToLower(strings.NewReplacer("-", "", "_", "").Replace(proof.Hash(h.Account + "\x00" + h.Org + "\x00" + h.Device)))[:20]
}

func (h OrgHost) place() guests.Place { return guests.Place{Account: h.Account, Org: h.Org} }

type OrgConfig struct {
	App string
	// Name is what this computer is called. The owners of the others see it.
	Name string
	// Open connects to a computer at one of its addresses. DialGuest is the real one.
	Open func(ctx context.Context, to []netip.Addr, port int) (net.Conn, error)
	// OpenRelay connects to a computer through the relay of its organization, or is nil.
	OpenRelay func(ctx context.Context, h OrgHost) (net.Conn, error)
	// Hole opens a port to reach a computer without the relay, or is nil. It returns the addresses of this computer, and what
	// connects to the ones of the other. close ends it if that is not called.
	Hole func(ctx context.Context, h OrgHost) (mine []string, dial func(ctx context.Context, to []string) (net.Conn, error), close func(), err error)
	// Cert returns the key and the certificate of this computer in an organization.
	Cert func(account, org string) (ed25519.PrivateKey, []byte, error)
	// Members checks the certificates of the others.
	Members *guests.Store
	// Pins has the keys of the computers that this one was connected with.
	Pins store.File

	OnOutput   func(session.Output)
	OnChange   func()
	OnPresence func()
	// These are the ones of Config.
	OnControl     func()
	OnControlNews func(api.News)
	OnDraft       func(api.DraftState)
}

// OrgState is what the window shows about one of these computers.
type OrgState struct {
	State
	Account      string `json:"account"`
	Org          string `json:"org"`
	Organization string `json:"organization"`
	Person       string `json:"person"`
	Email        string `json:"email"`
	// OtherKey means that a computer with this name had another key before, so nothing connects to it until Trust.
	OtherKey bool `json:"otherKey"`
	// Screen is what the user may do with the screen there.
	Screen api.ScreenOffer `json:"screen"`
	// Roles has what the user may do in each project now, by its ID.
	Roles map[string]access.Role `json:"roles"`
	// Checking is set while the user has to compare a code with the owner.
	Checking *Checking `json:"checking"`
}

// pin is a key that a computer of a member has had. Two computers of one person can have the same name.
type pin struct {
	Account string `json:"account"`
	Org     string `json:"org"`
	Member  string `json:"member"`
	Name    string `json:"name"`
	Device  string `json:"device"`
	// Compared means that the user has compared the code of a connection with it. Without that, the server alone has said
	// whose computer it is.
	Compared bool `json:"compared,omitempty"`
}

func (h OrgHost) pin() pin {
	return pin{Account: h.Account, Org: h.Org, Member: h.Member, Name: h.Name, Device: h.Device}
}

func (p pin) same(o pin) bool {
	o.Compared = p.Compared
	return p == o
}

type orgClient struct {
	host   OrgHost
	client *Client // nil if it has another key than before
}

// OrgComputers has a connection to each of these computers.
type OrgComputers struct {
	cfg OrgConfig

	setting sync.Mutex // keeps two calls of Set and Trust apart
	mu      sync.Mutex
	pins    []pin
	loaded  bool
	list    []*orgClient
	place   place
	closed  bool
}

func NewOrgComputers(cfg OrgConfig) *OrgComputers { return &OrgComputers{cfg: cfg} }

func (c *OrgComputers) loadLocked() error {
	if c.loaded {
		return nil
	}
	body, err := c.cfg.Pins.Read()
	if err == nil {
		err = json.Unmarshal(body, &c.pins)
	} else if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	c.loaded = err == nil
	return err
}

// knownLocked reports whether nothing speaks against the key of a computer.
func (c *OrgComputers) knownLocked(p pin) bool {
	if slices.ContainsFunc(c.pins, p.same) {
		return true
	}
	return !slices.ContainsFunc(c.pins, func(o pin) bool {
		return o.Account == p.Account && o.Org == p.Org && o.Member == p.Member && o.Name == p.Name
	})
}

func (c *OrgComputers) keepPin(p pin) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.loadLocked(); err != nil {
		return err
	}
	next := slices.Clone(c.pins)
	if i := slices.IndexFunc(next, p.same); i < 0 {
		next = append(next, p)
	} else if p.Compared && !next[i].Compared {
		next[i] = p
	} else {
		return nil
	}
	body, err := json.MarshalIndent(next, "", "  ")
	if err == nil {
		err = c.cfg.Pins.Write(body)
	}
	if err == nil {
		c.pins = next
	}
	return err
}

// Set says which computers there are now. A connection stays if its computer is still there at the same place.
func (c *OrgComputers) Set(hosts []OrgHost) {
	c.setting.Lock()
	defer c.setting.Unlock()
	c.setLocked(hosts)
}

func (c *OrgComputers) setLocked(hosts []OrgHost) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return
	}
	if err := c.loadLocked(); err != nil {
		c.mu.Unlock()
		log.Printf("cannot read the keys of the computers of others: %v", err) // without them, nothing connects
		return
	}
	old := c.list
	var next []*orgClient
	seen := map[string]bool{}
	for _, h := range hosts {
		h.Name, h.Person, h.Email, h.Organization = cmp.Or(access.CleanName(h.Name), "Unnamed"), access.CleanName(h.Person), access.CleanName(h.Email), access.CleanName(h.Organization)
		id := h.id()
		if seen[id] {
			continue
		}
		seen[id] = true
		if i := slices.IndexFunc(old, func(o *orgClient) bool { return o.host.id() == id }); i >= 0 {
			o := old[i]
			same := slices.Equal(o.host.Addresses, h.Addresses) && o.host.Port == h.Port && o.host.Relay == h.Relay && o.host.pin() == h.pin()
			if same && (o.client != nil) == c.knownLocked(h.pin()) {
				next = append(next, &orgClient{h, o.client})
				old = slices.Delete(slices.Clone(old), i, i+1)
				continue
			}
		}
		one := &orgClient{host: h}
		if c.knownLocked(h.pin()) {
			one.client = c.start(h)
			one.client.SetPresence(c.place.on(id))
		}
		next = append(next, one)
	}
	c.list = next
	c.mu.Unlock()
	closeAll(old)
	c.cfg.OnChange()
	c.cfg.OnPresence()
}

func closeAll(list []*orgClient) {
	var all sync.WaitGroup
	for _, o := range list {
		if o.client != nil {
			all.Go(o.client.Close)
		}
	}
	all.Wait()
}

// Close ends all connections, because the app quits.
func (c *OrgComputers) Close() {
	c.setting.Lock()
	defer c.setting.Unlock()
	c.mu.Lock()
	list := c.list
	c.list, c.closed = nil, true
	c.mu.Unlock()
	closeAll(list)
}

func (c *OrgComputers) start(h OrgHost) *Client {
	return Start(Config{
		Host: Host{ID: h.id(), Name: h.Name}, App: c.cfg.App, OnOutput: c.cfg.OnOutput, OnChange: c.cfg.OnChange, OnPresence: c.cfg.OnPresence,
		OnControl: c.cfg.OnControl, OnControlNews: c.cfg.OnControlNews, OnDraft: c.cfg.OnDraft,
		guest: &asGuest{c, h},
	})
}

func (c *OrgComputers) all() []*orgClient {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.list)
}

// List returns the computers in the order of Set.
func (c *OrgComputers) List() []OrgState {
	out := []OrgState{}
	for _, o := range c.all() {
		s := OrgState{Account: o.host.Account, Org: o.host.Org, Organization: o.host.Organization, Person: o.host.Person, Email: o.host.Email, OtherKey: o.client == nil, Roles: map[string]access.Role{}}
		if o.client != nil {
			s.State = o.client.State()
			s.Screen, s.Checking = o.client.offered()
			s.Roles = o.client.rolesHere()
		} else {
			s.State = State{ID: o.host.id(), Name: o.host.Name, Status: Stopped, Projects: []session.Project{}, Ports: []Forward{},
				Message: "This computer has a different key than the one of " + cmp.Or(o.host.Person, "this person") + " that had the same name before. Ask them whether they have set it up again. Otherwise, it may be another computer."}
		}
		out = append(out, s)
	}
	return out
}

// Get returns what the window may do with a computer.
func (c *OrgComputers) Get(id string) (Backend, error) {
	for _, o := range c.all() {
		if o.host.id() == id && o.client != nil {
			return member{viewOnly{o.client}}, nil
		}
	}
	return nil, errors.New("Nothing on this computer is shared with you anymore.")
}

// Screen returns the connection to a computer whose screen the user may see. Only a window of the app may use it.
func (c *OrgComputers) Screen(id string) (*Client, error) {
	for _, o := range c.all() {
		if o.host.id() == id && o.client != nil {
			if offer, _ := o.client.offered(); offer.Watch {
				return o.client, nil
			}
		}
	}
	return nil, errors.New("The screen of this computer is not shared with you anymore.")
}

// Retry connects right away.
func (c *OrgComputers) Retry(id string) {
	for _, o := range c.all() {
		if o.host.id() == id && o.client != nil {
			o.client.Retry()
		}
	}
}

// Trust takes the other key of a computer, once the user has asked whose it is. Over the internet, they still compare a code.
func (c *OrgComputers) Trust(id string) error {
	c.setting.Lock()
	defer c.setting.Unlock()
	list := c.all()
	i := slices.IndexFunc(list, func(o *orgClient) bool { return o.host.id() == id })
	if i < 0 {
		return errors.New("Nothing on this computer is shared with you anymore.")
	}
	if err := c.keepPin(list[i].host.pin()); err != nil {
		return err
	}
	hosts := make([]OrgHost, len(list))
	for i, o := range list {
		hosts[i] = o.host
	}
	c.setLocked(hosts)
	return nil
}

// SetPresence is the one of Computers. Each computer only learns about a place on it.
func (c *OrgComputers) SetPresence(project, terminal string, hide bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.place = place{project: project, terminal: terminal, hide: hide}
	for _, o := range c.list {
		if o.client != nil {
			o.client.SetPresence(c.place.on(o.host.id()))
		}
	}
}

// People returns who is connected to each computer, by its ID.
func (c *OrgComputers) People() map[string][]api.Someone {
	out := map[string][]api.Someone{}
	for _, o := range c.all() {
		if o.client != nil {
			list := o.client.People()
			for i, p := range list {
				if p.Person.Name == "" && !p.You {
					list[i].Person.Name = cmp.Or(o.host.Person, o.host.Name) // guests are not told about the owner's computers
				}
			}
			if len(list) > 0 {
				out[o.host.id()] = list
			}
		}
	}
	return out
}

// DialGuest is the real OrgConfig.Open. It connects in the local network or a VPN, whatever the server says.
func DialGuest(ctx context.Context, to []netip.Addr, port int) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, OpenTimeout)
	defer cancel()
	return dialAny(ctx, to, port, h3.DialGuest)
}

// asGuest is how a Client connects to a computer of somebody else.
type asGuest struct {
	of   *OrgComputers
	host OrgHost
}

var errNoOrgAnswer = &Error{Message: "The computer does not answer. It may be off or in another network, or nothing on it is shared with you anymore. Both computers have to be in the same network or VPN, and FoxTerm has to be open there with remote access turned on."}

func (g *asGuest) addresses() (to []netip.Addr) {
	for _, text := range g.host.Addresses {
		if a, err := netip.ParseAddr(text); err == nil && access.AllowedAddr(a) && !a.Unmap().IsLoopback() && len(to) < maxOrgTried {
			to = append(to, a.Unmap())
		}
	}
	return to
}

// prove connects, and makes sure that it is the right computer.
func (g *asGuest) prove(ctx context.Context, open func(context.Context) (net.Conn, error)) (o opened, err error) {
	key, der, err := g.of.cfg.Cert(g.host.Account, g.host.Org)
	if err != nil {
		return o, err
	}
	raw, err := open(ctx)
	if err != nil {
		return o, err
	}
	var why error
	o.conn, err = wire.GuestClient(ctx, raw, key, g.host.Org, der, func(shown []*x509.Certificate) error {
		o.who, why = g.check(shown)
		return why
	})
	if err != nil {
		raw.Close()
		if why != nil {
			err = &Error{Message: why.Error()}
		}
	}
	return o, err
}

var errOtherComputer = errors.New("Another computer has answered at this address.")

// check accepts only the computer that the user sees in the list.
func (g *asGuest) check(shown []*x509.Certificate) (guests.Visitor, error) {
	who, err := g.of.cfg.Members.Identify(g.host.Org, shown, cert.Host)
	switch {
	case errors.Is(err, cert.ErrClock):
		return who, errors.New("The certificate of the other computer is not valid at this time. Check the clock of both computers.")
	case errors.Is(err, guests.ErrRemoved):
		return who, errors.New("The other computer is not in the organization anymore.")
	case errors.Is(err, guests.ErrSuspended):
		return who, errors.New("The organization has a new key. Compare and accept it first, in Settings > Organizations.")
	case err != nil:
		return who, errOtherComputer
	case who.Account != g.host.Account || who.Member != g.host.Member || who.Device != g.host.Device:
		return who, errOtherComputer
	}
	return who, nil
}

// keep exchanges new certificates while a connection is open, and ends it once the other computer is not trusted anymore.
func (g *asGuest) keep(l *link, who guests.Visitor, direct bool) {
	_, told, err := g.of.cfg.Cert(g.host.Account, g.host.Org)
	if err != nil {
		told = nil
	}
	tick := time.NewTicker(trustEvery)
	defer tick.Stop()
	for {
		select {
		case <-tick.C:
		case <-l.done:
			return
		}
		if err := g.of.cfg.Members.Look(who); err != nil || direct && !g.of.cfg.Members.Direct(g.host.place()) {
			l.close(errLost)
			return
		}
		_, der, err := g.of.cfg.Cert(g.host.Account, g.host.Org)
		if err != nil || string(der) == string(told) && time.Until(who.Until) > cert.Tolerance*3 {
			continue
		}
		var theirs api.CertArgs
		ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
		err = l.call(ctx, api.Renew, api.CertArgs{Cert: der}, &theirs)
		cancel()
		if err != nil {
			continue // the old one is still good for a while
		}
		told = der
		if x, err := x509.ParseCertificate(theirs.Cert); err == nil {
			if next, err := g.check([]*x509.Certificate{x}); err == nil && next.Until.After(who.Until) {
				who = next
			}
		}
	}
}

// shared takes the projects of somebody else, with only what a guest is told, in a form that the window can show.
func (g *asGuest) shared(data []byte) (out []session.Project, roles map[string]access.Role, ok bool) {
	var list []api.SharedProject
	if json.Unmarshal(data, &list) != nil {
		return nil, nil, false
	}
	out, roles = []session.Project{}, map[string]access.Role{}
	for _, p := range list[:min(len(list), maxProjects)] {
		one := session.Project{ID: p.ID, Name: cmp.Or(access.CleanName(p.Name), "Unnamed"), Terminals: []session.Info{}}
		for _, t := range p.Terminals[:min(len(p.Terminals), maxSessions)] {
			if t.ID == "" || len(t.ID) > maxOrgID || !slices.Contains([]session.Kind{session.Claude, session.Codex, session.Shell}, t.Kind) {
				continue
			}
			i := session.Info{ID: t.ID, ProjectID: p.ID, Project: one.Name, Kind: t.Kind, Name: cmp.Or(access.CleanName(t.Name), "Unnamed"), Status: t.Status}
			if p.Role == access.Full {
				i.Resumable, i.Controller, i.ConfirmID, i.Question = t.Resumable, access.CleanName(t.Controller), access.CleanName(t.ConfirmID), t.Question
			}
			one.Terminals = append(one.Terminals, i)
		}
		if p.ID != "" && len(p.ID) <= maxOrgID {
			out, roles[p.ID] = append(out, one), p.Role
		}
	}
	return out, roles, true
}
