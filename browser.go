package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"foxterm/internal/browser"
	"foxterm/internal/files"
	"foxterm/internal/session"
)

// BrowserService is the API of the UI for the browser and its profiles. It is only for the window: the
// profiles hold the logins of the user, and it runs programs, so nothing that agents or other computers
// reach may call it. The choice of the browser itself is one of the settings.
type BrowserService struct {
	// data is the data folder of FoxTerm, whose files no agent may upload.
	data   string
	folder string
	// noFolder tells why there is no folder to keep profiles in.
	noFolder error
	// env is what the browser starts with: the environment of the app before Wails can add to it.
	env []string
	// selected returns the browser to run, as the settings say now.
	selected func() (browser.Browser, error)
	// openDefault gives an address to the default browser of the user.
	openDefault func(address string) error
	// projects returns the projects of this computer, as they are now.
	projects func() []session.Project

	mu       sync.Mutex
	profiles *browser.Profiles
	// agents gives agents the browser of a profile, and grants keeps who the user lets use it, once
	// the profiles have been read. No method of the service may hand one of them out, or a grant: the
	// methods are what the page can call.
	agents *browser.Bridge
	grants *browser.Grants
	// tools are what agents use that browser with, in the folder of the profiles.
	tools *browser.MCP
	// self is the program of FoxTerm, which stands between a session and those tools.
	self string
	// terminals has the ID of the terminal of each session that has a browser. A terminal keeps its ID
	// when it or its project is renamed.
	terminals map[*browser.Session]string
	// changes is told when an agent starts or stops using a profile.
	changes chan struct{}
	// launching keeps a profile from being deleted before its browser has locked it.
	launching sync.Mutex
}

// newBrowserService is for the instance whose data folder is data. It also keeps the files panel out
// of the profiles, which are inside a project if the home folder is one.
func newBrowserService(data string) *BrowserService {
	s := &BrowserService{
		data:        data,
		env:         os.Environ(),
		openDefault: func(address string) error { return application.Get().Browser.OpenURL(address) },
		changes:     make(chan struct{}, 1),
	}
	s.self, _ = os.Executable()
	if s.folder, s.noFolder = browserFolder(data); s.noFolder == nil {
		files.Hide(s.folder)
	}
	return s
}

// browserFolder is where the profiles are kept: in the data folder. On Windows, that one is in
// AppData\Roaming, which a company can copy to every computer where the user signs in. Logins must not
// travel like that, so the folder is in AppData\Local there, where browsers keep their own profiles.
func browserFolder(data string) (string, error) {
	if runtime.GOOS == "windows" {
		local, err := os.UserCacheDir() // %LocalAppData%
		if err != nil {
			return "", fmt.Errorf("Cannot find the folder for the browser profiles: %w", err)
		}
		data = filepath.Join(local, filepath.Base(data))
	}
	return filepath.Join(data, "browser"), nil
}

// open reads the profiles, only once if that works. If it does not, nothing has been changed, so the
// next call can try again, after the user has repaired the list.
func (s *BrowserService) open() (*browser.Profiles, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.profiles != nil {
		return s.profiles, nil
	}
	if s.noFolder != nil {
		return nil, s.noFolder
	}
	profiles, err := browser.OpenProfiles(s.folder)
	if err != nil {
		return nil, err
	}
	s.profiles = profiles
	s.grants = browser.OpenGrants(profiles, s.folderOf)
	s.tools = browser.NewMCP(filepath.Join(s.folder, "tools"), s.env, s.projectFolders)
	// This also deletes the files that agents had when FoxTerm last ended suddenly. If it fails, the
	// profiles still work, and agents get none.
	s.agents, _ = browser.NewBridge(browser.BridgeConfig{
		Profiles: profiles,
		Browser:  s.agentBrowser,
		// For the panel, with a profile that agents cannot use: any browser that the user has chosen.
		UserBrowser: func() (browser.Browser, error) { return s.selected() },
		Env:         s.env,
		Private:     []string{s.data},
		Sites:       s.grants.Sites,
		OnChange:    func() { wake(s.changes) },
	})
	return profiles, nil
}

