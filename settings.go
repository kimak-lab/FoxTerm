package main

import (
	"cmp"
	"context"
	"log"
	"os"
	"path/filepath"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"foxterm/internal/browser"
	"foxterm/internal/session"
	"foxterm/internal/settings"
)

// SettingsState is what the UI needs to show the settings.
type SettingsState struct {
	Settings settings.Settings `json:"settings"`
	// Dark is the theme to show, after following the desktop if needed.
	Dark bool `json:"dark"`
	// Detected are the programs used where the settings name none.
	Detected settings.Programs `json:"detected"`
	// Browsers are the ones found on this computer, also those that cannot be used.
	Browsers []browser.Browser `json:"browsers"`
}

// SettingsService is the settings API used by the UI.
type SettingsService struct {
	path    string
	app     *application.App
	window  *application.WebviewWindow
	manager *session.Manager
	// remote turns remote access on or off.
	remote func(on bool) error
	// notifying is told whether the user wants notifications at all, when the settings are applied.
	notifying func(on bool)
	// changed is told when the app itself has changed the settings, so that the page gets them.
	changed func()

	// saving keeps two changes from being applied in a different order than they are saved.
	saving sync.Mutex

	mu      sync.Mutex
	current settings.Settings
}

// loadSettings never fails: without a readable file the app opens with the defaults.
func loadSettings(path string) *SettingsService {
	s, err := settings.Load(path)
	if err != nil {
		log.Print(err)
	}
	return &SettingsService{path: path, current: s}
}

// follow applies the theme once the app runs, because the desktop's theme is not known before
// that, and again whenever the desktop changes it.
func (s *SettingsService) follow() {
	refresh := func(*application.ApplicationEvent) {
		if s.get().Theme != settings.System {
			return
		}
		go func() {
			s.saving.Lock()
			defer s.saving.Unlock()
			// Save returns its result instead, so that the UI never sees changes out of order.
			s.app.Event.Emit("settings", s.apply())
		}()
	}
	s.app.Event.OnApplicationEvent(events.Common.ApplicationStarted, refresh)
	s.app.Event.OnApplicationEvent(events.Common.ThemeChanged, refresh)
}

func (s *SettingsService) get() settings.Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.current
}

func (s *SettingsService) Get() SettingsState {
	current := s.get()
	browsers := s.findBrowsers()
	return SettingsState{Settings: current, Dark: s.dark(current.Theme), Detected: detectPrograms(browsers), Browsers: browsers}
}

// findBrowsers does not take what PATH finds in the folder of a project, where agents write.
func (s *SettingsService) findBrowsers() []browser.Browser {
	var projects []string
	// There is none yet while the app starts.
	if s.manager != nil {
		for _, p := range s.manager.Projects() {
			projects = append(projects, p.Path)
		}
	}
	return browser.Find(projects...)
}

// Save checks and stores the settings, then applies them right away.
func (s *SettingsService) Save(next settings.Settings) (SettingsState, error) {
	s.saving.Lock()
	defer s.saving.Unlock()
	if err := next.Check(s.get()); err != nil {
		return SettingsState{}, err
	}
	before := s.get().RemoteAccess
	if next.RemoteAccess != before {
		if err := s.remote(next.RemoteAccess); err != nil {
			return SettingsState{}, err
		}
	}
	if err := next.Save(s.path); err != nil {
		// The other way around, it stays off: that is what the user wants now.
		if next.RemoteAccess && !before {
			_ = s.remote(false)
		}
		return SettingsState{}, err
	}
	s.mu.Lock()
	s.current = next
	s.mu.Unlock()
	return s.apply(), nil
}

// keepMuted keeps the muted projects of one computer, of this one if computer is empty, in step with
// all projects that it has. Only call it with a list that the computer has given: a project that is
// not in it is forgotten.
func (s *SettingsService) keepMuted(computer string, projects []session.Project) {
	// The usual case, which must not wait for a save.
	if len(s.get().Notifications.Muted) == 0 {
		return
	}
	s.saving.Lock()
	defer s.saving.Unlock()
	next := s.get()
	muted, changed := followProjects(next.Notifications.Muted, computer, projects)
	if !changed {
		return
	}
	next.Notifications.Muted = muted
	if err := next.Save(s.path); err != nil {
		log.Printf("cannot save the muted projects: %v", err)
	}
	s.mu.Lock()
	s.current = next
	s.mu.Unlock()
	s.changed()
}

// Fonts lists the installed monospace fonts.
func (s *SettingsService) Fonts(ctx context.Context) ([]string, error) { return settings.Fonts(ctx) }

// Models asks an AI CLI which models the user can choose. This takes a moment.
func (s *SettingsService) Models(ctx context.Context, kind session.Kind) ([]session.Model, error) {
	return s.manager.Models(ctx, kind)
}

// PickProgram opens a file picker. The result is empty if it is cancelled.
func (s *SettingsService) PickProgram(current string) (string, error) {
	dir := filepath.Dir(current)
	if !filepath.IsAbs(current) || !exists(dir) {
		dir = programsFolder()
	}
	return application.Get().Dialog.OpenFile().
		CanChooseFiles(true).
		CanChooseDirectories(false).
		ShowHiddenFiles(true).
		SetTitle("Choose a program").
		SetDirectory(dir).
		PromptForSingleSelection()
}

// apply passes the settings on. The caller holds saving.
func (s *SettingsService) apply() SettingsState {
	state := s.Get()
	s.manager.Configure(sessionOptions(state))
	s.notifying(state.Settings.Notifications.Enabled)
	s.window.SetBackgroundColour(windowColour(state.Dark))
	return state
}

func (s *SettingsService) dark(theme settings.Theme) bool {
	if theme == settings.System {
		return s.app != nil && s.app.Env.IsDarkMode()
	}
	return theme == settings.Dark
}

func sessionOptions(state SettingsState) session.Options {
	p, found := state.Settings.Programs, state.Detected
	return session.Options{
		Presets: map[session.Kind]session.Preset{
			session.Claude: session.Preset(state.Settings.Claude),
			session.Codex:  session.Preset(state.Settings.Codex),
		},
		Claude:      cmp.Or(p.Claude, found.Claude),
		Codex:       cmp.Or(p.Codex, found.Codex),
		Shell:       cmp.Or(p.Shell, found.Shell),
		Scrollback:  state.Settings.Scrollback,
		Light:       !state.Dark,
		SkipConfirm: !state.Settings.ConfirmSend,
	}
}

// windowColour is shown until the page has loaded.
func windowColour(dark bool) application.RGBA {
	if dark {
		return application.NewRGB(22, 24, 29)
	}
	return application.NewRGB(255, 255, 255)
}

func detectPrograms(browsers []browser.Browser) settings.Programs {
	// Without a browser that can be used, there is none.
	chosen, _ := browser.Select("", browsers)
	return settings.Programs{
		Claude:  findProgram("CLAUDE_BIN", "claude"),
		Codex:   findProgram("CODEX_BIN", "codex"),
		Shell:   session.DefaultShell(os.Environ()),
		Browser: chosen.Path,
	}
}
