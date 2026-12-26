package main

import (
	"context"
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
	"foxterm/internal/session"
	"foxterm/internal/settings"
	"foxterm/internal/webguard"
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
	chosen := make(chan struct{}, 1) // what the user wants to be told about may have changed
	manager, err := session.NewManager(session.Config{
		Options: sessionOptions(prefs.Get()),
		Hook:    []string{exe, "hook"},
		Socket:  socket,
		Env:     env,
		Store:   store,
		Browser: browsers.sessionBrowser,
		OnChange: func() {
			wake(changed)
			remote.Changed()
		},
		OnAnswer: func(i session.Info, ok bool) { remote.Answered(i, ok) },
	})
	if err != nil {
		return err
	}
	language := newLanguageService(filepath.Dir(store), env, manager.Projects,
		func(c LanguageChange) { app.Event.Emit("language-changed", c) })
	remoteFolder := remoteFolder(store)
	remote = host.NewSwitch(host.SwitchConfig{
		Folder: remoteFolder, Socket: remoteSocket, Manager: manager, App: version,
		Defaults: func() api.Defaults { return remoteDefaults(prefs.get()) },
		OnChange: func() { wake(remoteChanged) },
	})

	output := func(o session.Output) { app.Event.Emit("output", o) }
	computers := client.NewComputers(client.ComputersConfig{
		Folder: remoteFolder, App: version, Open: client.SSH{Env: os.Environ()}.Open,
		OnOutput: output, OnChange: func() { wake(computersChanged) },
		OnProjects: prefs.keepMuted,
	})
	terminals := client.NewTerminals(manager, session.NewWindow(manager, output), computers)
	visible := &notify.Visible{}
	notices := newNotifier(wailsDesktop{notifications.New()}, func() settings.Notifications { return prefs.get().Notifications })
	updates := &UpdateService{enabled: func() bool { return prefs.get().CheckUpdates }}
	app = application.New(application.Options{
		Name:        title,
		Description: "Control your AI CLIs from one window",
		Icon:        icon,
		Services: []application.Service{
			application.NewService(&SessionService{manager: manager, terminals: terminals, visible: visible, looked: looked}),
			application.NewService(prefs),
			application.NewService(updates),
			application.NewService(&RemoteAccessService{host: remote}),
			application.NewService(&RemoteComputersService{computers: computers}),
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
	disableKeyMenu(window)
	webguard.KeepOnOwnPages(window)
	show := func() { window.Show().Focus() }

	// The window is asked, because its events do not tell enough: on Windows, it also loses the focus
	// to the webview inside it, and two events can be handled in the other order.
	var looking sync.Mutex
	look := func() {
		looking.Lock()
		defer looking.Unlock()
		if visible.SetFocused(window.IsFocused() && window.IsVisible() && !window.IsMinimised()) {
			wake(looked)
		}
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
		}
	})

	menu := app.NewMenu()
	menu.Add("Open window").OnClick(func(*application.Context) { show() })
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
					app.Event.Emit("remote-computers", computers.List())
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
			for range remoteChanged {
				app.Event.Emit("remote-access")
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
