package ui

import (
	"log"
	"runtime"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// setMenu replaces the default menu of macOS, which has items such as Reload. The Edit menu is what
// makes Cmd+C and Cmd+V work. The other systems show no menu.
func setMenu(app *application.App) {
	if runtime.GOOS != "darwin" {
		return
	}
	menu := app.NewMenu()
	for _, role := range []application.Role{application.AppMenu, application.EditMenu, application.WindowMenu} {
		menu.AddRole(role)
	}
	app.Menu.SetApplicationMenu(menu)
}

// tray is the menu of the icon in the tray.
type tray struct {
	menu       *application.Menu
	stopScreen *application.MenuItem
}

func (a *App) newTray() *tray {
	menu := a.app.NewMenu()
	menu.Add("Open window").OnClick(func(*application.Context) { a.Show() })
	stopScreen := menu.Add("Stop sharing the screen").SetHidden(true).OnClick(func(*application.Context) {
		if err := a.parts.Host.StopScreen(); err != nil {
			log.Printf("cannot keep that the screen was stopped: %v", err)
		}
	})
	menu.AddSeparator()
	menu.Add("Stop all terminals and quit").OnClick(func(*application.Context) { a.app.Quit() })
	a.app.SystemTray.New().SetIcon(a.cfg.Icon).SetMenu(menu).OnClick(a.Show)
	return &tray{menu: menu, stopScreen: stopScreen}
}

// sharing shows what the user can stop sharing, or hides that for "".
func (t *tray) sharing(text string) {
	t.stopScreen.SetHidden(text == "")
	if text != "" {
		t.stopScreen.SetLabel(text)
	}
	t.menu.Update()
}
