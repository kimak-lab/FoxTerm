package ui

import (
	"cmp"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/wailsapp/wails/v3/pkg/application"

	"foxterm/internal/adapter/remote/client"
	"foxterm/internal/adapter/remote/host"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/locale"
	"foxterm/internal/domain/session"
	"foxterm/internal/domain/shown"
	"foxterm/internal/usecase/guests"
	"foxterm/internal/usecase/notices"
	"foxterm/internal/usecase/orgs"
	"foxterm/internal/usecase/sessions"
	"foxterm/protocol/api"
)

// OrganizationsService is the API for the servers of organizations. Only the UI has it: over MCP, an agent could use the
// rights of the user there, or share a project. Nothing is sent to a server before the user signs in to it.
type OrganizationsService struct {
	// lang is the language of the dialogs.
	lang func() locale.Lang
	orgs *orgs.Service
	door *orgs.Door
	// guests is nil where nothing can be shared.
	guests    *guests.Store
	computers *client.OrgComputers
	host      *host.Switch
	relays    *host.Relays
	screens   *screenWindows
	// projects returns the ones of this computer, and modes how much the AI CLIs in one may do.
	projects func() []session.Project
	modes    func(projectID string) []sessions.Mode
}

// Lock says whether FoxTerm is locked, and why. The event "organizations" comes when that has changed.
func (s *OrganizationsService) Lock() orgs.Lock { return s.door.Now() }

// Found makes an organization with the user as its Owner. secret is the code of a server that nobody runs yet, or "".
func (s *OrganizationsService) Found(ctx context.Context, account, secret, name string) (api.Accepted, error) {
	return s.orgs.Found(ctx, account, secret, name)
}

// Choices returns the organizations, and which one the window shows.
func (s *OrganizationsService) Choices() ([]orgs.Choice, error) { return s.orgs.Choices() }

// Show keeps which organization the window shows.
func (s *OrganizationsService) Show(account, org string) error { return s.orgs.Show(account, org) }

// AgentShow is the data of the "session-shown" event. The page finds the terminal by its name, as after a click on a
// notification.
type AgentShow struct {
	ProjectID string `json:"projectId"`
	Name      string `json:"name"`
	Maximize  bool   `json:"maximize"`
}

// ShowTerminal is for agents too. The page decides whether to ask the user first.
func (a *App) ShowTerminal(projectID, name string, maximize bool) {
	a.app.Event.Emit("session-shown", AgentShow{projectID, name, maximize})
}

// Organizations and the methods below are for agents, see shown.Window. They can only change what the window shows, and
// where a new project belongs: OrganizationsService stays with the UI.
func (a *App) Organizations() ([]shown.Organization, error) {
	list, err := a.parts.Organizations.Choices()
	out := make([]shown.Organization, len(list))
	for i, c := range list {
		out[i] = shown.Organization{Name: c.Name, Shown: c.Shown}
	}
	return out, err
}

func (a *App) FindOrganization(name string) (shown.Organization, error) {
	c, err := a.parts.Organizations.Named(name)
	return shown.Organization{Name: c.Name, Shown: c.Shown}, err
}

// PlaceProject refuses a project that already belongs to an organization: moving one ends what is shared of it, which only
// the user decides.
func (a *App) PlaceProject(projectID, organization string) error {
	c, err := a.parts.Organizations.Named(organization)
	if err != nil {
		return err
	}
	return placeProject(a.parts.Guests, projectID, guests.Place{Account: c.Account, Org: c.Org})
}

func placeProject(store *guests.Store, projectID string, to guests.Place) error {
	if store == nil {
		return errNotSharing
	}
	if store.Home(projectID) != (guests.Place{}) {
		return errors.New("This project already belongs to an organization. Only the user can move it, in the app window.")
	}
	return store.SetHome(projectID, to)
}

