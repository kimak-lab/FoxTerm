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

	"ai-cli-interactive/internal/control"
	"ai-cli-interactive/internal/session"
)

const title = "AI CLI Interactive"

func runApp() error {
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
	exe, err := os.Executable()
	if err != nil {
		return err
	}

	var app *application.App
	changed := make(chan struct{}, 1)
	manager := session.NewManager(session.Config{
		Claude: findClaude(),
		Hook:   []string{exe, "hook", socket},
		// Diambil sebelum Wails sempat menambah variabelnya sendiri.
		Env:      os.Environ(),
		OnOutput: func(o session.Output) { app.Event.Emit("output", o) },
		OnChange: func() {
			select {
			case changed <- struct{}{}:
			default:
			}
		},
	})

	app = application.New(application.Options{
		Name:        title,
		Description: "Sesi Claude Code interaktif",
		Icon:        icon,
		Services:    []application.Service{application.NewService(&SessionService{manager: manager})},
		Assets:      application.AssetOptions{Handler: application.AssetFileServerFS(assets)},
		OnShutdown:  manager.StopAll,
		Linux:       application.LinuxOptions{ProgramName: "ai-cli-interactive"},
	})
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

	// Menutup jendela tidak mematikan sesi yang masih berjalan.
	window.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if len(manager.List()) > 0 {
			window.Hide()
			e.Cancel()
		}
	})

	menu := app.NewMenu()
	menu.Add("Buka jendela").OnClick(func(*application.Context) { show() })
	menu.AddSeparator()
	menu.Add("Tutup semua sesi dan keluar").OnClick(func(*application.Context) { app.Quit() })
	app.SystemTray.New().SetIcon(icon).SetMenu(menu).OnClick(show)

	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		go func() {
			shown := title
			for range changed {
				list := manager.List()
				app.Event.Emit("sessions", list)
				if t := windowTitle(list); t != shown {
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
	return fmt.Sprintf("(%d menunggu Anda) %s", n, title)
}

// findClaude juga mencari di lokasi pemasangan bawaan, karena PATH aplikasi desktop
// sering lebih pendek daripada PATH terminal.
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
