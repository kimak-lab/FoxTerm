package ui

import (
	"fmt"
	"runtime"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// newMainWindow makes the window with the terminals. It is the first one, so the rules for all windows are set here.
func newMainWindow(app *application.App, dark bool) *application.WebviewWindow {
	guardWindows(app)
	window := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:            title,
		Width:            1200,
		Height:           780,
		MinWidth:         720,
		MinHeight:        420,
		BackgroundColour: windowColour(dark),
		URL:              "/",
		// Only onto the terminals, see filesDropped.
		EnableFileDrop: true,
	})
	return window
}

// openWindow makes the window, and connects it with the settings and with what the user sees.
func (a *App) openWindow() {
	window := newMainWindow(a.app, a.prefs.Get().Dark)
	a.window = window
	prefs, parts := a.prefs, a.parts
	prefs.app, prefs.window, prefs.manager, prefs.remote = a.app, window, parts.Manager, parts.Host.Set
	parts.Browsers.Use(prefs.selectBrowser, prefs.findBrowsers, parts.Manager.Projects)
	prefs.changed = func() { a.app.Event.Emit("settings", prefs.Get()) }
	prefs.notifying = func(on bool) {
		if !on {
			a.notices.withdrawTest()
		}
		wake(a.chosen)
	}
	prefs.follow()

	// The window is asked, because its events do not tell enough: on Windows, it also loses the focus
	// to the webview inside it, and two events can be handled in the other order.
	var looking sync.Mutex
	look := func() {
		looking.Lock()
		defer looking.Unlock()
		open := window.IsVisible() && !window.IsMinimised()
		if a.visible.SetFocused(window.IsFocused() && open) {
			wake(a.looked)
		}
		// Others still see where the user is while the window only lacks the focus.
		a.people.windowOpen(open)
		parts.Browsers.WindowShown(open)
	}
	for _, event := range []events.WindowEventType{
		events.Common.WindowFocus, events.Common.WindowLostFocus,
		events.Common.WindowShow, events.Common.WindowHide,
		events.Common.WindowMinimise, events.Common.WindowUnMinimise,
	} {
		window.OnWindowEvent(event, func(*application.WindowEvent) { look() })
	}

	window.OnWindowEvent(events.Common.WindowFilesDropped, a.filesDropped)

	// Closing the window does not kill terminals that are still running, and does not lock out the
	// computers that may connect. On macOS, an app always keeps running without a window, until the
	// user quits it.
	window.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if parts.Manager.Busy() || prefs.get().RemoteAccess || runtime.GOOS == "darwin" {
			window.Hide()
			e.Cancel()
			// Not every system reports that a hidden window lost the focus.
			look()
			return
		}
		// The app quits with its last window.
		a.screens.closeAll()
	})
}

func windowTitle(waiting int) string {
	if waiting == 0 {
		return title
	}
	return fmt.Sprintf("(%d waiting for you) %s", waiting, title)
}