// ShowOrganization also tells the page, which follows.
func (a *App) ShowOrganization(name string) (shown.Organization, error) {
	c, err := a.parts.Organizations.ShowNamed(name)
	if err != nil {
		return shown.Organization{}, err
	}
	a.app.Event.Emit("organization-shown", c)
	return shown.Organization{Name: c.Name, Shown: true}, nil
}

// OrganizationOf gives the same names as Organizations, also if two have the same one.
func (a *App) OrganizationOf(projectID string) string {
	return organizationOf(a.parts.Guests, func() ([]orgs.Membership, error) {
		list, err := a.parts.Organizations.Choices()
		out := make([]orgs.Membership, len(list))
		for i, c := range list {
			out[i] = orgs.Membership{Account: c.Account, Org: c.Org, Name: c.Name}
		}
		return out, err
	}, projectID)
}

// Accounts returns the servers that the user has signed in to, without asking them.
func (s *OrganizationsService) Accounts() ([]orgs.Account, error) { return s.orgs.Accounts() }

// SignIn opens the browser, and waits until the user is done there. It returns the ID of the account.
func (s *OrganizationsService) SignIn(ctx context.Context, address string) (string, error) {
	return s.orgs.SignIn(ctx, address)
}

// Look asks a server who the user is there.
func (s *OrganizationsService) Look(ctx context.Context, account string) (orgs.View, error) {
	return s.orgs.Look(ctx, account)
}

// SignOut also deletes the chats with bots on this computer that the server has, with removeBots.
func (s *OrganizationsService) SignOut(ctx context.Context, account string, removeBots bool) error {
	return s.orgs.SignOut(ctx, account, removeBots)
}

// Forget removes an account only from this computer, for a server that does not answer.
func (s *OrganizationsService) Forget(account string, removeBots bool) error {
	return s.orgs.Forget(account, removeBots)
}

func (s *OrganizationsService) RevokeDevice(ctx context.Context, account, device string) error {
	return s.orgs.RevokeDevice(ctx, account, device)
}

func (s *OrganizationsService) LookAtInvitation(ctx context.Context, link string) (orgs.InvitationState, error) {
	return s.orgs.LookAtInvitation(ctx, link)
}

func (s *OrganizationsService) Accept(ctx context.Context, account, link string) (api.Accepted, error) {
	return s.orgs.Accept(ctx, account, link)
}

func (s *OrganizationsService) Organization(ctx context.Context, account, org string) (api.OrganizationDetails, error) {
	return s.orgs.Organization(ctx, account, org)
}

func (s *OrganizationsService) DeleteOrganization(ctx context.Context, account, org string) error {
	return s.orgs.DeleteOrganization(ctx, account, org)
}

// Reviewed tells the server that an Owner has looked at the members after a backup was restored.
func (s *OrganizationsService) Reviewed(ctx context.Context, account, org string) error {
	return s.orgs.Reviewed(ctx, account, org)
}

func (s *OrganizationsService) Invite(ctx context.Context, account, org string, who api.InviteRequest) (api.Invitation, error) {
	return s.orgs.Invite(ctx, account, org, who)
}

// CancelInvitation also refuses whoever waits with it.
func (s *OrganizationsService) CancelInvitation(ctx context.Context, account, org, invitation string) error {
	return s.orgs.CancelInvitation(ctx, account, org, invitation)
}

func (s *OrganizationsService) Approve(ctx context.Context, account, org, invitation string) error {
	return s.orgs.Approve(ctx, account, org, invitation)
}

func (s *OrganizationsService) SetRole(ctx context.Context, account, org, member string, role api.Role) error {
	return s.orgs.SetRole(ctx, account, org, member, role)
}

// RemoveMember also lets the user leave.
func (s *OrganizationsService) RemoveMember(ctx context.Context, account, org, member string) error {
	return s.orgs.RemoveMember(ctx, account, org, member)
}

func (s *OrganizationsService) MemberDevices(ctx context.Context, account, org, member string) ([]api.Device, error) {
	return s.orgs.MemberDevices(ctx, account, org, member)
}

