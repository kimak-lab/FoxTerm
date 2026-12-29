package ui

import (
	"maps"
	"strings"
	"sync"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/client"
	"foxterm/internal/adapter/remote/host"
)

// presence tells the computers that this one is connected with where its user is, from what the page and
// the window say, and has what they say about others. It is only for the app window: agents have no way
// to it.
type presence struct {
	host      *host.Switch
	computers *client.Computers
	others    *client.OrgComputers // of other members of organizations

	mu                sync.Mutex
	project, terminal string
	scroll            int
	hidden, closed    bool // the zero value is a window that is on screen
	followOn, follow  string
}

// at records where the page says the user is, and how far that terminal is scrolled up.
func (p *presence) at(project, terminal string, scroll int, hidden bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.project, p.terminal, p.scroll, p.hidden = project, terminal, scroll, hidden
	p.tellLocked()
}

// following records whose view the page says it follows: a person of a computer, "" for this one, or nobody if
// person is "".
func (p *presence) following(computer, person string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.followOn, p.follow = computer, person
	p.computers.SetFollow(computer, person)
	p.tellLocked()
}

// windowOpen records whether the window is on screen, also without the focus.
func (p *presence) windowOpen(open bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed != open {
		return
	}
	p.closed = !open
	p.tellLocked()
}

func (p *presence) tellLocked() {
	project, terminal, scroll := p.project, p.terminal, p.scroll
	if p.closed || p.hidden {
		project, terminal, scroll = "", "", 0
	}
	here := host.Window{Open: !p.closed, Hidden: p.hidden}
	if !strings.Contains(project, ":") {
		here.Project, here.Terminal, here.Scroll = project, terminal, scroll
	}
	if p.followOn == "" {
		here.Follow = p.follow
	}
	p.host.SetWindow(here)
	p.computers.SetPresence(project, terminal, scroll, p.hidden)
	p.others.SetPresence(project, terminal, p.hidden)
}

// controls returns who has control of terminals, by computer, as far as it concerns the user.
func (p *presence) controls() map[string][]api.Control {
	out := p.computers.Controls()
	maps.Copy(out, p.others.Controls())
	if here := p.host.Controls(); len(here) > 0 {
		out[""] = here
	}
	return out
}

// people returns who is where, by computer. This one is "".
func (p *presence) people() map[string][]api.Someone {
	out := p.computers.People()
	maps.Copy(out, p.others.People())
	if here := p.host.People(); len(here) > 0 {
		out[""] = here
	}
	return out
}