// panelStream is the name of the stream of Wails that the browser panel of the page connects to. Only
// the window of the app can open it: it is not a method of a service, and nothing that agents or other
// computers reach has it.
const panelStream = "browser-panel"

// servePanel runs the browser panel of one connection of the page, until it ends.
func (s *BrowserService) servePanel(conn browser.ViewConn) {
	_, err := s.open()
	s.mu.Lock()
	agents := s.agents
	s.mu.Unlock()
	if agents == nil {
		if err == nil {
			err = errors.New("FoxTerm could not prepare the browser. Restart FoxTerm.")
		}
		text, _ := json.Marshal(map[string]string{"type": "closed", "text": err.Error()})
		_ = conn.Send(append([]byte{0}, text...))
		return
	}
	agents.ServeView(conn)
}

// windowShown is told whether the window of the app can be seen. The browser panel gets no pictures
// while it cannot.
func (s *BrowserService) windowShown(open bool) {
	s.mu.Lock()
	agents := s.agents
	s.mu.Unlock()
	if agents != nil {
		agents.ViewWindow(open)
	}
}

// agentBrowser returns the browser to start for agents, as the settings say now.
func (s *BrowserService) agentBrowser() (browser.Browser, error) {
	chosen, err := s.selected()
	if err != nil {
		return browser.Browser{}, err
	}
	return chosen, browser.AgentsMayUse(chosen)
}

// close closes the browsers that agents use, when the app ends. Those of the user stay open.
func (s *BrowserService) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.agents != nil {
		s.agents.Close()
	}
}

// Profiles returns the profiles, the oldest first.
func (s *BrowserService) Profiles() ([]browser.Profile, error) {
	profiles, err := s.open()
	if err != nil {
		return nil, err
	}
	return profiles.List(), nil
}

// Create makes a new, empty profile that only the user uses.
func (s *BrowserService) Create(name string) (browser.Profile, error) {
	profiles, err := s.open()
	if err != nil {
		return browser.Profile{}, err
	}
	return profiles.Create(name, browser.Personal)
}

// CreateForAgents makes a new, empty profile that the user can allow agents to use. It does not allow
// any of them yet.
func (s *BrowserService) CreateForAgents(name string) (browser.Profile, error) {
	profiles, err := s.open()
	if err != nil {
		return browser.Profile{}, err
	}
	return profiles.Create(name, browser.ForAgents)
}

// ProjectAccess is a project of this computer, and whether agents in it may use a profile.
type ProjectAccess struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Path string `json:"path"`
	// Allowed means that agents may use the profile now.
	Allowed bool `json:"allowed"`
	// Changed means that the user has chosen it while it was in another folder. Agents may not use the
	// profile until the user chooses it again.
	Changed bool `json:"changed"`
}

// ProfileAccess is who may use one profile.
type ProfileAccess struct {
	All bool `json:"all"`
	// Projects are all projects of this computer.
	Projects []ProjectAccess `json:"projects"`
}

// AgentAccess is what the settings page shows about agents and profiles.
type AgentAccess struct {
	// Warning says why nothing is allowed, although the user may have allowed something before.
	Warning string `json:"warning"`
	// Profiles has each profile that the user can allow agents to use, by its ID.
	Profiles map[string]ProfileAccess `json:"profiles"`
}

// AgentAccess returns which agents may use which profile.
func (s *BrowserService) AgentAccess() (AgentAccess, error) {
	profiles, err := s.open()
	if err != nil {
		return AgentAccess{}, err
	}
	out := AgentAccess{Warning: s.grants.Warning(), Profiles: map[string]ProfileAccess{}}
	projects := s.projects()
	for _, profile := range profiles.List() {
		if !profile.CanAllowAgents() {
			continue
		}
		access := s.grants.Access(profile.ID)
		view := ProfileAccess{All: access.All, Projects: []ProjectAccess{}}
		for _, p := range projects {
			allowed := access.Allows(p.ID, p.Path)
			chosen := slices.ContainsFunc(access.Projects, func(a browser.AllowedProject) bool { return a.ID == p.ID })
			view.Projects = append(view.Projects, ProjectAccess{ID: p.ID, Name: p.Name, Path: p.Path, Allowed: allowed, Changed: chosen && !allowed})
		}
		out.Profiles[profile.ID] = view
	}
	return out, nil
}

