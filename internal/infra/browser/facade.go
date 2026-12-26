package browser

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

	"foxterm/internal/domain/browser"
	"foxterm/internal/domain/session"
	"foxterm/internal/infra/files"
)

// Facade is what the app does with the browser and its profiles. It is only for the window: the
// profiles hold the logins of the user, and it runs programs, so nothing that agents or other computers
// reach may call it. The choice of the browser itself is one of the settings.
type Facade struct {
	// data is the data folder of FoxTerm, whose files no agent may upload.
	data   string
	folder string
	// noFolder tells why there is no folder to keep profiles in.
	noFolder error
	// env is what the browser starts with: the environment of the app before Wails can add to it.
	env []string
	// selected returns the browser to run, as the settings say now.
	selected func() (browser.Browser, error)
	// found returns the browsers on this computer, as they are now.
	found func() []browser.Browser
	// projects returns the projects of this computer, as they are now.
	projects func() []session.Project

	mu       sync.Mutex
	profiles *Profiles
	// agents gives agents the browser of a profile, and grants keeps who the user lets use it, once
	// the profiles have been read. No method of the service may hand one of them out, or a grant: the
	// methods are what the page can call.
	agents *Bridge
	grants *Grants
	// tools are what agents use that browser with, in the folder of the profiles.
	tools *MCP
	// self is the program of FoxTerm, which stands between a session and those tools.
	self string
	// terminals has the ID of the terminal of each session that has a browser. A terminal keeps its ID
	// when it or its project is renamed.
	terminals map[*Session]string
	// changes is told when an agent starts or stops using a profile.
	changes chan struct{}
	// launching keeps a profile from being deleted before its browser has locked it.
	launching sync.Mutex
}

