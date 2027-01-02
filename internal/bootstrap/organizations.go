package bootstrap

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/wailsapp/wails/v3/pkg/application"

	"foxterm/internal/adapter/remote/client"
	"foxterm/internal/adapter/remote/host"
	"foxterm/internal/adapter/ui"
	"foxterm/internal/domain/org"
	domain "foxterm/internal/domain/wiki"
	"foxterm/internal/infra/boardfiles"
	"foxterm/internal/infra/hostkeys"
	"foxterm/internal/infra/local"
	"foxterm/internal/infra/orgserver"
	"foxterm/internal/infra/procenv"
	"foxterm/internal/infra/wikifiles"
	"foxterm/internal/usecase/board"
	"foxterm/internal/usecase/bots"
	"foxterm/internal/usecase/guests"
	"foxterm/internal/usecase/orgs"
	"foxterm/internal/usecase/sessions"
	"foxterm/internal/usecase/wiki"
	"foxterm/protocol/api"
	"foxterm/protocol/cert"
)

// needsOrganization reports whether FoxTerm is locked without an organization. A build that somebody has made to work on
// FoxTerm is not, unless they want to see that too.
func needsOrganization(version string) bool {
	return version != DevVersion || procenv.DevLock()
}

// team is all that has to do with the members of organizations: who they are, what is shared with them, and what they share.
type team struct {
	orgs   *orgs.Service
	guests *guests.Store // nil where organizations are refused, and then nobody gets in
	others *client.OrgComputers
	relays *host.Relays // the ways in over the internet
	wiki   *wiki.Service
	boards *board.Service // nil as long as they do not show, see procenv.Boards
	ways   *tickets

	// door is locked while the user is in no organization, see apply.
	door *orgs.Door

	manager   *sessions.Manager
	remote    *host.Switch      // set after newTeam
	computers *client.Computers // this one too
	window    *ui.App
	changed   chan struct{} // the organizations, the computers in them, or the door
	// locked is what apply has done last. Only apply uses it.
	locked  *bool
	ctx     context.Context
	stop    context.CancelFunc
	running sync.WaitGroup
	started atomic.Bool
	setting sync.Mutex // see setRelays
}

// computerName is how the user finds this computer among the others.
func computerName() string {
	name, err := os.Hostname()
	if err != nil || name == "" {
		return "computer"
	}
	return name
}

// newTeam reads what there is. inSession says whether an AI session has started this app, which could then use a login of
// the user, or a server that the user does not know about.
func newTeam(vault hostkeys.Vault, window *ui.App, manager *sessions.Manager, helpers *bots.Service, isAgent func(pid int) bool, version string, inSession bool) *team {
	t := &team{manager: manager, window: window, changed: make(chan struct{}, 1)}
	refused := refuseOrganizations(inSession)
	if refused == nil {
		var err error
		t.guests, err = guests.Open(guests.Config{Grants: vault.File("grants.json"), Known: vault.File("known.json"), Met: vault.File("met.json"), Internet: vault.File("internet.json"), Screens: vault.File("screens.json"), Homes: vault.File("homes.json"), OnChange: t.sharingChanged})
		if err != nil {
			log.Printf("cannot share with others: %v", err)
			t.guests, refused = nil, unreadable(vault, err)
		}
	}
	name := computerName()
	call := func(ctx context.Context, account, method, path string, in, out any) error {
		return t.orgs.Call(ctx, account, method, path, in, out)
	}
	refuse := func() error {
		if refused != nil {
			return refused // what it has is on this computer already
		}
		return t.refused()
	}
	t.wiki = wiki.New(wiki.Config{
		Store: wikifiles.Store(filepath.Join(filepath.Dir(string(vault)), "wiki")), Folders: wikifiles.Folders{}, NewID: rand.Text, OnChange: window.WikiChanged,
		Call: call, Refuse: refuse,
		Home: t.wikiOf, OnQuestion: window.WikiAsks,
		Agents: func(p domain.Place) error {
			if t.guests != nil && t.guests.Policy(p.Account, p.Org).NoWikiAgents {
				return errWikiAgents
			}
			return nil
		},
	})
	cfg := orgs.Config{
		Wiki:  t.wiki,
		Bots:  helpers,
		Saved: vault.File("accounts.json"), Keys: vault, Server: orgserver.New(nil),
		Receive: func() (org.Receiver, error) {
			return orgserver.Receive(func(c net.Conn) bool {
				return orgserver.FromAgent(c, isAgent)
			})
		},
		Open:   func(address string) error { return application.Get().Browser.OpenURL(address) },
		Refuse: func() error { return refused },
		Device: name, System: runtime.GOOS, OnChange: t.orgsChanged,
		Memberships: vault.File("memberships.json"), Report: t.report, Shown: vault.File("shown.json"),
	}
	if t.guests != nil {
		cfg.Sharing = t.guests // otherwise an interface that is not nil
	}
	if procenv.Boards() {
		t.boards = board.New(board.Config{
			Store: boardfiles.New(filepath.Join(filepath.Dir(string(vault)), "boards")), Folders: boardfiles.Folders{}, NewID: rand.Text, OnChange: window.BoardChanged,
			Call: call, Refuse: refuse,
		})
		cfg.Boards = t.boards
	}
	t.orgs = orgs.New(cfg)
	if t.guests != nil {
		if err := t.orgs.Tidy(); err != nil {
			log.Printf("cannot share with others: %v", err)
			t.guests, refused = nil, unreadable(vault, err) // no guests are let in, see gate
		}
	}
	if err := t.orgs.TidyWiki(); err != nil {
		log.Printf("cannot remove the wiki of an account that is gone: %v", err)
	}
	t.door = orgs.NewDoor(func() orgs.Lock {
		if !needsOrganization(version) {
			return orgs.Lock{}
		}
		return t.orgs.Lock()
	})
	ways := &tickets{orgs: t.orgs, had: map[ticketKey]ticket{}, off: map[guests.Place]bool{}}
	t.ways = ways
	t.relays = host.NewRelays(host.RelaysConfig{Dial: ways.asHost, Serve: func(ctx context.Context, c net.Conn, p guests.Place) { t.remote.ServeRelayed(ctx, c, p) }, OnChange: window.OrganizationsChanged})
	t.others = client.NewOrgComputers(client.OrgConfig{
		App: version, Name: name, Open: client.DialGuest, OpenRelay: ways.toHost, Hole: ways.digToHost, Members: t.guests, Pins: vault.File("pins.json"),
		Cert: func(account, organization string) (ed25519.PrivateKey, []byte, error) {
			return t.orgs.Certificate(account, organization, cert.Client)
		},
		OnOutput: window.Output, OnChange: window.OrgComputersChanged, OnPresence: window.PeopleChanged,
		OnControl: window.ControlChanged, OnControlNews: window.News, OnDraft: window.Draft,
	})
	return t
}

