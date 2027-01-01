package ui

import (
	"bytes"
	"encoding/json"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"foxterm/internal/adapter/remote/client"
	"foxterm/internal/domain/notify"
	"foxterm/internal/domain/session"
	"foxterm/internal/usecase/notices"
)

// follow keeps the page, the notifications, and the tray up to date once the app runs.
func (a *App) follow() {
	a.app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		go a.followSessions()
		// On its own, because the lists can change often. At most ten times a second.
		go emitChanges(a, a.peopleChanged, "presence", 100*time.Millisecond, a.people.people)
		// On its own, so that a request for control arrives at once.
		go emitChanges(a, a.controlChanged, "control", 0, a.people.controls)
		go emitChanges(a, a.editorsChanged, "editors", 0, a.parts.Gate.State)
		go emitChanges(a, a.checksChanged, "checks", 100*time.Millisecond, a.parts.Checks.Overview)
		go emitChanges(a, a.botsChanged, "bots", 100*time.Millisecond, a.parts.Bots.Overview)
		go a.followChat()
		go a.followRemoteAccess()
		go a.followOrganizations()
		go emitChanges(a, a.orgComputersChanged, "org-computers", 0, func() []client.OrgState {
			a.screens.keep()
			return a.parts.OrgComputers.List()
		})
		// On its own, so that nothing delays how fast the window shows that an agent uses a browser.
		go func() {
			for range a.parts.Browsers.Changes() {
				a.app.Event.Emit("browser-uses", a.parts.Browsers.Uses())
			}
		}()
		a.parts.Started()
	})
}

// followSessions passes on what happens in the terminals, and tells the user about it.
func (a *App) followSessions() {
	manager, computers := a.parts.Manager, a.parts.Computers
	shown := title
	rules := notify.NewRules(a.notices)
	// everything returns the terminals of this computer and of the others, for notifications.
	everything := func() ([]session.Info, map[string]notify.Remote) {
		if manager.Locked() != nil {
			return nil, nil // the user could not open them
		}
		others, remote := otherSessions(computers.List(), a.prefs.get().Notifications.Computers)
		here := manager.List()
		for _, s := range manager.AgentShells() {
			here = append(here, s.Info)
		}
		here = append(here, a.parts.Bots.Sessions()...)
		return append(here, others...), remote
	}
	// due wakes this loop when an event has been open long enough to tell the user about it.
	due := time.NewTimer(0)
	for {
		select {
		case <-a.changed:
			projects := manager.Projects()
			a.app.Event.Emit("projects", projects)
			a.prefs.keepMuted("", projects)
			// Not here, because closing a browser takes a while.
			go a.parts.Browsers.Enforce()
			go a.parts.Languages.Enforce()
		case <-a.computersChanged:
			list := computers.List()
			a.app.Event.Emit("remote-computers", list)
			a.screens.keep()
		case <-a.looked:
		case <-a.chosen:
		case <-due.C:
		case id := <-a.notices.clicked:
			// How far Show brings the window forward is up to the system.
			sessions, _ := everything()
			a.notices.open(id, sessions, a.Show, func(t target) { a.app.Event.Emit("open-terminal", t) })
		}
		due.Stop()
		sessions, remote := everything()
		if t := windowTitle(a.prefs.lang(), a.parts.Terminals.Waiting()+a.parts.Bots.Waiting()); t != shown {
			a.window.SetTitle(t)
			shown = t
		}
		a.notices.follow(sessions)
		choices := a.prefs.get().Notifications
		state := notify.State{
			Sessions: sessions, Remote: remote, Seen: a.visible.Seen, Off: notices.Silenced(choices), Muted: notices.Muted(choices),
		}
		if next := rules.Update(time.Now(), state); !next.IsZero() {
			due.Reset(time.Until(next))
		}
	}
}

// emitChanges sends an event with what list returns, each time that differs, and waits after each time.
func emitChanges[T any](a *App, changed <-chan struct{}, event string, wait time.Duration, list func() T) {
	var told []byte
	for range changed {
		now := list()
		if body, err := json.Marshal(now); err == nil && !bytes.Equal(body, told) {
			told = body
			a.app.Event.Emit(event, now)
		}
		time.Sleep(wait)
	}
}

// followRemoteAccess tells the page about the computers that use this one, and shows in the tray what they see.
func (a *App) followRemoteAccess() {
	shown := ""
	for range a.remoteChanged {
		a.app.Event.Emit("remote-access")
		if text := screenMenu(a.prefs.lang(), a.parts.Host.Screen()); text != shown {
			shown = text
			a.tray.sharing(text)
		}
	}
}
