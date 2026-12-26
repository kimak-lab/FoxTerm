package ui

import (
	"fmt"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"

	"foxterm/internal/adapter/remote/client"
	"foxterm/internal/adapter/remote/host"
	"foxterm/internal/adapter/webguard"
)

// screenStream is the stream that a window with the screen of another computer opens. Only such a window
// gets anything over it, and nothing for agents or other computers has it.
const screenStream = "screen"

// screenWindow starts the name of such a window. The rest is the ID of the computer.
const screenWindow = "screen-"

// screenWindows has the windows that show the screens of other computers, one for each computer.
type screenWindows struct {
	app       *application.App
	computers *client.Computers
	dark      func() bool
}

// guardWindows makes the rules for windows hold for every one, also for those that open later: they have to
// be set before a window runs.
func guardWindows(app *application.App) {
	app.Window.OnCreate(func(w application.Window) {
		if window, ok := w.(*application.WebviewWindow); ok {
			disableKeyMenu(window)
			webguard.KeepOnOwnPages(window)
		}
	})
}

// open shows the window for a computer.
func (s *screenWindows) open(id string) error {
	c, err := s.computers.Get(id)
	if err != nil {
		return err
	}
	if w, ok := s.app.Window.GetByName(screenWindow + id); ok {
		w.UnMinimise()
		w.Show().Focus()
		return nil
	}
	s.app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:             screenWindow + id,
		Title:            fmt.Sprintf("Screen of %s", c.State().Name),
		Width:            1280,
		Height:           800,
		MinWidth:         480,
		MinHeight:        320,
		BackgroundColour: windowColour(s.dark()),
		// The page shows the screen instead of the terminals, see +layout.svelte.
		URL: "/?screen",
	})
	return nil
}

// serve connects a window to its computer, until it closes.
func (s *screenWindows) serve(conn *application.StreamConn) {
	defer conn.Close()
	w := conn.Window()
	if w == nil {
		return
	}
	id, ok := strings.CutPrefix(w.Name(), screenWindow)
	if !ok {
		return
	}
	if c, err := s.computers.Get(id); err == nil {
		c.ServeScreen(conn)
	}
}

// keep closes the windows of computers that were removed. With none, it closes all.
func (s *screenWindows) keep(list []client.State) {
	there := map[string]bool{}
	for _, c := range list {
		there[screenWindow+c.ID] = true
	}
	for _, w := range s.app.Window.GetAll() {
		if name := w.Name(); strings.HasPrefix(name, screenWindow) && !there[name] {
			w.Close()
		}
	}
}

// screenMenu is the text of the item of the tray that stops sharing the screen, or "" if nothing is shared.
func screenMenu(s *host.ScreenSharing) string {
	if s == nil {
		return ""
	}
	what := "screen"
	if s.Kind == "window" {
		what = "window"
	}
	switch n := len(s.Viewers); n {
	case 0:
		return fmt.Sprintf("Stop sharing the %s", what)
	case 1:
		return fmt.Sprintf("Stop sharing the %s with %s", what, s.Viewers[0].Name)
	default:
		return fmt.Sprintf("Stop sharing the %s with %d devices", what, n)
	}
}