var errWikiAgents = errors.New("This organization does not let agents use its wiki. An Owner or Admin can change that in its policy.")

// wikiOf returns the wiki of the organization that the window shows a project under.
func (t *team) wikiOf(project string) (wiki.Home, error) {
	list, err := t.orgs.Choices()
	if err != nil {
		return wiki.Home{}, err
	}
	if len(list) == 0 || t.guests == nil {
		return wiki.Home{}, errors.New("You are in no organization, so there is no wiki.")
	}
	home := t.guests.Home(project)
	at := max(0, slices.IndexFunc(list, func(c orgs.Choice) bool { return c.Account == home.Account && c.Org == home.Org }))
	return wiki.Home{Place: domain.Place{Account: list[at].Account, Org: list[at].Org}, Name: list[at].Name}, nil
}

func refuseOrganizations(inSession bool) error {
	if inSession {
		return errors.New("This FoxTerm was started from an AI session, which must not use your organizations. Quit it, and start FoxTerm yourself.")
	}
	return nil
}

// unreadable says where to look, because FoxTerm stays locked until this is solved.
func unreadable(folder hostkeys.Vault, err error) error {
	return fmt.Errorf("FoxTerm cannot read what it has saved about your organizations, in the folder %s: %w", folder, err)
}

// refused returns why nobody may use the terminals now. Before there is a team, nobody may.
func (t *team) refused() error {
	if t == nil || t.door == nil {
		return orgs.ErrLocked
	}
	return t.door.Refused()
}

// apply closes all ways to the terminals of this computer, and from here to others, or opens them again. The programs do not
// notice it.
func (t *team) apply(l orgs.Lock) {
	t.window.OrganizationsChanged()
	if t.locked != nil && *t.locked == l.Locked {
		return // only the reason or the time is different
	}
	t.locked = &l.Locked
	t.wake() // the computers of others
	t.window.SessionsChanged()
	if l.Locked {
		t.manager.CloseViewers()
		var all sync.WaitGroup
		all.Go(func() { _ = t.remote.Set(false, 0) })
		all.Go(t.computers.Close)
		all.Wait()
		return
	}
	if err := t.computers.Start(); err != nil {
		log.Printf("cannot connect to other computers: %v", err)
	}
	t.letIn()
}

// letIn turns on remote access if the user wants that. The app also works without it, and the settings page shows the error.
func (t *team) letIn() {
	if on, port := t.window.RemoteAccess(); on && t.refused() == nil {
		if err := t.remote.Set(true, port); err != nil {
			log.Printf("cannot turn on remote access: %v", err)
		}
	}
}

// gate is for the connections of guests, or nil if there are none.
func (t *team) gate() *host.Sharing {
	if t.guests == nil {
		return nil
	}
	return &host.Sharing{Store: t.guests, OnMeet: t.window.GuestMet, OnAsk: t.window.GuestAsks, OnOwn: t.window.OwnJoined, OnScreen: t.window.GuestSeesScreen, NoScreens: t.ways.noScreens, Hole: t.ways.digForGuest, OnEvent: t.orgs.Happened, Cert: func(organization string) (ed25519.PrivateKey, []byte, error) {
		return t.orgs.Certificate("", organization, cert.Host)
	}}
}

