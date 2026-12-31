package control

import (
	"errors"
	"fmt"
	"strings"
	"sync"

	"foxterm/internal/domain/session"
	"foxterm/internal/domain/shown"
	"foxterm/internal/usecase/sessions"
)

// newProjects creates the projects of agents. Whoever creates one has to say which organization it belongs to. The app does
// not choose one by itself: the project could end up among the ones of another customer, and with their wiki.
type newProjects struct {
	m      *sessions.Manager
	window shown.Window // can be nil
	mu     sync.Mutex   // so that two sessions that start in the same new folder share a project
}

// choose returns the full name of an organization, or "" if this FoxTerm has none.
func (n *newProjects) choose(name string) (string, error) {
	var all []shown.Organization
	if n.window != nil {
		var err error
		if all, err = n.window.Organizations(); err != nil {
			return "", err
		}
	}
	switch {
	case len(all) == 0 && name == "":
		return "", nil
	case len(all) == 0:
		return "", errNoOrganizations
	case strings.TrimSpace(name) == "":
		names := make([]string, len(all))
		for i, o := range all {
			names[i] = fmt.Sprintf("%q", o.Name)
		}
		// The MCP server of an earlier version has no argument for it.
		return "", fmt.Errorf("A new project needs an organization, and there is no project for this folder yet. Pass one as organization: %s. "+
			"If there are several and the user has not said which one, ask them. "+
			"If the tool has no such argument, this MCP server is older than the running app: ask the user to reconnect it.", strings.Join(names, ", "))
	}
	o, err := n.window.FindOrganization(name)
	return o.Name, err
}

// create adds a project, and returns the name of its organization too.
func (n *newProjects) create(name, path, organization string) (session.Project, string, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.createLocked(name, path, organization)
}

func (n *newProjects) createLocked(name, path, organization string) (session.Project, string, error) {
	to, err := n.choose(organization)
	if err != nil {
		return session.Project{}, "", err
	}
	p, err := n.m.CreateProject(name, path)
	if err != nil || to == "" {
		return p, "", err
	}
	if err := n.window.PlaceProject(p.ID, to); err != nil {
		return session.Project{}, "", errors.Join(err, n.m.DeleteProject(p.Name))
	}
	return p, to, nil
}

// before makes sure that a terminal in cwd has a project. undo removes the project again if it was created here, for when
// the terminal does not start.
func (n *newProjects) before(cwd, organization string) (undo func(), err error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	undo = func() {}
	p, found, err := n.m.ProjectFor(cwd)
	if err != nil {
		return undo, err
	}
	if !found {
		p, _, err = n.createLocked("", cwd, organization)
		if err != nil {
			return undo, err
		}
		// Not if another terminal has joined it since then.
		return func() { _ = n.m.DeleteProject(p.Name) }, nil
	}
	if organization == "" {
		return undo, nil
	}
	to, err := n.choose(organization)
	if err != nil {
		return undo, err
	}
	if is := n.window.OrganizationOf(p.ID); is != "" && is != to {
		return undo, fmt.Errorf("This folder is in project %q, which belongs to %q and not to %q. Tell the user, and leave out organization to use that project.", p.Name, is, to)
	}
	return undo, nil
}
