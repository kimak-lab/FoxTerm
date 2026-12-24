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

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/updater"

	"foxterm/internal/control"
	"foxterm/internal/remote/api"
	"foxterm/internal/remote/client"
	"foxterm/internal/remote/host"
	"foxterm/internal/session"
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
	changed, remoteChanged, computersChanged := make(chan struct{}, 1), make(chan struct{}, 1), make(chan struct{}, 1)
	manager, err := session.NewManager(session.Config{
		Options: sessionOptions(prefs.Get()),
		Hook:    []string{exe, "hook"},
		Socket:  socket,
		// Captured before Wails can add variables of its own.
		Env:   os.Environ(),
		Store: store,
		OnChange: func() {
			notify(changed)
			remote.Changed()
		},
		OnAnswer: func(i session.Info, ok bool) { remote.Answered(i, ok) },
	})
	if err != nil {
		return err
	}
	remoteFolder := remoteFolder(store)
	remote = host.NewSwitch(host.SwitchConfig{
		Folder: remoteFolder, Socket: remoteSocket, Manager: manager, App: version,
		Defaults: func() api.Defaults { return remoteDefaults(prefs.get()) },
		OnChange: func() { notify(remoteChanged) },
	})

	output := func(o session.Output) { app.Event.Emit("output", o) }
	computers := client.NewComputers(client.ComputersConfig{
		Folder: remoteFolder, App: version, Open: client.SSH{Env: os.Environ()}.Open,
		OnOutput: output, OnChange: func() { notify(computersChanged) },
	})
	terminals := client.NewTerminals(manager, session.NewWindow(manager, output), computers)
	updates := &UpdateService{enabled: func() bool { return prefs.get().CheckUpdates }}
	app = application.New(application.Options{
		Name:        title,
		Description: "Control your AI CLIs from one window",
		Icon:        icon,
		Services: []application.Service{
			application.NewService(&SessionService{manager: manager, terminals: terminals}),
			application.NewService(prefs),
			application.NewService(updates),
			application.NewService(&RemoteAccessService{host: remote}),
			application.NewService(&RemoteComputersService{computers: computers}),
		},
		Assets: application.AssetOptions{Handler: application.AssetFileServerFS(assets)},
		OnShutdown: func() {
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
	prefs.follow()
	disableKeyMenu(window)
	show := func() { window.Show().Focus() }

	// Closing the window does not kill terminals that are still running, and does not lock out the
	// computers that may connect. On macOS, an app always keeps running without a window, until the
	// user quits it.
	window.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if manager.Busy() || prefs.get().RemoteAccess || runtime.GOOS == "darwin" {
			window.Hide()
			e.Cancel()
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
			for range changed {
				app.Event.Emit("projects", manager.Projects())
				if t := windowTitle(manager.List()); t != shown {
					window.SetTitle(t)
					shown = t
				}
			}
		}()
		go func() {
			for range remoteChanged {
				app.Event.Emit("remote-access")
			}
		}()
		go func() {
			for range computersChanged {
				app.Event.Emit("remote-computers", computers.List())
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

// notify tells a goroutine that there is something new, unless it was told already.
func notify(c chan<- struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

func windowTitle(list []session.Info) string {
	n := 0
	for _, s := range list {
		if s.Status == session.Permission || s.Status == session.Question || s.Status == session.Confirm {
			n++
		}
	}
	if n == 0 {
		return title
	}
	return fmt.Sprintf("(%d waiting for you) %s", n, title)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