// SaveGroup makes a group if group is empty.
func (s *OrganizationsService) SaveGroup(ctx context.Context, account, org, group string, r api.GroupRequest) (api.Group, error) {
	return s.orgs.SaveGroup(ctx, account, org, group, r)
}

func (s *OrganizationsService) DeleteGroup(ctx context.Context, account, org, group string) error {
	return s.orgs.DeleteGroup(ctx, account, org, group)
}

func (s *OrganizationsService) SetPolicy(ctx context.Context, account, org string, p api.Policy) error {
	return s.orgs.SetPolicy(ctx, account, org, p)
}

// Directory is the state of the directory of the company, for Owners.
func (s *OrganizationsService) Directory(ctx context.Context, account, org string) (api.Directory, error) {
	return s.orgs.Directory(ctx, account, org)
}

// ConnectDirectory turns it on, or makes a new token if it is on. The answer is the only one with the token.
func (s *OrganizationsService) ConnectDirectory(ctx context.Context, account, org string, again bool) (api.Directory, error) {
	return s.orgs.ConnectDirectory(ctx, account, org, again)
}

func (s *OrganizationsService) DisconnectDirectory(ctx context.Context, account, org string) error {
	return s.orgs.DisconnectDirectory(ctx, account, org)
}

// Log returns the entries before one, or the newest ones if before is 0.
func (s *OrganizationsService) Log(ctx context.Context, account, org string, before int64) ([]api.LogEntry, error) {
	return s.orgs.Log(ctx, account, org, before, 50)
}

// ExportLog asks where to, and writes the whole log there as JSON Lines. It returns false if the user has cancelled.
func (s *OrganizationsService) ExportLog(ctx context.Context, account, org, name string) (bool, error) {
	home, _ := os.UserHomeDir()
	path, err := application.Get().Dialog.SaveFile().
		SetMessage(locale.T(langOf(s.lang), "Export the log")).
		SetDirectory(home).
		SetFilename(logName(name, time.Now())).
		CanCreateDirectories(true).
		PromptForSingleSelection()
	if err != nil || path == "" {
		return false, err
	}
	// What is there stays until the whole log is here.
	f, err := os.CreateTemp(filepath.Dir(path), ".foxterm-log-*")
	if err != nil {
		return false, err
	}
	defer os.Remove(f.Name())
	if err := errors.Join(s.orgs.WriteLog(ctx, account, org, f), f.Close()); err != nil {
		return false, err
	}
	return true, os.Rename(f.Name(), path)
}

// logName is a file name for the log of an organization on every system.
func logName(org string, now time.Time) string {
	plain := strings.Map(func(r rune) rune {
		if r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
			return unicode.ToLower(r)
		}
		return '-'
	}, org)
	return cmp.Or(strings.Trim(plain[:min(len(plain), 40)], "-"), "organization") + "-log-" + now.Format("2006-01-02") + ".jsonl"
}

// Claim makes the user the operator of a server that has none yet, with the code from its log.
func (s *OrganizationsService) Claim(ctx context.Context, account, code string) error {
	return s.orgs.Claim(ctx, account, code)
}

// AllOrganizations is only for operators, like the methods after it.
func (s *OrganizationsService) AllOrganizations(ctx context.Context, account string) ([]api.Organization, error) {
	return s.orgs.AllOrganizations(ctx, account)
}

func (s *OrganizationsService) CreateOrganization(ctx context.Context, account string, org api.NewOrganization) (api.Invitation, error) {
	return s.orgs.CreateOrganization(ctx, account, org)
}

func (s *OrganizationsService) Confirm(ctx context.Context, account, org string) error {
	return s.orgs.KnowOwners(ctx, account, org)
}

func (s *OrganizationsService) Appoint(ctx context.Context, account, org, email string) (api.Invitation, error) {
	return s.orgs.Appoint(ctx, account, org, email)
}

// Memberships returns the organizations of all servers, as far as this computer knows them.
func (s *OrganizationsService) Memberships() ([]orgs.Membership, error) { return s.orgs.Memberships() }