// NewFacade is for the instance whose data folder is data. It also keeps the files panel out
// of the profiles, which are inside a project if the home folder is one.
func NewFacade(data string) *Facade {
	s := &Facade{
		data:    data,
		env:     os.Environ(),
		changes: make(chan struct{}, 1),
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

// Use says how to find the browser to run, all browsers, and the projects, once the app has them.
func (s *Facade) Use(selected func() (browser.Browser, error), found func() []browser.Browser, projects func() []session.Project) {
	s.selected, s.found, s.projects = selected, found, projects
}

// Changes is told when an agent starts or stops using a profile.
func (s *Facade) Changes() <-chan struct{} { return s.changes }

// Prepare reads the profiles early, which also deletes what is left of deleted ones. The page is told about an
// error when it asks for something.
func (s *Facade) Prepare() { _, _ = s.open() }

// open reads the profiles, only once if that works. If it does not, nothing has been changed, so the
// next call can try again, after the user has repaired the list.
func (s *Facade) open() (*Profiles, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.profiles != nil {
		return s.profiles, nil
	}
	if s.noFolder != nil {
		return nil, s.noFolder
	}
	profiles, err := OpenProfiles(s.folder)
	if err != nil {
		return nil, err
	}
	s.profiles = profiles
	s.grants = OpenGrants(profiles, s.folderOf)
	s.tools = NewMCP(filepath.Join(s.folder, "tools"), s.env, s.projectFolders)
	// This also deletes the files that agents had when FoxTerm last ended suddenly. If it fails, the
	// profiles still work, and agents get none.
	s.agents, _ = NewBridge(BridgeConfig{
		Profiles: profiles,
		Browser:  s.agentBrowser,
		// For the panel, with a profile that agents cannot use: any browser that the user has chosen.
		UserBrowser: func() (browser.Browser, error) { return s.selected() },
		Env:         s.env,
		Private:     []string{s.data},
		Sites:       s.grants.Sites,
		OnChange: func() {
			select {
			case s.changes <- struct{}{}:
			default:
			}
		},
	})
	return profiles, nil
}

// ServePanel runs the browser panel of one connection of the page, until it ends.
func (s *Facade) ServePanel(conn browser.ViewConn) {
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

// WindowShown is told whether the window of the app can be seen. The browser panel gets no pictures
// while it cannot.
func (s *Facade) WindowShown(open bool) {
	s.mu.Lock()
	agents := s.agents
	s.mu.Unlock()
	if agents != nil {
		agents.ViewWindow(open)
	}
}

// agentBrowser returns the browser to start for agents, as the settings say now.
func (s *Facade) agentBrowser() (browser.Browser, error) {
	chosen, err := s.selected()
	if err != nil {
		return browser.Browser{}, err
	}
	return chosen, AgentsMayUse(chosen)
}

// Close closes the browsers that agents use, when the app ends. Those of the user stay open.
func (s *Facade) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.agents != nil {
		s.agents.Close()
	}
}

// Profiles returns the profiles, the oldest first.
func (s *Facade) Profiles() ([]browser.Profile, error) {
	profiles, err := s.open()
	if err != nil {
		return nil, err
	}
	return profiles.List(), nil
}

// Create makes a new, empty profile that only the user uses.
func (s *Facade) Create(name string) (browser.Profile, error) {
	profiles, err := s.open()
	if err != nil {
		return browser.Profile{}, err
	}
	return profiles.Create(name, browser.Personal)
}

// CreateForAgents makes a new, empty profile that the user can allow agents to use. It does not allow
// any of them yet.
func (s *Facade) CreateForAgents(name string) (browser.Profile, error) {
	profiles, err := s.open()
	if err != nil {
		return browser.Profile{}, err
	}
	return profiles.Create(name, browser.ForAgents)
}

// AgentAccess returns which agents may use which profile.
func (s *Facade) AgentAccess() (browser.AgentAccess, error) {
	profiles, err := s.open()
	if err != nil {
		return browser.AgentAccess{}, err
	}
	out := browser.AgentAccess{Warning: s.grants.Warning(), Profiles: map[string]browser.ProfileAccess{}}
	projects := s.projects()
	for _, profile := range profiles.List() {
		if !profile.CanAllowAgents() {
			continue
		}
		access := s.grants.Access(profile.ID)
		view := browser.ProfileAccess{All: access.All, Projects: []browser.ProjectAccess{}}
		for _, p := range projects {
			allowed := access.Allows(p.ID, p.Path)
			chosen := slices.ContainsFunc(access.Projects, func(a browser.AllowedProject) bool { return a.ID == p.ID })
			view.Projects = append(view.Projects, browser.ProjectAccess{ID: p.ID, Name: p.Name, Path: p.Path, Allowed: allowed, Changed: chosen && !allowed})
		}
		out.Profiles[profile.ID] = view
	}
	return out, nil
}

// SetAgentAccess changes which projects may use a profile, without any to take it back. It is how the
// user allows agents, so only the page of the app may call it: nothing that agents or other computers
// reach. Sessions that lose access are cut off, and the browser of the profile is closed.
func (s *Facade) SetAgentAccess(id string, access browser.Access) error {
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
func (s *Facade) cutOff(id string, none bool) {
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

// Enforce cuts off the agents whose project has another folder now, or is gone. The app calls it when
// the projects may have changed.
func (s *Facade) Enforce() {
	s.mu.Lock()
	agents := s.agents
	s.mu.Unlock()
	if agents != nil {
		agents.Enforce()
	}
}

// SessionBrowser is sessions.Config.Browser: it gives a new session of an AI CLI the browser of a profile,
// if the user lets its project use one. An error says why such a session gets none. It takes the lock of
// the manager, through the list of projects.
func (s *Facade) SessionBrowser(i session.Info) (*session.MCPServer, error) {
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
		s.terminals = map[*Session]string{}
	}
	s.terminals[access] = i.ID
	return &session.MCPServer{
		Name: MCPName, Command: command, Args: args, Env: env, Folder: access.Dir(), Tools: ToolNames(),
		Close: func() {
			access.Close()
			s.mu.Lock()
			defer s.mu.Unlock()
			delete(s.terminals, access)
		},
	}, nil
}

// Uses returns which terminals are using a browser at this moment. Like Stop, it is only for the page
// of the app.
func (s *Facade) Uses() []browser.BrowserUse {
	s.mu.Lock()
	agents := s.agents
	s.mu.Unlock()
	uses := []browser.BrowserUse{}
	if agents == nil {
		return uses
	}
	now := agents.Uses()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, use := range now {
		uses = append(uses, browser.BrowserUse{Profile: use.Profile, Terminal: s.terminals[use.Session]})
	}
	return uses
}

// Controlled returns the IDs of the profiles whose browser FoxTerm controls for agents at this moment,
// connected or not. A page that the user opens with one of them can be seen by agents, which the page of
// the app warns about. Like Uses, it is only for the page of the app.
func (s *Facade) Controlled() []string {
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
func (s *Facade) Stop(profile string) {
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
func (s *Facade) profileFor(i session.Info) (string, bool) {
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

// AgentTools returns whether agents have what they need for a browser.
func (s *Facade) AgentTools() (browser.AgentTools, error) {
	if _, err := s.open(); err != nil {
		return browser.AgentTools{}, err
	}
	out := browser.AgentTools{Version: MCPVersion, Installed: s.tools.Installed()}
	if node, err := s.tools.Node(); err != nil {
		out.NodeProblem = err.Error()
	} else {
		out.Node = node.Version
	}
	return out, nil
}

// InstallAgentTools downloads the tools with npm. It is only for the user, who asks for it in the app
// window: nothing downloads them otherwise.
func (s *Facade) InstallAgentTools(ctx context.Context) error {
	if _, err := s.open(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	return s.tools.Install(ctx)
}

// projectFolders returns the folders of the projects of this computer.
func (s *Facade) projectFolders() []string {
	var folders []string
	if s.projects != nil {
		for _, p := range s.projects() {
			folders = append(folders, p.Path)
		}
	}
	return folders
}

// folderOf returns the folder that a project of this computer is in now.
func (s *Facade) folderOf(projectID string) (string, bool) {
	for _, p := range s.projects() {
		if p.ID == projectID {
			return p.Path, true
		}
	}
	return "", false
}

// BannedSites returns the sites that agents may not open. Like the other methods about them, it is only
// for the page of the app: nothing that agents or other computers reach may read or change the list.
func (s *Facade) BannedSites() (browser.BannedSites, error) {
	if _, err := s.open(); err != nil {
		return browser.BannedSites{}, err
	}
	sites, lost := s.grants.Banned()
	if sites == nil {
		sites = []string{}
	}
	return browser.BannedSites{Sites: sites, Lost: lost}, nil
}

// BanSite stops agents from opening a site, and returns it as the list keeps it.
func (s *Facade) BanSite(site string) (string, error) {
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
func (s *Facade) UnbanSite(site string) error {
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
func (s *Facade) ResetBannedSites() error {
	if _, err := s.open(); err != nil {
		return err
	}
	return s.grants.ResetBanned()
}

// restartBrowsers closes the browsers that agents use, which were started with the list from before.
func (s *Facade) restartBrowsers() {
	s.mu.Lock()
	agents := s.agents
	s.mu.Unlock()
	if agents != nil {
		agents.CloseBrowsers()
	}
}

// Rename changes the name of a profile.
func (s *Facade) Rename(id, name string) error {
	profiles, err := s.open()
	if err != nil {
		return err
	}
	return profiles.Rename(id, name)
}

// Delete removes a profile with all of its logins, and is refused while its browser is open. The text
// that it returns is a warning about a profile that is gone, although not all of its files are.
func (s *Facade) Delete(id string) (string, error) {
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
func (s *Facade) Check(path string) error {
	if path == "" {
		return nil
	}
	return Check(path)
}

// Selected returns the browser that Open would start now, or why there is none.
func (s *Facade) Selected() (browser.Browser, error) {
	return s.selected()
}

// Open opens a web page in a window of the browser with the profile. The address is checked, because
// it can come from text that the user did not write.
func (s *Facade) Open(id, address string) error {
	address, err := browser.ParseAddress(address)
	if err != nil {
		return err
	}
	return s.launch(id, address)
}

// OpenProfile opens a window of the browser with the profile, for example to sign in somewhere.
func (s *Facade) OpenProfile(id string) error {
	return s.launch(id, "")
}

// OwnProfiles returns the profiles that the user has in the browsers of this computer, as they are now.
func (s *Facade) OwnProfiles() []browser.OwnProfile { return Own(s.found(), s.env) }

// OpenOwn opens a web page with a profile of the user, in the browser at path, or only a window of the
// profile without an address.
func (s *Facade) OpenOwn(path, directory, address string) error {
	return OpenOwn(s.found(), path, directory, address, s.env)
}

// launch starts the browser with a profile. An address has been checked.
func (s *Facade) launch(id, address string) error {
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