// SetAgentAccess changes which projects may use a profile, without any to take it back. It is how the
// user allows agents, so only the page of the app may call it: nothing that agents or other computers
// reach. Sessions that lose access are cut off, and the browser of the profile is closed.
func (s *BrowserService) SetAgentAccess(id string, access browser.Access) error {
	if _, err := s.open(); err != nil {
		return err
	}
	// Also after an error: what is taken away is gone.
	taken, err := s.grants.Set(id, access)
	if taken {
		s.cutOff(id, s.grants.Access(id).None())
	}
	return err
}

// cutOff ends what agents may not do any more with a profile. none means that no project may use it.
func (s *BrowserService) cutOff(id string, none bool) {
	s.mu.Lock()
	agents := s.agents
	s.mu.Unlock()
	switch {
	case agents == nil:
	case none:
		agents.Revoke(id)
	default:
		agents.Enforce()
		// Also if no session was cut off: one that has ended can have left scripts in a page.
		agents.CloseBrowser(id)
	}
}

// enforce cuts off the agents whose project has another folder now, or is gone. The app calls it when
// the projects may have changed.
func (s *BrowserService) enforce() {
	s.mu.Lock()
	agents := s.agents
	s.mu.Unlock()
	if agents != nil {
		agents.Enforce()
	}
}

// sessionBrowser is session.Config.Browser: it gives a new session of an AI CLI the browser of a profile,
// if the user lets its project use one. An error says why such a session gets none. It takes the lock of
// the manager, through the list of projects.
func (s *BrowserService) sessionBrowser(i session.Info) (*session.MCPServer, error) {
	if i.Origin != nil || !i.Kind.IsAgent() {
		return nil, nil
	}
	// Without the profiles, nobody can tell who is allowed. The settings page shows why.
	if _, err := s.open(); err != nil {
		return nil, nil
	}
	profile, ok := s.profileFor(i)
	if !ok {
		return nil, nil
	}
	s.mu.Lock()
	agents := s.agents
	s.mu.Unlock()
	if agents == nil {
		return nil, errors.New("FoxTerm could not prepare the browser for agents. Restart FoxTerm, then open the session again.")
	}
	runner, err := s.tools.Runner()
	if err != nil {
		return nil, err
	}
	// The tools never run without the guard of FoxTerm.
	if s.self == "" {
		return nil, errors.New("FoxTerm cannot find its own program, which the browser tools need. Restart FoxTerm, then open the session again.")
	}
	grant, err := s.grants.Grant(profile, i)
	if err != nil {
		return nil, nil // taken back just now
	}
	access, err := agents.Open(grant)
	if err != nil {
		return nil, err
	}
	command, args, env := runner.Command(s.self, access)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.terminals == nil {
		s.terminals = map[*browser.Session]string{}
	}
	s.terminals[access] = i.ID
	return &session.MCPServer{
		Name: browser.MCPName, Command: command, Args: args, Env: env, Folder: access.Dir(), Tools: browser.ToolNames(),
		Close: func() {
			access.Close()
			s.mu.Lock()
			defer s.mu.Unlock()
			delete(s.terminals, access)
		},
	}, nil
}

// BrowserUse is a terminal whose agent is using the browser of a profile at this moment.
type BrowserUse struct {
	// Profile is the ID of the profile.
	Profile string `json:"profile"`
	// Terminal is the ID of the terminal.
	Terminal string `json:"terminal"`
}

// Uses returns which terminals are using a browser at this moment. Like Stop, it is only for the page
// of the app.
func (s *BrowserService) Uses() []BrowserUse {
	s.mu.Lock()
	agents := s.agents
	s.mu.Unlock()
	uses := []BrowserUse{}
	if agents == nil {
		return uses
	}
	now := agents.Uses()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, use := range now {
		uses = append(uses, BrowserUse{Profile: use.Profile, Terminal: s.terminals[use.Session]})
	}
	return uses
}

