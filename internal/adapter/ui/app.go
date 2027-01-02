// Package ui is the app window: its services, which the page can call, its windows, menus, and notifications, and
// the events that keep the page up to date.
//
// Every exported method of a service can be called by the page. So what only the app may use is a method of App,
// which is no service, or is not exported.
package ui

import (
	"context"
	"io/fs"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"

	"foxterm/internal/adapter/editorgate"
	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/client"
	"foxterm/internal/adapter/remote/host"
	"foxterm/internal/adapter/webguard"
	"foxterm/internal/domain/agenttools"
	"foxterm/internal/domain/browser"
	"foxterm/internal/domain/editor"
	"foxterm/internal/domain/files"
	"foxterm/internal/domain/notify"
	"foxterm/internal/domain/session"
	"foxterm/internal/domain/settings"
	boards "foxterm/internal/usecase/board"
	"foxterm/internal/usecase/bots"
	"foxterm/internal/usecase/checks"
	"foxterm/internal/usecase/guests"
	"foxterm/internal/usecase/orgs"
	"foxterm/internal/usecase/sessions"
	wikis "foxterm/internal/usecase/wiki"
	"foxterm/internal/usecase/worktrees"
)

const title = "FoxTerm"

// appID is the name of the window for the desktop. It must equal StartupWMClass in install.sh, so that
// the window gets the icon of the app. Only its last part may contain "-": xdg-desktop-portal 1.21
// crashes on other IDs.
const appID = "io.github.kimak_lab.foxterm"

// Config is what the window needs before there are terminals.
type Config struct {
	// Version is the one of this app, and Updatable is false for a build that never updates itself.
	Version   string
	Updatable bool
	Settings  SettingsSystem
	Icon      []byte
	// Assets has the built page.
	Assets fs.FS
	// WebviewFolder is where the webview of Windows keeps its data.
	WebviewFolder string
}

// Parts is all that the window shows and changes.
type Parts struct {
	Manager   *sessions.Manager
	Terminals *client.Terminals
	Host      *host.Switch
	Computers *client.Computers
	Worktrees worktrees.Sessions
	Checks    *checks.Service
	Bots      *bots.Service
	Browsers  AppBrowsers
	Languages AppLanguages
	Editors   Editors
	Gate      *editorgate.Gate
	// Door says whether FoxTerm is locked. Guests are who projects are shared with, or nil where that is refused, and
	// OrgComputers has what others share with the user.
	Organizations *orgs.Service
	Door          *orgs.Door
	Guests        *guests.Store
	// Relays are the ways in over the internet.
	Relays       *host.Relays
	OrgComputers *client.OrgComputers
	Wiki         *wikis.Service
	// Boards is nil as long as they do not show.
	Boards *boards.Service
	// Clipboard is nil where the page gets images by itself.
	Clipboard client.LocalClipboard
	// FindFiles returns the files of a folder, and Watcher watches the ones that the user sees.
	FindFiles func(ctx context.Context, dir string) (files.Found, error)
	Watcher   files.Watcher
	// Releases is only asked for if the app is updatable.
	Releases func() (Releases, error)
	// Started is called once the window can show something, and Shutdown ends all of this when the app quits.
	Started  func()
	Shutdown func()
}

// AppBrowsers is what the app itself does with the browsers, besides what the page can do.
type AppBrowsers interface {
	Browsers
	// Use says how to find the browser to run, all browsers, and the projects.
	Use(selected func() (browser.Browser, error), found func() []browser.Browser, projects func() []session.Project)
	// ServePanel runs the browser panel of one connection of the page, until it ends.
	ServePanel(browser.ViewConn)
	// WindowShown is told whether the window of the app can be seen.
	WindowShown(open bool)
	// Changes is told when an agent starts or stops using a profile.
	Changes() <-chan struct{}
	// Enforce cuts off the agents whose project has another folder now, or is gone.
	Enforce()
}

// AppLanguages is what the app itself does with the language servers, besides what the page can do.
type AppLanguages interface {
	LanguageServers
	// Enforce takes permissions back from projects that have another folder now, or are gone.
	Enforce()
}

