package ui

import (
	"context"

	"foxterm/internal/domain/browser"
)

// Browsers is what the page can do with the browser and its profiles. It never hands out what gives a browser
// to an agent.
type Browsers interface {
	Profiles() ([]browser.Profile, error)
	Create(name string) (browser.Profile, error)
	CreateForAgents(name string) (browser.Profile, error)
	AgentAccess() (browser.AgentAccess, error)
	SetAgentAccess(id string, access browser.Access) error
	Uses() []browser.BrowserUse
	Controlled() []string
	Stop(profile string)
	AgentTools() (browser.AgentTools, error)
	InstallAgentTools(ctx context.Context) error
	BannedSites() (browser.BannedSites, error)
	BanSite(site string) (string, error)
	UnbanSite(site string) error
	ResetBannedSites() error
	Rename(id, name string) error
	Delete(id string) (string, error)
	Check(path string) error
	Selected() (browser.Browser, error)
	Open(id, address string) error
	OpenProfile(id string) error
	OwnProfiles() []browser.OwnProfile
	OpenOwn(path, directory, address string) error
}

// BrowserService is the API of the UI for the browser and its profiles. It is only for the window: the
// profiles hold the logins of the user, and it runs programs, so nothing that agents or other computers
// reach may call it. The choice of the browser itself is one of the settings.
type BrowserService struct {
	browsers Browsers
	// openDefault gives an address to the default browser of the user.
	openDefault func(address string) error
}

// panelStream is the name of the stream of Wails that the browser panel of the page connects to. Only
// the window of the app can open it: it is not a method of a service, and nothing that agents or other
// computers reach has it.
const panelStream = "browser-panel"

// Profiles returns the profiles, the oldest first.
func (s *BrowserService) Profiles() ([]browser.Profile, error) { return s.browsers.Profiles() }

// Create makes a new, empty profile that only the user uses.
func (s *BrowserService) Create(name string) (browser.Profile, error) { return s.browsers.Create(name) }

// CreateForAgents makes a new, empty profile that the user can allow agents to use. It does not allow
// any of them yet.
func (s *BrowserService) CreateForAgents(name string) (browser.Profile, error) {
	return s.browsers.CreateForAgents(name)
}

// AgentAccess returns which agents may use which profile.
func (s *BrowserService) AgentAccess() (browser.AgentAccess, error) { return s.browsers.AgentAccess() }

// SetAgentAccess changes which projects may use a profile, without any to take it back. It is how the
// user allows agents, so only the page of the app may call it: nothing that agents or other computers
// reach. Sessions that lose access are cut off, and the browser of the profile is closed.
func (s *BrowserService) SetAgentAccess(id string, access browser.Access) error {
	return s.browsers.SetAgentAccess(id, access)
}

// Uses returns which terminals are using a browser at this moment. Like Stop, it is only for the page
// of the app.
func (s *BrowserService) Uses() []browser.BrowserUse { return s.browsers.Uses() }

// Controlled returns the IDs of the profiles whose browser FoxTerm controls for agents at this moment,
// connected or not. A page that the user opens with one of them can be seen by agents, which the page of
// the app warns about. Like Uses, it is only for the page of the app.
func (s *BrowserService) Controlled() []string { return s.browsers.Controlled() }

// Stop cuts off every session that has the browser of the profile, and closes the browser. The grants
// stay: a session that is opened again gets the browser again. Only the user may call it, in the app
// window.
func (s *BrowserService) Stop(profile string) { s.browsers.Stop(profile) }

// AgentTools returns whether agents have what they need for a browser.
func (s *BrowserService) AgentTools() (browser.AgentTools, error) { return s.browsers.AgentTools() }

// InstallAgentTools downloads the tools with npm. It is only for the user, who asks for it in the app
// window: nothing downloads them otherwise.
func (s *BrowserService) InstallAgentTools(ctx context.Context) error {
	return s.browsers.InstallAgentTools(ctx)
}

// BannedSites returns the sites that agents may not open. Like the other methods about them, it is only
// for the page of the app: nothing that agents or other computers reach may read or change the list.
func (s *BrowserService) BannedSites() (browser.BannedSites, error) { return s.browsers.BannedSites() }

// BanSite stops agents from opening a site, and returns it as the list keeps it.
func (s *BrowserService) BanSite(site string) (string, error) { return s.browsers.BanSite(site) }

// UnbanSite lets agents open a site again.
func (s *BrowserService) UnbanSite(site string) error { return s.browsers.UnbanSite(site) }

// ResetBannedSites starts an empty list in the place of one that cannot be read, so agents can open
// every website again.
func (s *BrowserService) ResetBannedSites() error { return s.browsers.ResetBannedSites() }

// Rename changes the name of a profile.
func (s *BrowserService) Rename(id, name string) error { return s.browsers.Rename(id, name) }

// Delete removes a profile with all of its logins, and is refused while its browser is open. The text
// that it returns is a warning about a profile that is gone, although not all of its files are.
func (s *BrowserService) Delete(id string) (string, error) { return s.browsers.Delete(id) }

// Check reports why the browser that the user has chosen cannot be used any more. It is empty if the
// app chooses one.
func (s *BrowserService) Check(path string) error { return s.browsers.Check(path) }

// Selected returns the browser that Open would start now, or why there is none.
func (s *BrowserService) Selected() (browser.Browser, error) { return s.browsers.Selected() }

// Open opens a web page in a window of the browser with the profile. The address is checked, because
// it can come from text that the user did not write.
func (s *BrowserService) Open(id, address string) error { return s.browsers.Open(id, address) }

// OpenProfile opens a window of the browser with the profile, for example to sign in somewhere.
func (s *BrowserService) OpenProfile(id string) error { return s.browsers.OpenProfile(id) }

// OwnProfiles returns the profiles that the user has made in Chrome or Brave itself. They hold every login
// of the user, so agents never get one, and this is only for the page of the app.
func (s *BrowserService) OwnProfiles() []browser.OwnProfile { return s.browsers.OwnProfiles() }

// OpenOwn opens a web page with one of those profiles, or only a window of it without an address. The
// address is checked, and so is that the profile is in the list.
func (s *BrowserService) OpenOwn(path, directory, address string) error {
	return s.browsers.OpenOwn(path, directory, address)
}

// OpenInDefault opens a web page in the default browser of the user, without a profile of FoxTerm.
func (s *BrowserService) OpenInDefault(address string) error {
	address, err := browser.ParseAddress(address)
	if err != nil {
		return err
	}
	return s.openDefault(address)
}