// Controlled returns the IDs of the profiles whose browser FoxTerm controls for agents at this moment,
// connected or not. A page that the user opens with one of them can be seen by agents, which the page of
// the app warns about. Like Uses, it is only for the page of the app.
func (s *BrowserService) Controlled() []string {
	s.mu.Lock()
	agents := s.agents
	s.mu.Unlock()
	if agents == nil {
		return []string{}
	}
	return agents.Controlled()
}

// Stop cuts off every session that has the browser of the profile, and closes the browser. The grants
// stay: a session that is opened again gets the browser again. Only the user may call it, in the app
// window.
func (s *BrowserService) Stop(profile string) {
	s.mu.Lock()
	agents := s.agents
	s.mu.Unlock()
	if agents != nil {
		agents.Stop(profile)
	}
}

// profileFor chooses the one profile that a session gets: of those that it may use, the oldest that the
// user has allowed for its project by name, else the oldest that all projects may use. So a profile made
// for one project is used in it, and not one that everything may use, which may be logged in to more.
func (s *BrowserService) profileFor(i session.Info) (string, bool) {
	allowed := s.grants.Allowed(i)
	if len(allowed) == 0 {
		return "", false
	}
	for _, p := range allowed {
		if !s.grants.Access(p.ID).All {
			return p.ID, true
		}
	}
	return allowed[0].ID, true
}

// AgentTools is what the settings page shows about the tools that agents use a browser with.
type AgentTools struct {
	// Version is the one of chrome-devtools-mcp that this FoxTerm uses.
	Version   string `json:"version"`
	Installed bool   `json:"installed"`
	// Node is the version of Node.js that runs them, or "" with a NodeProblem.
	Node        string `json:"node"`
	NodeProblem string `json:"nodeProblem"`
}

// AgentTools returns whether agents have what they need for a browser.
func (s *BrowserService) AgentTools() (AgentTools, error) {
	if _, err := s.open(); err != nil {
		return AgentTools{}, err
	}
	out := AgentTools{Version: browser.MCPVersion, Installed: s.tools.Installed()}
	if node, err := s.tools.Node(); err != nil {
		out.NodeProblem = err.Error()
	} else {
		out.Node = node.Version
	}
	return out, nil
}