// App is the app window. Its methods can be called on any thread, and those that tell it about a change return
// at once.
type App struct {
	cfg   Config
	prefs *SettingsService
	app   *application.App
	// visible knows what the user sees.
	visible *notify.Visible

	changed, remoteChanged, computersChanged chan struct{}
	looked                                   chan struct{} // what the user sees has changed
	peopleChanged                            chan struct{}
	controlChanged                           chan struct{} // who has control of a terminal
	editorsChanged                           chan struct{} // the ones at the gate
	checksChanged                            chan struct{} // the checks of projects, and which sessions show them
	botsChanged, botSays                     chan struct{} // the bots, and the chat that the page shows
	organizationsChanged                     chan struct{} // the servers that the user is signed in to
	orgComputersChanged                      chan struct{} // the ones of other members
	chosen                                   chan struct{} // what the user wants to be told about may have changed

	// These are there once Open was called.
	parts   Parts
	window  *application.WebviewWindow
	people  *presence
	notices *notifier
	screens *screenWindows
	tray    *tray
}

// New reads the settings. There is no window before Open.
func New(cfg Config) *App {
	soon := func() chan struct{} { return make(chan struct{}, 1) }
	return &App{
		cfg: cfg, prefs: loadSettings(cfg.Settings), visible: &notify.Visible{},
		changed: soon(), remoteChanged: soon(), computersChanged: soon(), looked: soon(), peopleChanged: soon(),
		controlChanged: soon(), editorsChanged: soon(), organizationsChanged: soon(), orgComputersChanged: soon(), chosen: soon(),
		checksChanged: soon(), botsChanged: soon(), botSays: soon(),
	}
}

// SessionOptions is what the settings say about new terminals.
func (a *App) SessionOptions() session.Options { return sessionOptions(a.prefs.Get()) }

// RemoteDefaults is what the settings say that a new terminal from another computer starts with.
func (a *App) RemoteDefaults() api.Defaults { return remoteDefaults(a.prefs.get()) }

// RemoteAccess reports whether the user lets other computers connect, and on which port.
func (a *App) RemoteAccess() (on bool, port int) {
	s := a.prefs.get()
	return s.RemoteAccess, s.RemotePort
}

// SessionsChanged is told about every change of the projects and terminals of this computer.
func (a *App) SessionsChanged() {
	wake(a.changed)
	wake(a.controlChanged) // a terminal that has ended is not anyone's anymore
	wake(a.checksChanged)  // a terminal gets another ID when it is opened again
	wake(a.botsChanged)    // a chat is only for reading without its project
}

// RemoteChanged is told about changes of what other computers do here, and ComputersChanged of the computers that
// this one is connected with.
func (a *App) RemoteChanged()    { wake(a.remoteChanged) }
func (a *App) ComputersChanged() { wake(a.computersChanged) }

// PeopleChanged is told when others are elsewhere, and ControlChanged when others have control of terminals.
func (a *App) PeopleChanged()  { wake(a.peopleChanged) }
func (a *App) ControlChanged() { wake(a.controlChanged) }

// EditorsChanged is told when editors connect to other computers, or when the user is asked about one.
func (a *App) EditorsChanged() { wake(a.editorsChanged) }

// ChecksChanged is told when the check of a project is set, starts, or ends.
func (a *App) ChecksChanged() { wake(a.checksChanged) }

// EditorsFound returns the editors on this computer, with the programs that the user has chosen.
func (a *App) EditorsFound() []editor.Editor {
	return a.parts.Editors.Find(a.prefs.get().Editors.Programs, a.prefs.projectFolders()...)
}

// ProjectsOf is told all projects of another computer.
func (a *App) ProjectsOf(computer string, projects []session.Project) {
	a.prefs.keepMuted(computer, projects)
}

// AgentTool reports whether the user lets agents on this computer use a tool. The answer can change at any time.
func (a *App) AgentTool(name agenttools.Name) bool { return a.prefs.get().AgentTools.On(name) }

// These pass something on to the page. Nothing that can call them runs before Open.

func (a *App) Output(o session.Output) { a.app.Event.Emit("output", o) }
func (a *App) Draft(d api.DraftState)  { a.app.Event.Emit("draft", d) }
func (a *App) News(n api.News)         { a.app.Event.Emit("control-news", n) }

// LanguageChanged tells the page to ask for the status of the language servers of a project again.
func (a *App) LanguageChanged(projectID string, diagnostics bool) {
	a.app.Event.Emit("language-changed", LanguageChange{ProjectID: projectID, Diagnostics: diagnostics})
}