// AcceptKey takes the new key of an organization, once the user has compared the fingerprint that the page shows.
func (s *OrganizationsService) AcceptKey(account, org, fingerprint string) error {
	return s.orgs.AcceptKey(account, org, fingerprint)
}

// Computers returns the ones of other members that share something with the user. SessionService shows their terminals.
func (s *OrganizationsService) Computers() []client.OrgState { return s.computers.List() }

// RetryComputer connects right away.
func (s *OrganizationsService) RetryComputer(id string) { s.computers.Retry(id) }

// TrustComputer takes the other key of a computer, once the user has asked whose it is.
func (s *OrganizationsService) TrustComputer(id string) error { return s.computers.Trust(id) }

// ConfirmCode says that the user has seen the same code on the computer of the other member.
func (s *OrganizationsService) ConfirmCode(id, code string) { s.computers.SameCode(id, code) }

// Internet is what the page shows about connections over the internet to this computer, for one organization.
type Internet struct {
	guests.Place
	On bool `json:"on"`
	// Direct means that connections may leave the relay.
	Direct bool `json:"direct"`
	// Own means that the other computers of the user may connect too.
	Own bool `json:"own"`
	// Online means that this computer is connected to the relay, and Problem says why not. Both are empty while there is
	// no reason to be: remote access is off, or nothing is shared.
	Online  bool   `json:"online"`
	Problem string `json:"problem"`
	// NoRelay means that the server of the organization has none.
	NoRelay  bool              `json:"noRelay"`
	Approved []guests.Approval `json:"approved"`
}

func (s *OrganizationsService) Internet(account, org string) Internet {
	out := Internet{Place: guests.Place{Account: account, Org: org}, Approved: []guests.Approval{}}
	if s.guests == nil {
		return out
	}
	out.On, out.Direct, out.Own, out.Approved = s.guests.Internet(out.Place), s.guests.Direct(out.Place), s.guests.Own(out.Place), s.guests.Approvals(out.Place)
	for _, r := range s.relays.State() {
		if r.Place == out.Place {
			out.Online, out.Problem, out.NoRelay = r.Online, r.Problem, r.NoRelay
		}
	}
	return out
}

// SetInternet lets members connect over the internet, or not. Turning it off disconnects whoever has come that way.
func (s *OrganizationsService) SetInternet(account, org string, on bool) error {
	if s.guests == nil {
		return errNotSharing
	}
	return s.guests.SetInternet(guests.Place{Account: account, Org: org}, on)
}

// SetOwn lets the other computers of the user connect over the internet, or not. New ones get in by themselves that way.
func (s *OrganizationsService) SetOwn(account, org string, on bool) error {
	if s.guests == nil {
		return errNotSharing
	}
	return s.guests.SetOwn(guests.Place{Account: account, Org: org}, on)
}

// ScreenShares returns who may see the screen of this computer.
func (s *OrganizationsService) ScreenShares() []guests.ScreenShare {
	if s.guests == nil {
		return []guests.ScreenShare{}
	}
	return s.guests.ScreenShares()
}

// ScreenRequest is who the user has chosen in the window to see the screen.
type ScreenRequest struct {
	Account string `json:"account"`
	Org     string `json:"org"`
	Member  string `json:"member"`
	Name    string `json:"name"`
	Email   string `json:"email"`
	// Control lets them use the mouse and keyboard. Typed is the name that the user has typed for that.
	Control bool      `json:"control"`
	Typed   string    `json:"typed"`
	Expires time.Time `json:"expires"`
}

// ShareScreen lets a member watch what the user shares of the screen now, or with Control, open the whole screen at any time.
func (s *OrganizationsService) ShareScreen(r ScreenRequest) error {
	if s.guests == nil {
		return errNotSharing
	}
	if now := s.host.Screen(); !r.Control && (now == nil || !now.ByHost) {
		return errors.New("Share the screen or a window first.")
	}
	return s.guests.GiveScreen(access.ScreenGrant{
		Guest: access.Guest{Account: r.Account, Org: r.Org, Member: r.Member}, Name: r.Name, Email: r.Email, Control: r.Control, Expires: r.Expires,
	}, r.Typed)
}

