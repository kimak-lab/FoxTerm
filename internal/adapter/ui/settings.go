package ui

import (
	"cmp"
	"context"
	"log"
	"maps"
	"os"
	"path/filepath"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"foxterm/internal/domain/agenttools"
	"foxterm/internal/domain/browser"
	"foxterm/internal/domain/editor"
	"foxterm/internal/domain/locale"
	"foxterm/internal/domain/session"
	"foxterm/internal/domain/settings"
	"foxterm/internal/usecase/notices"
	"foxterm/internal/usecase/sessions"
)

// SettingsState is what the UI needs to show the settings.
type SettingsState struct {
	Settings settings.Settings `json:"settings"`
	// Dark is the theme to show, after following the desktop if needed.
	Dark bool `json:"dark"`
	// Locale is the language to show, after following the system if needed.
	Locale locale.Lang `json:"locale"`
	// Detected are the programs used where the settings name none.
	Detected settings.Programs `json:"detected"`
	// Browsers are the ones found on this computer, also those that cannot be used.
	Browsers []browser.Browser `json:"browsers"`
	// AgentTools are all tools that agents can get, with their defaults.
	AgentTools []agenttools.Tool `json:"agentTools"`
}

// SettingsSystem is what the settings need of this computer.
type SettingsSystem interface {
	Load() (settings.Settings, error)
	Save(settings.Settings) error
	// Check reports what is wrong with settings that are about to replace old, also with their programs.
	Check(s, old settings.Settings) error
	// Fonts lists the installed monospace fonts.
	Fonts(ctx context.Context) ([]string, error)
	// Browsers finds the browsers, but none in the folders to avoid. SelectBrowser returns the one to
	// start if the user has chosen a program, or "".
	Browsers(avoid ...string) []browser.Browser
	SelectBrowser(chosen string, found []browser.Browser) (browser.Browser, error)
	// Programs are the ones that are used where the settings name none.
	Programs(browsers []browser.Browser) settings.Programs
	// ProgramsFolder is where the file picker for programs opens.
	ProgramsFolder() string
	// Locale is the tag of the language of this system.
	Locale() string
}

// SettingsService is the settings API used by the UI.
type SettingsService struct {
	system  SettingsSystem
	app     *application.App
	window  *application.WebviewWindow
	manager *sessions.Manager
	// remote turns remote access on, on a port, or off.
	remote func(on bool, port int) error
	// notifying is told whether the user wants notifications at all, when the settings are applied.
	notifying func(on bool)
	// translated is told when the settings are applied, to write the tray in the language of the app.
	translated func()
	// systemLocale is asked once, because it can take a program to find out.
	systemLocale string
	// changed is told when the app itself has changed the settings, so that the page gets them.
	changed func()

	// saving keeps two changes from being applied in a different order than they are saved.
	saving sync.Mutex

	mu      sync.Mutex
	current settings.Settings
}

// loadSettings never fails: without a readable file the app opens with the defaults.
func loadSettings(system SettingsSystem) *SettingsService {
	s, err := system.Load()
	if err != nil {
		log.Print(err)
	}
	return &SettingsService{system: system, current: s, systemLocale: system.Locale()}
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
	return SettingsState{
		Settings: current, Dark: s.dark(current.Theme), Locale: locale.Resolve(current.Locale, s.systemLocale),
		Detected: s.system.Programs(browsers), Browsers: browsers, AgentTools: agenttools.All(),
	}
}

// findBrowsers does not take what PATH finds in the folder of a project, where agents write.
func (s *SettingsService) findBrowsers() []browser.Browser {
	return s.system.Browsers(s.projectFolders()...)
}

// projectFolders returns the folders of the projects of this computer.
func (s *SettingsService) projectFolders() (folders []string) {
	// There is none yet while the app starts.
	if s.manager != nil {
		for _, p := range s.manager.Projects() {
			folders = append(folders, p.Path)
		}
	}
	return folders
}

