package bootstrap

import (
	"context"
	"crypto/ed25519"
	"errors"
	"log"
	"net"
	"net/netip"
	"os"
	"runtime"
	"sync"
	"sync/atomic"

	"github.com/wailsapp/wails/v3/pkg/application"

	"foxterm/internal/adapter/remote/client"
	"foxterm/internal/adapter/remote/host"
	"foxterm/internal/adapter/ui"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/org"
	"foxterm/internal/infra/hostkeys"
	"foxterm/internal/infra/local"
	"foxterm/internal/infra/orgserver"
	"foxterm/internal/usecase/guests"
	"foxterm/internal/usecase/orgs"
	"foxterm/internal/usecase/sessions"
	"foxterm/protocol/api"
	"foxterm/protocol/cert"
)

// organizationsOn shows what is not released yet.
func organizationsOn() bool { return os.Getenv("FOXTERM_ORGANIZATIONS") == "1" }

// team is all that has to do with the members of organizations: who they are, what is shared with them, and what they share.
type team struct {
	orgs   *orgs.Service
	guests *guests.Store // nil where organizations are refused, and then nobody gets in
	others *client.OrgComputers
	relays *host.Relays // the ways in over the internet
	ways   *tickets

	manager *sessions.Manager
	remote  *host.Switch // set after newTeam
	window  *ui.App
	changed chan struct{} // the organizations, or the computers in them
	stop    context.CancelFunc
	running sync.WaitGroup
	started atomic.Bool
	setting sync.Mutex // see setRelays
}

// newTeam reads what there is. inSession says whether an AI session has started this app, which could then use a login of
// the user, or a server that the user does not know about.
func newTeam(vault hostkeys.Vault, window *ui.App, manager *sessions.Manager, version string, inSession bool) *team {
	t := &team{manager: manager, window: window, changed: make(chan struct{}, 1)}
	refused := refuseOrganizations(organizationsOn(), inSession)
	if refused == nil {
		var err error
		t.guests, err = guests.Open(guests.Config{Grants: vault.File("grants.json"), Known: vault.File("known.json"), Met: vault.File("met.json"), Internet: vault.File("internet.json"), Screens: vault.File("screens.json"), OnChange: t.sharingChanged})
		if err != nil {
			log.Printf("cannot share with others: %v", err)
			t.guests, refused = nil, err
		}
	}
	name, err := os.Hostname()
	if err != nil || name == "" {
		name = "computer"
	}
	cfg := orgs.Config{
		Saved: vault.File("accounts.json"), Keys: vault, Server: orgserver.New(nil),
		Receive: func() (org.Receiver, error) {
			return orgserver.Receive(func(c net.Conn) bool {
				return orgserver.FromAgent(c, func(pid int) bool { return manager.HasAgent([]int{pid}) })
			})
		},
		Open:   func(address string) error { return application.Get().Browser.OpenURL(address) },
		Refuse: func() error { return refused },
		Device: name, System: runtime.GOOS, OnChange: t.orgsChanged,
		Memberships: vault.File("memberships.json"), Report: t.report,
	}
	if t.guests != nil {
		cfg.Sharing = t.guests // otherwise an interface that is not nil
	}
	t.orgs = orgs.New(cfg)
	if t.guests != nil {
		if err := t.orgs.Tidy(); err != nil {
			log.Printf("cannot share with others: %v", err)
			t.guests, refused = nil, err // no guests are let in, see gate
		}
	}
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

func refuseOrganizations(on, inSession bool) error {
	switch {
	case inSession:
		return errors.New("Organizations are not available in a FoxTerm that was started from an AI session.")
	case !on:
		return errors.New("Organizations are not ready yet.")
	}
	return nil
}

// gate is for the connections of guests, or nil if there are none.
func (t *team) gate() *host.Sharing {
	if t.guests == nil {
		return nil
	}
	return &host.Sharing{Store: t.guests, OnMeet: t.window.GuestMet, OnAsk: t.window.GuestAsks, OnScreen: t.window.GuestSeesScreen, NoScreens: t.ways.noScreens, Hole: t.ways.digForGuest, OnEvent: t.orgs.Happened, Cert: func(organization string) (ed25519.PrivateKey, []byte, error) {
		return t.orgs.Certificate("", organization, cert.Host)
	}}
}

// listen opens the port. The way in for guests does not even answer as long as nothing is shared.
func (t *team) listen(port int, admit func(from, to netip.Addr) error) (net.Listener, error) {
	if t.guests == nil {
		return listenRemote(port, admit, nil)
	}
	return listenRemote(port, admit, t.guests.Shares)
}

func (t *team) orgsChanged() {
	t.window.OrganizationsChanged()
	t.setRelays()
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
	if err := t.guests.Take(func(g access.Grant) bool { return g.Project == id }); err != nil {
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
	ctx, stop := context.WithCancel(context.Background())
	t.stop = stop
	if t.guests == nil {
		return
	}
	t.started.Store(true)
	t.setRelays()
	t.running.Go(func() { t.orgs.Run(ctx) })
	t.running.Go(func() {
		for {
			if list, err := t.orgs.Memberships(); err == nil {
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
				out = append(out, client.OrgHost{Account: m.Account, Org: m.Org, Member: h.Member, Device: h.Device})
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
	return &client.Internet{Open: t.ways.toHost, Hole: t.ways.digToHost, Direct: t.guests.Direct, Hosts: func() []client.OrgHost {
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
	t.relays.Close()
	t.others.Close()
}