// UnshareScreen disconnects the member from the screen at once.
func (s *OrganizationsService) UnshareScreen(account, org, member string) error {
	if s.guests == nil {
		return errNotSharing
	}
	who := access.Guest{Account: account, Org: org, Member: member}
	return s.guests.TakeScreen(func(g access.ScreenGrant) bool { return g.Guest == who })
}

// OpenScreen shows the screen of a member's computer in a window of its own.
func (s *OrganizationsService) OpenScreen(id string) error { return s.screens.open(id) }

// SetDirect says whether connections over the internet may leave the relay, in both directions.
func (s *OrganizationsService) SetDirect(account, org string, on bool) error {
	if s.guests == nil {
		return errNotSharing
	}
	return s.guests.SetDirect(guests.Place{Account: account, Org: org}, on)
}

// ApproveGuest lets a computer of a member in over the internet, once the user has compared the codes.
func (s *OrganizationsService) ApproveGuest(request string) error {
	return s.host.ApproveGuest(request)
}

func (s *OrganizationsService) RefuseGuest(request string) error { return s.host.RefuseGuest(request) }

// Disapprove takes that back, and disconnects it if it has come over the internet.
func (s *OrganizationsService) Disapprove(account, org, member, device string) error {
	if s.guests == nil {
		return errNotSharing
	}
	return s.guests.Disapprove(access.Guest{Account: account, Org: org, Member: member}, device)
}

var errNotSharing = errors.New("Nothing can be shared from this FoxTerm.")

// Shares returns who a project of this computer is shared with.
func (s *OrganizationsService) Shares(projectID string) ([]guests.Share, error) {
	if s.guests == nil {
		return []guests.Share{}, nil
	}
	p, err := s.project(projectID)
	if err != nil {
		return nil, err
	}
	return s.guests.Shared(p.ID, p.Path), nil
}

// SharedProjects returns the IDs of the projects that are shared with anybody now.
func (s *OrganizationsService) SharedProjects() []string {
	out := []string{}
	if s.guests == nil {
		return out
	}
	for _, p := range s.projects() {
		if slices.ContainsFunc(s.guests.Shared(p.ID, p.Path), func(g guests.Share) bool { return !g.Over && !g.Moved }) {
			out = append(out, p.ID)
		}
	}
	return out
}

// ProjectHomes returns the projects of this computer that belong to an organization.
func (s *OrganizationsService) ProjectHomes() []guests.Home {
	if s.guests == nil {
		return []guests.Home{}
	}
	return s.guests.Homes()
}

// MoveProject lets a project belong to another organization, or to none if account and org are empty. Whoever it is shared
// with elsewhere loses it at once.
func (s *OrganizationsService) MoveProject(projectID, account, org string) error {
	if s.guests == nil {
		return errNotSharing
	}
	p, err := s.project(projectID)
	if err != nil {
		return err
	}
	return s.guests.SetHome(p.ID, guests.Place{Account: account, Org: org})
}

// organizationOf returns the name of the organization that a project belongs to, or "" if the user is only in one. As in
// the window, a project without any belongs to the first.
func organizationOf(store *guests.Store, memberships func() ([]orgs.Membership, error), projectID string) string {
	if store == nil {
		return ""
	}
	home := store.Home(projectID)
	list, err := memberships()
	if err != nil || len(list) < 2 {
		return ""
	}
	for _, m := range list {
		if m.Account == home.Account && m.Org == home.Org {
			return m.Name
		}
	}
	return list[0].Name
}

// Modes tells how much the AI CLIs in a project may do without asking, for whoever is about to share it.
func (s *OrganizationsService) Modes(projectID string) []sessions.Mode { return s.modes(projectID) }