// Save checks and stores the settings, then applies them right away.
func (s *SettingsService) Save(next settings.Settings) (SettingsState, error) {
	s.saving.Lock()
	defer s.saving.Unlock()
	if err := s.system.Check(next, s.get()); err != nil {
		return SettingsState{}, err
	}
	before := s.get()
	changed := next.RemoteAccess != before.RemoteAccess || next.RemoteAccess && next.RemotePort != before.RemotePort
	if changed {
		if err := s.remote(next.RemoteAccess, next.RemotePort); err != nil {
			return SettingsState{}, err
		}
	}
	if err := s.system.Save(next); err != nil {
		// The other way around, it stays off: that is what the user wants now.
		if changed && next.RemoteAccess {
			_ = s.remote(before.RemoteAccess, before.RemotePort)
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
	muted, changed := notices.FollowProjects(next.Notifications.Muted, computer, projects)
	if !changed {
		return
	}
	next.Notifications.Muted = muted
	if err := s.system.Save(next); err != nil {
		log.Printf("cannot save the muted projects: %v", err)
	}
	s.mu.Lock()
	s.current = next
	s.mu.Unlock()
	s.changed()
}

// keepEditor remembers the editor that the user has opened a project of a computer with, of this one if computer is
// empty.
func (s *SettingsService) keepEditor(computer string, id editor.ID) {
	s.saving.Lock()
	defer s.saving.Unlock()
	next := s.get()
	if next.Editors.Last[computer] == id {
		return
	}
	last := maps.Clone(next.Editors.Last)
	if last == nil {
		last = map[string]editor.ID{}
	}
	last[computer] = id
	next.Editors.Last = last
	if err := s.system.Save(next); err != nil {
		log.Printf("cannot save the last editor: %v", err)
	}
	s.mu.Lock()
	s.current = next
	s.mu.Unlock()
	s.changed()
}

// Fonts lists the installed monospace fonts.
func (s *SettingsService) Fonts(ctx context.Context) ([]string, error) { return s.system.Fonts(ctx) }

// Models asks an AI CLI which models the user can choose. This takes a moment.
func (s *SettingsService) Models(ctx context.Context, kind session.Kind) ([]session.Model, error) {
	return s.manager.Models(ctx, kind)
}

// PickProgram opens a file picker. The result is empty if it is cancelled.
func (s *SettingsService) PickProgram(current string) (string, error) {
	dir := filepath.Dir(current)
	if !filepath.IsAbs(current) || !exists(dir) {
		dir = s.system.ProgramsFolder()
	}
	return application.Get().Dialog.OpenFile().
		CanChooseFiles(true).
		CanChooseDirectories(false).
		ShowHiddenFiles(true).
		SetTitle(locale.T(s.lang(), "Choose a program")).
		SetDirectory(dir).
		PromptForSingleSelection()
}

// apply passes the settings on. The caller holds saving.
func (s *SettingsService) apply() SettingsState {
	state := s.Get()
	s.manager.Configure(sessionOptions(state))
	if !state.Settings.AgentTools.On(agenttools.SendMessage) {
		s.manager.CancelMessages()
	}
	s.notifying(state.Settings.Notifications.Enabled)
	s.window.SetBackgroundColour(windowColour(state.Dark))
	if s.translated != nil {
		s.translated()
	}
	return state
}

// langOf returns what lang says, or English without it, as in a service that a test makes without settings.
func langOf(lang func() locale.Lang) locale.Lang {
	if lang == nil {
		return locale.English
	}
	return lang()
}

// lang is the language to show texts in.
func (s *SettingsService) lang() locale.Lang { return locale.Resolve(s.get().Locale, s.systemLocale) }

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

// selectBrowser returns the browser to start, as the settings and this computer are now.
func (s *SettingsService) selectBrowser() (browser.Browser, error) {
	return s.system.SelectBrowser(s.get().Programs.Browser, s.findBrowsers())
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