// listen opens the port. The way in for guests does not even answer as long as nothing is shared.
func (t *team) listen(port int, admit func(from, to netip.Addr) error) (net.Listener, error) {
	if err := t.refused(); err != nil {
		return nil, err // whatever the settings say
	}
	if t.guests == nil {
		return listenRemote(port, admit, nil)
	}
	return listenRemote(port, admit, t.guests.Shares)
}

func (t *team) orgsChanged() {
	t.window.OrganizationsChanged()
	t.setRelays()
	t.door.Changed()
	t.wake()
}

func (t *team) wake() {
	select {
	case t.changed <- struct{}{}:
	default:
	}
}

// remoteChanged also tells the others, who can only connect while remote access is on.
func (t *team) remoteChanged() {
	t.window.RemoteChanged()
	t.setRelays()
	t.orgs.ShareChanged()
}

// sharingChanged ends the access of guests first.
func (t *team) sharingChanged() {
	t.remote.GuestsChanged()
	t.setRelays()
	t.window.OrganizationsChanged()
	t.orgs.ShareChanged()
}

func (t *team) mustConfirm(projectID string) bool {
	return t != nil && t.guests != nil && t.guests.AgentsConfirm(projectID)
}

// projectRemoved forgets who a project was shared with. It gives no access anymore, and the page would not show it.
func (t *team) projectRemoved(id string) {
	if t == nil || t.guests == nil {
		return
	}
	if err := t.guests.ForgetProject(id); err != nil {
		log.Printf("cannot forget who a project was shared with: %v", err)
	}
}

func (t *team) report(account, organization string) api.HostReport {
	addrs, err := local.Addrs()
	if err != nil {
		log.Printf("cannot find the addresses of this computer: %v", err)
	}
	return t.guests.Report(account, organization, t.manager.Projects(), addrs, t.remote.Port())
}

// setRelays connects to the relays that are needed now, and to no other. Without remote access, there is none.
func (t *team) setRelays() {
	if !t.started.Load() || t.guests == nil {
		return
	}
	t.setting.Lock() // otherwise an older list could be the last one
	defer t.setting.Unlock()
	var places []guests.Place
	if t.remote.Port() > 0 {
		places = t.guests.OnInternet()
	}
	t.relays.Set(places)
}

func (t *team) start() {
	t.ctx, t.stop = context.WithCancel(context.Background())
	ctx := t.ctx
	if t.guests == nil {
		return
	}
	t.started.Store(true)
	t.setRelays()
	t.running.Go(func() { t.orgs.Run(ctx) })
	t.running.Go(func() {
		for {
			if t.refused() != nil {
				t.others.Set(nil)
			} else if list, err := t.orgs.Memberships(); err == nil {
				t.others.Set(orgHosts(list))
			}
			select {
			case <-t.changed:
			case <-ctx.Done():
				return
			}
		}
	})
}

// guard keeps to what the door says, from when the window can show it.
func (t *team) guard() { t.running.Go(func() { t.door.Run(t.ctx, t.apply) }) }

func orgHosts(list []orgs.Membership) []client.OrgHost {
	var out []client.OrgHost
	for _, m := range list {
		for _, h := range m.Hosts {
			if h.Own {
				continue // see ownHosts
			}
			out = append(out, client.OrgHost{Account: m.Account, Org: m.Org, Organization: m.Name, Name: h.Name, Person: h.Person, Email: h.Email,
				Member: h.Member, Device: h.Device, Addresses: h.Addresses, Port: h.Port, Relay: h.Relay})
		}
	}
	return out
}

// ownHosts are the other computers of the user that they let connect over the internet.
func ownHosts(list []orgs.Membership) []client.OrgHost {
	var out []client.OrgHost
	for _, m := range list {
		for _, h := range m.Hosts {
			if h.Own && h.Member == m.Member {
				out = append(out, client.OrgHost{Account: m.Account, Org: m.Org, Organization: m.Name, Name: h.Name, Member: h.Member, Device: h.Device})
			}
		}
	}
	return out
}

// internet is how this computer reaches those.
func (t *team) internet() *client.Internet {
	if t.guests == nil {
		return nil
	}
	return &client.Internet{Addrs: local.Addrs, Open: t.ways.toHost, Identify: t.guests.Identify, Cert: func(account, organization string) (ed25519.PrivateKey, []byte, error) {
		return t.orgs.Certificate(account, organization, cert.Client)
	}, Hole: t.ways.digToHost, Direct: t.guests.Direct, Hosts: func() []client.OrgHost {
		list, err := t.orgs.Memberships()
		if err != nil {
			return nil
		}
		return ownHosts(list)
	}}
}

func (t *team) close() {
	if t.stop != nil {
		t.stop()
	}
	t.running.Wait()
	t.wiki.Close()
	if t.boards != nil {
		t.boards.Close()
	}
	t.relays.Close()
	t.others.Close()
}