// ShareRequest is what the user has chosen in the window: a member or a group, and what they may do.
type ShareRequest struct {
	Account string      `json:"account"`
	Org     string      `json:"org"`
	Member  string      `json:"member"`
	Group   string      `json:"group"`
	Role    access.Role `json:"role"`
	// Typed is the name that the user has typed to give somebody full access.
	Typed   string `json:"typed"`
	Name    string `json:"name"`
	Email   string `json:"email"`
	Project string `json:"project"`
	// Path is the folder that the user saw. An agent can move the project meanwhile.
	Path    string    `json:"path"`
	Expires time.Time `json:"expires"`
}

// Share lets a member or a group use the terminals of a project of this computer.
func (s *OrganizationsService) Share(r ShareRequest) error {
	if s.guests == nil {
		return errNotSharing
	}
	p, err := s.project(r.Project)
	if err != nil {
		return err
	}
	if p.Path != r.Path {
		return session.ErrMoved
	}
	g := access.Grant{
		Guest: access.Guest{Account: r.Account, Org: r.Org, Member: r.Member}, Group: r.Group, Name: r.Name, Email: r.Email,
		Role: r.Role, Project: p.ID, Path: p.Path, Expires: r.Expires,
	}
	if r.Role == access.Full {
		return s.guests.GiveFull(g, r.Typed)
	}
	return s.guests.Give(g)
}

// Policy returns what the organization asks of this computer, as far as it knows.
func (s *OrganizationsService) Policy(account, org string) access.Policy {
	if s.guests == nil {
		return access.Policy{}
	}
	return s.guests.Policy(account, org)
}

// Unshare disconnects the member or the group from the project at once. A member can still have it through a group.
func (s *OrganizationsService) Unshare(account, org, member, group, projectID string) error {
	if s.guests == nil {
		return errNotSharing
	}
	who := access.Guest{Account: account, Org: org, Member: member}
	return s.guests.Take(func(g access.Grant) bool { return g.Guest == who && g.Group == group && g.Project == projectID })
}

func (s *OrganizationsService) project(id string) (session.Project, error) {
	list := s.projects()
	i := slices.IndexFunc(list, func(p session.Project) bool { return p.ID == id })
	if i < 0 {
		return session.Project{}, errors.New("This project is not on this computer.")
	}
	return list[i], nil
}

// GuestMet tells the user that a device of a member is connected for the first time, whatever else they want to be told
// about: a server that was broken into could let anybody pose as that member.
func (a *App) GuestMet(g host.GuestConnection) {
	if a.notices == nil || a.parts.Guests == nil {
		return
	}
	var names []string
	types := false
	for _, p := range a.parts.Manager.Projects() {
		for _, s := range a.parts.Guests.Shared(p.ID, p.Path) {
			if s.Over || s.Moved || s.Account != g.Account || s.Org != g.Org || s.Member != g.Member && !slices.Contains(g.Groups, s.Group) {
				continue
			}
			types = types || s.Now == access.Full
			if !slices.Contains(names, p.Name) {
				names = append(names, p.Name)
			}
		}
	}
	a.notices.queue("guest-"+g.Device, guestMessage(a.prefs.lang(), g, names, types, a.prefs.get().Notifications.Sound))
}

// OwnJoined tells the user that another computer got in with their account, whatever else they want to be told about: it may
// be somebody else who has it.
func (a *App) OwnJoined(d access.Device) {
	if a.notices == nil {
		return
	}
	lang := a.prefs.lang()
	id := "own-" + d.ID
	a.notices.queue(id, &message{id: id, sound: a.prefs.get().Notifications.Sound,
		title: notices.Plain(locale.T(lang, "%s can use this computer now", notices.Shorten(d.Name, 2*notices.NameLength))),
		body:  locale.T(lang, "It is signed in with your account. If that was not you, remove it in Settings > Remote access, and sign it out in the organization.")})
}