// Open makes the app and its window, which show nothing before Run.
func (a *App) Open(parts Parts) error {
	a.parts = parts
	a.people = &presence{host: parts.Host, computers: parts.Computers, others: parts.OrgComputers}
	a.notices = newNotifier(wailsDesktop{notifications.New()}, func() settings.Notifications { return a.prefs.get().Notifications })
	a.notices.lang = a.prefs.lang
	a.notices.organization = func(projectID string) string {
		return organizationOf(parts.Guests, parts.Organizations.Memberships, projectID)
	}
	a.screens = &screenWindows{computers: parts.Computers, others: parts.OrgComputers, dark: func() bool { return a.prefs.Get().Dark }, lang: a.prefs.lang}
	updates := &UpdateService{version: a.cfg.Version, updatable: a.cfg.Updatable, enabled: func() bool { return a.prefs.get().CheckUpdates }}
	a.app = application.New(application.Options{
		Name:        title,
		Description: "Control your AI CLIs from one window",
		Icon:        a.cfg.Icon,
		Services: []application.Service{
			application.NewService(&SessionService{
				lang:    a.prefs.lang,
				manager: parts.Manager, terminals: parts.Terminals, visible: a.visible, looked: a.looked, presence: a.people,
				watcher: parts.Watcher, find: parts.FindFiles,
			}),
			application.NewService(&WorktreeService{sessions: parts.Worktrees}),
			application.NewService(&CheckService{checks: parts.Checks}),
			application.NewService(&BotService{bots: parts.Bots}),
			application.NewService(a.prefs),
			application.NewService(updates),
			application.NewService(&RemoteAccessService{host: parts.Host}),
			application.NewService(&RemoteComputersService{computers: parts.Computers, screens: a.screens, gate: parts.Gate}),
			application.NewService(&OrganizationsService{
				lang: a.prefs.lang, orgs: parts.Organizations, door: parts.Door, guests: parts.Guests, computers: parts.OrgComputers, host: parts.Host, relays: parts.Relays, screens: a.screens, projects: parts.Manager.Projects, modes: parts.Manager.Modes,
			}),
			application.NewService(&WikiService{lang: a.prefs.lang, wiki: parts.Wiki, emit: func(event string, data ...any) bool { return application.Get().Event.Emit(event, data...) }}),
			application.NewService(&BoardService{lang: a.prefs.lang, boards: parts.Boards, emit: func(event string, data ...any) bool { return application.Get().Event.Emit(event, data...) }, clip: parts.Clipboard}),
			application.NewService(&NotificationService{notifier: a.notices}),
			application.NewService(&BrowserService{
				browsers:    parts.Browsers,
				openDefault: func(address string) error { return application.Get().Browser.OpenURL(address) },
			}),
			application.NewService(&LanguageService{servers: parts.Languages}),
			application.NewService(&EditorService{
				editors: parts.Editors, folder: parts.Manager.ProjectFolder, avoid: a.prefs.projectFolders,
				computer: func(id string) (client.State, error) {
					c, err := parts.Computers.Get(id)
					if err != nil {
						return client.State{}, err
					}
					return c.State(), nil
				},
				chosen: func() map[editor.ID]string { return a.prefs.get().Editors.Programs }, used: a.prefs.keepEditor,
				check: func(ctx context.Context, id string) error {
					c, err := parts.Computers.Get(id)
					if err != nil {
						return err
					}
					return c.CheckEditors(ctx)
				},
				allow: parts.Gate.Allow,
			}),
		},
		// Without the middleware, markup in the page could call Go.
		Assets:     application.AssetOptions{Handler: application.AssetFileServerFS(a.cfg.Assets), Middleware: webguard.Middleware},
		OnShutdown: parts.Shutdown,
		Linux:      application.LinuxOptions{ApplicationID: appID},
		Windows:    application.WindowsOptions{WebviewUserDataPath: a.cfg.WebviewFolder},
	})
	setMenu(a.app)
	a.screens.app = a.app
	a.app.HandleStream(screenStream, a.screens.serve)
	a.app.HandleStream(panelStream, func(c *application.StreamConn) { parts.Browsers.ServePanel(c) })
	if a.cfg.Updatable {
		releases, err := parts.Releases()
		if err != nil {
			return err
		}
		if err := updates.setup(a.app, releases); err != nil {
			return err
		}
	}
	a.openWindow()
	a.tray = a.newTray()
	a.follow()
	return nil
}

// Show brings the window to the front.
func (a *App) Show() { a.window.Show().Focus() }

// Run shows the window, and returns when the app quits.
func (a *App) Run() error { return a.app.Run() }

// wake tells a goroutine that there is something new, unless it was told already.
func wake(c chan<- struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}