// InstallAgentTools downloads the tools with npm. It is only for the user, who asks for it in the app
// window: nothing downloads them otherwise.
func (s *BrowserService) InstallAgentTools(ctx context.Context) error {
	if _, err := s.open(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	return s.tools.Install(ctx)
}

// projectFolders returns the folders of the projects of this computer.
func (s *BrowserService) projectFolders() []string {
	var folders []string
	if s.projects != nil {
		for _, p := range s.projects() {
			folders = append(folders, p.Path)
		}
	}
	return folders
}

// folderOf returns the folder that a project of this computer is in now.
func (s *BrowserService) folderOf(projectID string) (string, bool) {
	for _, p := range s.projects() {
		if p.ID == projectID {
			return p.Path, true
		}
	}
	return "", false
}

// BannedSites are the sites that agents may not open.
type BannedSites struct {
	Sites []string `json:"sites"`
	// Lost means that the list cannot be read, so agents get no browser until the user starts a new one.
	Lost bool `json:"lost"`
}

// BannedSites returns the sites that agents may not open. Like the other methods about them, it is only
// for the page of the app: nothing that agents or other computers reach may read or change the list.
func (s *BrowserService) BannedSites() (BannedSites, error) {
	if _, err := s.open(); err != nil {
		return BannedSites{}, err
	}
	sites, lost := s.grants.Banned()
	if sites == nil {
		sites = []string{}
	}
	return BannedSites{Sites: sites, Lost: lost}, nil
}

// BanSite stops agents from opening a site, and returns it as the list keeps it.
func (s *BrowserService) BanSite(site string) (string, error) {
	if _, err := s.open(); err != nil {
		return "", err
	}
	// Also after an error: a site that could not be saved is refused all the same.
	added, err := s.grants.Ban(site)
	if added != "" {
		s.restartBrowsers()
	}
	return added, err
}

// UnbanSite lets agents open a site again.
func (s *BrowserService) UnbanSite(site string) error {
	if _, err := s.open(); err != nil {
		return err
	}
	if err := s.grants.Unban(site); err != nil {
		return err
	}
	s.restartBrowsers()
	return nil
}

// ResetBannedSites starts an empty list in the place of one that cannot be read, so agents can open
// every website again.
func (s *BrowserService) ResetBannedSites() error {
	if _, err := s.open(); err != nil {
		return err
	}
	return s.grants.ResetBanned()
}

// restartBrowsers closes the browsers that agents use, which were started with the list from before.
func (s *BrowserService) restartBrowsers() {
	s.mu.Lock()
	agents := s.agents
	s.mu.Unlock()
	if agents != nil {
		agents.CloseBrowsers()
	}
}

// Rename changes the name of a profile.
func (s *BrowserService) Rename(id, name string) error {
	profiles, err := s.open()
	if err != nil {
		return err
	}
	return profiles.Rename(id, name)
}

// Delete removes a profile with all of its logins, and is refused while its browser is open. The text
// that it returns is a warning about a profile that is gone, although not all of its files are.
func (s *BrowserService) Delete(id string) (string, error) {
	profiles, err := s.open()
	if err != nil {
		return "", err
	}
	s.launching.Lock()
	defer s.launching.Unlock()
	s.mu.Lock()
	agents := s.agents
	s.mu.Unlock()
	// A browser that only the panel shows has no window that the user could close first.
	if agents != nil {
		agents.CloseShown(id)
	}
	warning := ""
	if err := profiles.Delete(id); errors.Is(err, browser.ErrLeftovers) {
		warning = err.Error()
	} else if err != nil {
		return "", err
	}
	// The profile is gone, so who was allowed to use it does not matter if it cannot be saved.
	_, _ = s.grants.Set(id, browser.Access{})
	s.cutOff(id, true)
	return warning, nil
}

// Check reports why the browser that the user has chosen cannot be used any more. It is empty if the
// app chooses one.
func (s *BrowserService) Check(path string) error {
	if path == "" {
		return nil
	}
	return browser.Check(path)
}

// Selected returns the browser that Open would start now, or why there is none.
func (s *BrowserService) Selected() (browser.Browser, error) {
	return s.selected()
}

// Open opens a web page in a window of the browser with the profile. The address is checked, because
// it can come from text that the user did not write.
func (s *BrowserService) Open(id, address string) error {
	address, err := browser.ParseAddress(address)
	if err != nil {
		return err
	}
	return s.launch(id, address)
}

// OpenProfile opens a window of the browser with the profile, for example to sign in somewhere.
func (s *BrowserService) OpenProfile(id string) error {
	return s.launch(id, "")
}

// OpenInDefault opens a web page in the default browser of the user, without a profile of FoxTerm.
func (s *BrowserService) OpenInDefault(address string) error {
	address, err := browser.ParseAddress(address)
	if err != nil {
		return err
	}
	return s.openDefault(address)
}

// launch starts the browser with a profile. An address has been checked.
func (s *BrowserService) launch(id, address string) error {
	profiles, err := s.open()
	if err != nil {
		return err
	}
	s.launching.Lock()
	defer s.launching.Unlock()
	// Right before starting it, as it may have changed.
	chosen, err := s.selected()
	if err != nil {
		return err
	}
	open := func() error { return profiles.Open(chosen, id, address, s.env) }
	s.mu.Lock()
	agents := s.agents
	s.mu.Unlock()
	if agents == nil {
		return open()
	}
	return agents.UserOpens(id, open)
}

// selectBrowser returns the browser to start, as the settings and this computer are now.
func (s *SettingsService) selectBrowser() (browser.Browser, error) {
	return browser.Select(s.get().Programs.Browser, s.findBrowsers())
}