// GuestSeesScreen tells the user each time that somebody else starts to watch the screen, whatever else they want to be told
// about.
func (a *App) GuestSeesScreen(g host.GuestConnection) {
	if a.notices == nil {
		return
	}
	lang := a.prefs.lang()
	id := "screen-" + g.Device
	name, _, _ := strings.Cut(g.Name, " <")
	a.notices.queue(id, &message{id: id, sound: a.prefs.get().Notifications.Sound,
		title: notices.Plain(locale.T(lang, "%s sees your screen", notices.Shorten(cmp.Or(name, locale.T(lang, "A member")), 2*notices.NameLength))),
		body:  locale.T(lang, "They see everything on it until they leave. To end this, choose Stop sharing the screen in the menu of FoxTerm in the tray, or in Settings > Remote access.")})
}

// GuestAsks tells the user that a member waits for them.
func (a *App) GuestAsks(r host.GuestRequest) {
	if a.notices == nil {
		return
	}
	lang := a.prefs.lang()
	id := "ask-" + r.Member
	a.notices.queue(id, &message{id: id, sound: a.prefs.get().Notifications.Sound,
		title: notices.Plain(locale.T(lang, "%s wants to connect", notices.Shorten(cmp.Or(r.Name, locale.T(lang, "A member")), 2*notices.NameLength))),
		body:  locale.T(lang, guestAsksFor(r))})
}

// guestAsksFor is the English text about what a member waits for. Each is a whole text, so that it can be translated.
func guestAsksFor(r host.GuestRequest) string {
	switch {
	case r.Control && r.Relayed:
		return "To use your screen, mouse, and keyboard. Over the internet, from a computer that you have not let in before. Open FoxTerm, and compare the code with them."
	case r.Control:
		return "To use your screen, mouse, and keyboard. From a computer that you have not let in before. Open FoxTerm, and compare the code with them."
	case r.Full && r.Relayed:
		return "To type in your terminals. Over the internet, from a computer that you have not let in before. Open FoxTerm, and compare the code with them."
	case r.Full:
		return "To type in your terminals. From a computer that you have not let in before. Open FoxTerm, and compare the code with them."
	case r.Screen && r.Relayed:
		return "To see your screen. Over the internet, from a computer that you have not let in before. Open FoxTerm, and compare the code with them."
	case r.Screen:
		return "To see your screen. From a computer that you have not let in before. Open FoxTerm, and compare the code with them."
	case r.Relayed:
		return "Over the internet, from a computer that you have not let in before. Open FoxTerm, and compare the code with them."
	}
	return "From a computer that you have not let in before. Open FoxTerm, and compare the code with them."
}

func guestMessage(lang locale.Lang, g host.GuestConnection, projects []string, types, sound bool) *message {
	short := func(text string) string { return notices.Shorten(text, 2*notices.NameLength) }
	const shown = 3
	list := strings.Join(projects[:min(len(projects), shown)], ", ")
	if len(projects) > shown {
		list = locale.T(lang, "%s and more", list)
	}
	text := "%s (%s) is connected for the first time. It can watch %s. If you did not expect this, stop sharing."
	if types {
		text = "%s (%s) is connected for the first time. It can watch or use %s. If you did not expect this, stop sharing."
	}
	return &message{
		id: "guest-" + g.Device, sound: sound,
		title: notices.Plain(locale.T(lang, "New computer of %s", short(cmp.Or(g.Name, locale.T(lang, "a member"))))),
		body: notices.Plain(locale.T(lang, text, short(cmp.Or(g.Computer, locale.T(lang, "A computer"))), cmp.Or(g.Address, locale.T(lang, "over the internet")),
			short(cmp.Or(list, locale.T(lang, "what you share"))))),
	}
}

// OrgComputersChanged is told when a computer of another member is connected, or not anymore, or shares something else.
func (a *App) OrgComputersChanged() { wake(a.orgComputersChanged) }

// OrganizationsChanged is told when the user has signed in to a server, or is not signed in anymore, and when something is
// shared with somebody else than before.
func (a *App) OrganizationsChanged() { wake(a.organizationsChanged) }

func (a *App) followOrganizations() {
	for range a.organizationsChanged {
		a.app.Event.Emit("organizations")
		time.Sleep(100 * time.Millisecond)
	}
}
