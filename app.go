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

	"ai-cli-interactive/internal/control"
	"ai-cli-interactive/internal/session"
)

const title = "AI CLI Interactive"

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
	exe, err := os.Executable()
	if err != nil {
		return err
	}

	var app *application.App
	changed := make(chan struct{}, 1)
	manager, err := session.NewManager(session.Config{
		Claude: findClaude(),
		Hook:   []string{exe, "hook", socket},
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

	updates := &UpdateService{}
	app = application.New(application.Options{
		Name:        title,
		Description: "Interactive Claude Code sessions",
		Icon:        icon,
		Services: []application.Service{
			application.NewService(&SessionService{manager: manager}),
			application.NewService(updates),
		},
		Assets:     application.AssetOptions{Handler: application.AssetFileServerFS(assets)},
		OnShutdown: manager.Shutdown,
		Linux:      application.LinuxOptions{ProgramName: "ai-cli-interactive"},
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
		BackgroundColour: application.NewRGB(22, 24, 29),
		URL:              "/",
	})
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
		if s.Status == session.Permission || s.Status == session.Question {
			n++
		}
	}
	if n == 0 {
		return title
	}
	return fmt.Sprintf("(%d waiting for you) %s", n, title)
}

// findClaude also looks in the default install location, because the PATH of a desktop app
// is often shorter than the PATH of a terminal.
func findClaude() string {
	name := cmp.Or(os.Getenv("CLAUDE_BIN"), "claude")
	if path, err := exec.LookPath(name); err == nil {
		return path
	}
	if home, err := os.UserHomeDir(); err == nil && name == "claude" {
		if path := filepath.Join(home, ".local", "bin", "claude"); exists(path) {
			return path
		}
	}
	return name
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
