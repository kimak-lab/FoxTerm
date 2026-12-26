// Package notices decides what a notification says, and which ones the user wants, see package notify.
package notices

import (
	"runtime"
	"slices"
	"strings"
	"unicode"

	"foxterm/internal/domain/notify"
	"foxterm/internal/domain/session"
	"foxterm/internal/domain/settings"
)

const (
	// DetailLength is the longest detail of a notification, in characters.
	DetailLength = 200
	// NameLength is the longest name of a project or terminal of another computer that is shown, in characters. An app
	// there has no longer ones, but what it sends is not to be trusted.
	NameLength = 32
)

// Silenced returns the kinds of notification that the user has turned off.
func Silenced(n settings.Notifications) map[notify.Kind]bool {
	return map[notify.Kind]bool{
		notify.NeedsPermission: !n.Enabled || !n.Permission,
		notify.AsksQuestion:    !n.Enabled || !n.Question,
		notify.WantsToSend:     !n.Enabled || !n.Send,
		notify.HasFinished:     !n.Enabled || !n.Finished,
		notify.HasFailed:       !n.Enabled || !n.Failed,
	}
}

// Muted returns the IDs of the projects that the user has muted.
func Muted(n settings.Notifications) map[string]bool {
	ids := map[string]bool{}
	for _, p := range n.Muted {
		ids[p.ID] = true
	}
	return ids
}

// Computer is what is known of another computer.
type Computer struct {
	ID, Name string
	// Fresh is false for one that was not reached lately, so that its projects can be old.
	Fresh    bool
	Projects []session.Project
}

// OtherSessions returns the terminals of the other computers, and what the rules have to know of each.
// choices says which of them the user wants to hear of.
func OtherSessions(computers []Computer, choices map[string]settings.OtherSessions) ([]session.Info, map[string]notify.Remote) {
	var sessions []session.Info
	remote := map[string]notify.Remote{}
	for _, c := range computers {
		choice := choices[c.ID]
		for _, p := range c.Projects {
			for _, i := range p.Terminals {
				sessions = append(sessions, i)
				remote[i.ID] = notify.Remote{
					Computer: c.Name, Away: !c.Fresh,
					Off: choice == settings.NoSessions || choice == settings.AgentSessions && i.Origin == nil,
				}
			}
		}
	}
	return sessions, remote
}

// FollowProjects brings the muted projects of one computer, of this one if computer is empty, up to
// date with all projects that it has: each gets its latest name, and one that is gone is forgotten.
// It returns a new list, and reports whether that differs from muted.
func FollowProjects(muted []settings.MutedProject, computer string, projects []session.Project) ([]settings.MutedProject, bool) {
	var out []settings.MutedProject
	changed := false
	for _, m := range muted {
		of, id, ok := strings.Cut(m.ID, ":")
		if !ok {
			of, id = "", m.ID
		}
		if of == computer {
			i := slices.IndexFunc(projects, func(p session.Project) bool { return p.ID == id })
			if i < 0 {
				changed = true
				continue
			}
			changed = changed || m.Name != projects[i].Name
			m.Name = projects[i].Name
		}
		out = append(out, m)
	}
	return out, changed
}

// Detail is what a notification can tell besides the defaults: the command that needs permission, or
// the start of the answer. It is "" for other kinds, and for several sessions.
func Detail(x notify.Notification) string {
	var text string
	switch x.Kind {
	case notify.NeedsPermission:
		// A question can be open too, and that is not a command.
		notQuestion := func(w string) bool { return !strings.HasPrefix(w, "AskUserQuestion") }
		if i := slices.IndexFunc(x.Session.Waiting, notQuestion); i >= 0 {
			text = x.Session.Waiting[i]
		}
	case notify.HasFinished:
		text = x.Session.LastMessage
	}
	return Shorten(strings.TrimSpace(Plain(text)), DetailLength)
}

// Shorten cuts text that is longer than n characters.
func Shorten(text string, n int) string {
	if r := []rune(text); len(r) > n {
		// The cut can leave half of a joined emoji behind.
		return session.DropHidden(string(r[:n])) + "…"
	}
	return text
}

// markup has characters that look like the ones of markup, but mean nothing.
var markup = strings.NewReplacer("<", "‹", ">", "›", "&", "＆")

// Plain makes text show as it is. Names are chosen by the user and can hold anything, and a notification
// service on Linux may read markup. Windows gets the text as XML, which Wails escapes.
func Plain(text string) string {
	text = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, session.DropHidden(text))
	if runtime.GOOS == "linux" {
		text = markup.Replace(text)
	}
	return text
}
