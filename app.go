package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
	"github.com/wailsapp/wails/v3/pkg/updater"

	"foxterm/internal/control"
	"foxterm/internal/notify"
	"foxterm/internal/remote/api"
	"foxterm/internal/remote/client"
	"foxterm/internal/remote/host"
	"foxterm/internal/screen"
	"foxterm/internal/session"
	"foxterm/internal/settings"
	"foxterm/internal/webguard"
	"foxterm/internal/worktree"
)

const title = "FoxTerm"

// appID is the name of the window for the desktop. It must equal StartupWMClass in install.sh, so that
// the window gets the icon of the app. Only its last part may contain "-": xdg-desktop-portal 1.21
// crashes on other IDs.
const appID = "io.github.kimak_lab.foxterm"

func runApp() error {
	// During an update this process may be the helper that replaces the binary. It must get
	// here before the single-instance lock, which the old version still holds.
	updater.HandleHelperMode()

	socket, err := control.SocketPath()
	if err != nil {
		return err
	}
	listener, ok, err := control.Listen(socket)
	if err != nil {
		return err
	}
	if !ok {
		return control.NewClient(socket).Show(context.Background())
	}
	defer listener.Close()
	setupEnv()
	store, err := control.StorePath()
	if err != nil {
		return err
	}
	prefs := loadSettings(filepath.Join(filepath.Dir(store), "settings.json"))
	browsers := newBrowserService(filepath.Dir(store))
	// This also deletes what is left of deleted profiles. An error is shown in the settings.
	go browsers.open()
	exe, err := os.Executable()
	if err != nil {
		return err
	}

	_, remoteSocket, err := control.FindSockets()
	if err != nil {
		return err
	}

	var app *application.App
	var remote *host.Switch
	// Captured before Wails can add variables of its own.
	env := os.Environ()
	changed, remoteChanged, computersChanged := make(chan struct{}, 1), make(chan struct{}, 1), make(chan struct{}, 1)
	looked := make(chan struct{}, 1) // what the user sees has changed
	peopleChanged := make(chan struct{}, 1)
	controlChanged := make(chan struct{}, 1) // who has control of a terminal
	commentsChanged := make(chan struct{}, 1)
	chosen := make(chan struct{}, 1) // what the user wants to be told about may have changed
	worktrees, err := openWorktrees(store, env)
	if err != nil {
		return err
	}
	manager, err := session.NewManager(session.Config{
		Options:  sessionOptions(prefs.Get()),
		Hook:     []string{exe, "hook"},
		Socket:   socket,
		Env:      env,
		Store:    store,
		Browser:  browsers.sessionBrowser,
		Worktree: worktrees.Lookup,
		OnMoved: func(projectID, from, to string) {
			worktrees.Moved(context.Background(), projectID, from, to)
		},
		// The comments follow the names of terminals, and go with their project.
		OnRenamed:        func(projectID, from, to string) { remote.TerminalRenamed(projectID, from, to) },
		OnProjectRemoved: func(projectID, name string) { remote.ProjectRemoved(projectID, name) },
		OnChange: func() {
			wake(changed)
			wake(commentsChanged) // a terminal that is reopened has another ID
			wake(controlChanged)  // a terminal that has ended is not anyone's anymore
			remote.Changed()
		},
		OnAnswer:  func(i session.Info, ok bool) { remote.Answered(i, ok) },
		OnControl: func(e session.ControlEvent) { remote.Controlled(e) },
	})
	if err != nil {
		return err
	}
	language := newLanguageService(filepath.Dir(store), env, manager.Projects,
		func(c LanguageChange) { app.Event.Emit("language-changed", c) })
	remoteFolder := remoteFolder(store)
	// Nothing of it runs before the user sets it up, or a device asks for the screen.
	var shared screen.System
	if runtime.GOOS == "linux" {
		shared = screen.New(remoteFolder)
	}
	remote = host.NewSwitch(host.SwitchConfig{
		Folder: remoteFolder, Socket: remoteSocket, Manager: manager, App: version,
		Defaults:   func() api.Defaults { return remoteDefaults(prefs.get()) },
		OnChange:   func() { wake(remoteChanged) },
		OnPresence: func() { wake(peopleChanged) },
		OnControl:  func() { wake(controlChanged) },
		OnDraft:    func(d api.DraftState) { app.Event.Emit("draft", d) },
		OnNews:     func(n api.News) { app.Event.Emit("control-news", n) },
		Comments:   filepath.Join(filepath.Dir(store), "comments.json"),
		OnComments: func() { wake(commentsChanged) },
		Screen:     shared,
	})

	output := func(o session.Output) { app.Event.Emit("output", o) }
	computers := client.NewComputers(client.ComputersConfig{
		Folder: remoteFolder, App: version, Open: client.SSH{Env: os.Environ()}.Open,
		OnOutput: output, OnChange: func() { wake(computersChanged) },
		OnProjects:    prefs.keepMuted,
		OnPresence:    func() { wake(peopleChanged) },
		OnControl:     func() { wake(controlChanged) },
		OnControlNews: func(n api.News) { app.Event.Emit("control-news", n) },
		OnDraft:       func(d api.DraftState) { app.Event.Emit("draft", d) },
		OnComments:    func() { wake(commentsChanged) },
	})
	terminals := client.NewTerminals(manager, session.NewWindow(manager, output), computers)
	visible := &notify.Visible{}
	people := &presence{host: remote, computers: computers}
	notices := newNotifier(wailsDesktop{notifications.New()}, func() settings.Notifications { return prefs.get().Notifications })
	screens := &screenWindows{computers: computers, dark: func() bool { return prefs.Get().Dark }}
	updates := &UpdateService{enabled: func() bool { return prefs.get().CheckUpdates }}
	app = application.New(application.Options{
		Name:        title,
		Description: "Control your AI CLIs from one window",
		Icon:        icon,
		Services: []application.Service{
			application.NewService(&SessionService{manager: manager, terminals: terminals, visible: visible, looked: looked, presence: people}),
			application.NewService(&WorktreeService{sessions: worktree.Sessions{Store: worktrees, Manager: manager}}),
			application.NewService(prefs),
			application.NewService(updates),
			application.NewService(&RemoteAccessService{host: remote}),
			application.NewService(&RemoteComputersService{computers: computers, screens: screens}),
			application.NewService(&NotificationService{notifier: notices}),
			application.NewService(browsers),
			application.NewService(language),
		},
		// Without the middleware, markup in the page could call Go.
		Assets: application.AssetOptions{Handler: application.AssetFileServerFS(assets), Middleware: webguard.Middleware},
		OnShutdown: func() {
			// First, so that the browsers of agents end the way that keeps their logins.
			browsers.close()
			language.close()
			computers.Close()
			remote.Close()
			manager.Shutdown()
		},
		Linux:   application.LinuxOptions{ApplicationID: appID},
		Windows: application.WindowsOptions{WebviewUserDataPath: filepath.Join(filepath.Dir(store), "webview")},
	})
	setMenu(app)
	screens.app = app
	guardWindows(app)
	app.HandleStream(screenStream, screens.serve)
	app.HandleStream(panelStream, func(c *application.StreamConn) { browsers.servePanel(c) })
	if version != devVersion {
		if err := updates.setup(app); err != nil {
			return err
		}
		app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
			go updates.watch(app.Context())
		})
	}
	window := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:            title,
		Width:            1200,
		Height:           780,
		MinWidth:         720,
		MinHeight:        420,
		BackgroundColour: windowColour(prefs.Get().Dark),
		URL:              "/",
	})
	prefs.app, prefs.window, prefs.manager, prefs.remote = app, window, manager, remote.Set
	browsers.selected, browsers.projects = prefs.selectBrowser, manager.Projects
	prefs.changed = func() { app.Event.Emit("settings", prefs.Get()) }
	prefs.notifying = func(on bool) {
		if !on {
			notices.withdrawTest()
		}
		wake(chosen)
	}
	prefs.follow()
	show := func() { window.Show().Focus() }

	// The window is asked, because its events do not tell enough: on Windows, it also loses the focus
	// to the webview inside it, and two events can be handled in the other order.
	var looking sync.Mutex
	look := func() {
		looking.Lock()
		defer looking.Unlock()
		open := window.IsVisible() && !window.IsMinimised()
		if visible.SetFocused(window.IsFocused() && open) {
			wake(looked)
		}
		// Others still see where the user is while the window only lacks the focus.
		people.windowOpen(open)
		browsers.windowShown(open)
	}
	for _, event := range []events.WindowEventType{
		events.Common.WindowFocus, events.Common.WindowLostFocus,
		events.Common.WindowShow, events.Common.WindowHide,
		events.Common.WindowMinimise, events.Common.WindowUnMinimise,
	} {
		window.OnWindowEvent(event, func(*application.WindowEvent) { look() })
	}

	// Closing the window does not kill terminals that are still running, and does not lock out the
	// computers that may connect. On macOS, an app always keeps running without a window, until the
	// user quits it.
	window.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if manager.Busy() || prefs.get().RemoteAccess || runtime.GOOS == "darwin" {
			window.Hide()
			e.Cancel()
			// Not every system reports that a hidden window lost the focus.
			look()
			return
		}
		// The app quits with its last window.
		screens.keep(nil)
	})

	menu := app.NewMenu()
	menu.Add("Open window").OnClick(func(*application.Context) { show() })
	stopScreen := menu.Add("Stop sharing the screen").SetHidden(true).OnClick(func(*application.Context) {
		if err := remote.StopScreen(); err != nil {
			log.Printf("cannot keep that the screen was stopped: %v", err)
		}
	})
	menu.AddSeparator()
	menu.Add("Stop all terminals and quit").OnClick(func(*application.Context) { app.Quit() })
	app.SystemTray.New().SetIcon(icon).SetMenu(menu).OnClick(show)

	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		go func() {
			shown := title
			rules := notify.NewRules(notices)
			// everything returns the terminals of this computer and of the others, for notifications.
			everything := func() ([]session.Info, map[string]notify.Remote) {
				others, remote := otherSessions(computers.List(), prefs.get().Notifications.Computers)
				return append(manager.List(), others...), remote
			}
			// due wakes this loop when an event has been open long enough to tell the user about it.
			due := time.NewTimer(0)
			for {
				select {
				case <-changed:
					projects := manager.Projects()
					app.Event.Emit("projects", projects)
					prefs.keepMuted("", projects)
					// Not here, because closing a browser takes a while.
					go browsers.enforce()
					go language.enforce()
				case <-computersChanged:
					list := computers.List()
					app.Event.Emit("remote-computers", list)
					screens.keep(list)
				case <-looked:
				case <-chosen:
				case <-due.C:
				case id := <-notices.clicked:
					// How far show brings the window forward is up to the system.
					sessions, _ := everything()
					notices.open(id, sessions, show, func(t target) { app.Event.Emit("open-terminal", t) })
				}
				if t := windowTitle(terminals.Waiting()); t != shown {
					window.SetTitle(t)
					shown = t
				}
				due.Stop()
				sessions, remote := everything()
				notices.follow(sessions)
				choices := prefs.get().Notifications
				state := notify.State{
					Sessions: sessions, Remote: remote, Seen: visible.Seen, Off: silenced(choices), Muted: mutedProjects(choices),
				}
				if next := rules.Update(time.Now(), state); !next.IsZero() {
					due.Reset(time.Until(next))
				}
			}
		}()
		go func() {
			// On its own, because the lists can change often. Only a change is passed on, at most ten
			// times a second.
			var told []byte
			for range peopleChanged {
				list := people.people()
				if body, err := json.Marshal(list); err == nil && !bytes.Equal(body, told) {
					told = body
					app.Event.Emit("presence", list)
				}
				time.Sleep(100 * time.Millisecond)
			}
		}()
		go func() {
			// On its own, so that a request for control arrives at once. Only a change is passed on.
			var told []byte
			for range controlChanged {
				list := people.controls()
				if body, err := json.Marshal(list); err == nil && !bytes.Equal(body, told) {
					told = body
					app.Event.Emit("control", list)
				}
			}
		}()
		go func() {
			// Only a change is passed on, at most ten times a second.
			var told []byte
			for range commentsChanged {
				list := people.commentCounts()
				if body, err := json.Marshal(list); err == nil && !bytes.Equal(body, told) {
					told = body
					app.Event.Emit("comments", list)
				}
				time.Sleep(100 * time.Millisecond)
			}
		}()
		go func() {
			shown := ""
			for range remoteChanged {
				app.Event.Emit("remote-access")
				if text := screenMenu(remote.Screen()); text != shown {
					shown = text
					stopScreen.SetHidden(text == "")
					if text != "" {
						stopScreen.SetLabel(text)
					}
					menu.Update()
				}
			}
		}()
		// On its own, so that nothing delays how fast the window shows that an agent uses a browser.
		go func() {
			for range browsers.changes {
				app.Event.Emit("browser-uses", browsers.Uses())
			}
		}()
		if err := computers.Start(); err != nil {
			log.Printf("cannot connect to other computers: %v", err)
		}
	})
	if prefs.get().RemoteAccess {
		// The app also works without it, and the settings page shows the error.
		if err := remote.Set(true); err != nil {
			log.Printf("cannot turn on remote access: %v", err)
		}
	}
	go func() {
		if err := control.Serve(listener, manager, client.NewAgents(computers), show); !errors.Is(err, net.ErrClosed) {
			log.Print(err)
		}
	}()
	return app.Run()
}

// wake tells a goroutine that there is something new, unless it was told already.
func wake(c chan<- struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

func windowTitle(waiting int) string {
	if waiting == 0 {
		return title
	}
	return fmt.Sprintf("(%d waiting for you) %s", waiting, title)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
