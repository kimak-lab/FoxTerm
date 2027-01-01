package ui

import (
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"

	"foxterm/internal/adapter/remote/client"
	"foxterm/internal/adapter/remote/host"
	"foxterm/internal/adapter/webguard"
	"foxterm/internal/domain/locale"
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
	others    *client.OrgComputers // of members of organizations, or nil
	dark      func() bool
	lang      func() locale.Lang
}

// guardWindows makes the rules for windows hold for every one, also for those that open later: they have to
// be set before a window runs.
func guardWindows(app *application.App) {
	app.Window.OnCreate(func(w application.Window) {
		if window, ok := w.(*application.WebviewWindow); ok {
			disableKeyMenu(window)
			fixSideButtons(window)
			webguard.KeepOnOwnPages(window)
		}
	})
}

// get returns the connection to a computer: one of the user, or one whose screen somebody else shares.
func (s *screenWindows) get(id string) (*client.Client, error) {
	c, err := s.computers.Get(id)
	if err != nil && s.others != nil {
		return s.others.Screen(id)
	}
	return c, err
}

// open shows the window for a computer.
func (s *screenWindows) open(id string) error {
	c, err := s.get(id)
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
		Title:            locale.T(langOf(s.lang), "Screen of %s", c.State().Name),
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
	if c, err := s.get(id); err == nil {
		c.ServeScreen(conn, systemKeys(w))
	}
}

// closeAll closes all windows, because the app quits.
func (s *screenWindows) closeAll() { s.keepOnly(nil) }

// keep closes the windows of computers that were removed, and of those whose screen is not shared anymore.
func (s *screenWindows) keep() {
	there := map[string]bool{}
	for _, c := range s.computers.List() {
		there[screenWindow+c.ID] = true
	}
	if s.others != nil {
		for _, c := range s.others.List() {
			there[screenWindow+c.ID] = c.Screen.Watch
		}
	}
	s.keepOnly(there)
}

func (s *screenWindows) keepOnly(there map[string]bool) {
	for _, w := range s.app.Window.GetAll() {
		if name := w.Name(); strings.HasPrefix(name, screenWindow) && !there[name] {
			w.Close()
		}
	}
}

// screenMenu is the text of the item of the tray that stops sharing the screen, or "" if nothing is shared.
func screenMenu(lang locale.Lang, s *host.ScreenSharing) string {
	if s == nil {
		return ""
	}
	// Whole sentences, because the words are not in the same order in every language.
	alone, one, several := "Stop sharing the screen", "Stop sharing the screen with %s", "Stop sharing the screen with %d others"
	if s.Kind == "window" {
		alone, one, several = "Stop sharing the window", "Stop sharing the window with %s", "Stop sharing the window with %d others"
	}
	switch n := len(s.Viewers); n {
	case 0:
		return locale.T(lang, alone)
	case 1:
		return locale.T(lang, one, s.Viewers[0].Name)
	default:
		return locale.T(lang, several, n)
	}
}
