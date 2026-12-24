package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/updater"

	"foxterm/internal/control"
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
	store, err := control.StorePath()
	if err != nil {
		return err
	}
	prefs := loadSettings(filepath.Join(filepath.Dir(store), "settings.json"))
	exe, err := os.Executable()
	if err != nil {
		return err
	}

	var app *application.App
	changed := make(chan struct{}, 1)
	manager, err := session.NewManager(session.Config{
		Options: sessionOptions(prefs.Get()),
		Hook:    []string{exe, "hook"},
		Socket:  socket,
		// Captured before Wails can add variables of its own.
		Env:      os.Environ(),
		Store:    store,
		OnOutput: func(o session.Output) { app.Event.Emit("output", o) },
		OnChange: func() {
			select {
			case changed <- struct{}{}:
			default:
			}
		},
	})
	if err != nil {
		return err
	}

	updates := &UpdateService{enabled: func() bool { return prefs.get().CheckUpdates }}
	app = application.New(application.Options{
		Name:        title,
		Description: "Control your AI CLIs from one window",
		Icon:        icon,
		Services: []application.Service{
			application.NewService(&SessionService{manager: manager}),
			application.NewService(prefs),
			application.NewService(updates),
		},
		Assets:     application.AssetOptions{Handler: application.AssetFileServerFS(assets)},
		OnShutdown: manager.Shutdown,
		Linux:      application.LinuxOptions{ApplicationID: appID},
	})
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
	prefs.app, prefs.window, prefs.manager = app, window, manager
	prefs.follow()
	disableKeyMenu(window)
	show := func() { window.Show().Focus() }

	// Closing the window does not kill terminals that are still running.
	window.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if manager.Busy() {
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
	})
	go func() {
		if err := control.Serve(listener, manager, show); !errors.Is(err, net.ErrClosed) {
			log.Print(err)
		}
	}()
	return app.Run()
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

// findProgram looks up an AI CLI, or the program in the env variable if it is set. It also looks
// in the default install location, because the PATH of a desktop app is often shorter than the
// PATH of a terminal.
func findProgram(env, program string) string {
	name := cmp.Or(os.Getenv(env), program)
	if path, err := exec.LookPath(name); err == nil {
		return path
	}
	if home, err := os.UserHomeDir(); err == nil && name == program {
		if path := filepath.Join(home, ".local", "bin", program); exists(path) {
			return path
		}
	}
	return name
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
