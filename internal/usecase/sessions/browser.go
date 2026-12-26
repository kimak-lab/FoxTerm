package sessions

import (
	"cmp"
	"crypto/rand"
	"slices"

	"foxterm/internal/domain/session"
)

// preparedBrowser is the answer of Config.Browser for a terminal that is about to be opened.
type preparedBrowser struct {
	// info is what was asked about.
	info session.Info
	// server is nil once a terminal has taken it, or if the terminal gets none.
	server *session.MCPServer
	// problem says why a terminal that is allowed a browser gets none.
	problem string
}

// fits reports whether the answer is for the terminal that is being opened. The project can have got
// another folder, or be gone, since it was asked about.
func (b *preparedBrowser) fits(p *project, t spec) bool {
	return b != nil && t.Origin == nil && b.info.ProjectID == p.id && b.info.Kind == t.Kind && b.info.Cwd == t.Cwd
}

// discard closes a server that no terminal has taken.
func (b *preparedBrowser) discard() {
	if b != nil && b.server != nil && b.server.Close != nil {
		b.server.Close()
	}
}

// askBrowser asks Config.Browser about a terminal. Manager.mu must not be held, because the one that
// is asked takes it. Sessions that agents on other computers opened never get a browser.
func (m *Manager) askBrowser(i session.Info) *preparedBrowser {
	if m.cfg.Browser == nil || i.Origin != nil || !i.Kind.IsAgent() {
		return nil
	}
	// The ID of the terminal that is about to be opened.
	i.ID = rand.Text()
	server, err := m.cfg.Browser(i)
	b := &preparedBrowser{info: i, server: server}
	if err != nil {
		b.problem = err.Error()
	}
	return b
}

// browserForStart is askBrowser for a new terminal. One that opens its project too gets none, because
// nobody can have allowed that project yet, also if all projects are allowed: the next time it opens,
// it does.
func (m *Manager) browserForStart(o session.StartOptions) *preparedBrowser {
	if m.cfg.Browser == nil {
		return nil
	}
	m.mu.Lock()
	i, ok := m.previewLocked(o)
	m.mu.Unlock()
	if !ok {
		return nil
	}
	return m.askBrowser(i)
}

// previewLocked is what createLocked is going to open in a project that exists.
func (m *Manager) previewLocked(o session.StartOptions) (session.Info, bool) {
	var p *project
	if o.ProjectID != "" {
		if i := slices.IndexFunc(m.projects, func(p *project) bool { return p.id == o.ProjectID }); i >= 0 {
			p = m.projects[i]
		}
	} else {
		p, _ = m.projectForLocked(o.Cwd) // createLocked reports the error
	}
	if p == nil {
		return session.Info{}, false
	}
	o.Kind = cmp.Or(o.Kind, session.Claude)
	if o.Name == "" {
		o.Name = session.FreeName(string(o.Kind), func(name string) bool { return m.terminalLocked(p, name) != nil })
	} else if m.terminalLocked(p, o.Name) != nil {
		return session.Info{}, false
	}
	return session.Info{ProjectID: p.id, Project: p.name, Kind: o.Kind, Name: o.Name, Cwd: cmp.Or(o.Cwd, p.path)}, true
}
