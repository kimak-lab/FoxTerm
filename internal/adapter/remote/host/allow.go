package host

import (
	"errors"
	"fmt"
	"sync"

	"foxterm/internal/domain/access"
	"foxterm/internal/domain/session"
	"foxterm/internal/usecase/sessions"
)

// AgentAccess is what the settings page shows about the agents on a device.
type AgentAccess struct {
	Mode access.AgentMode `json:"mode"`
	// SkipConfirm means that their prompts are sent without asking the user.
	SkipConfirm bool `json:"skipConfirm"`
	// Projects are all projects of this computer.
	Projects []AgentProject `json:"projects"`
}

type AgentProject struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Path string `json:"path"`
	// Allowed means that agents may use it now.
	Allowed bool `json:"allowed"`
	// Changed means that the owner has chosen it while it was in another folder. Agents may not use it
	// until the owner chooses it again.
	Changed bool `json:"changed"`
	// Sessions is how many of its sessions were opened by agents on the device, without the ones that they
	// lost because the project got another folder.
	Sessions int `json:"sessions"`
}

func agentAccess(m *sessions.Manager, d access.Device) AgentAccess {
	out := AgentAccess{Mode: d.Agents.Mode, Projects: []AgentProject{}}
	if out.Mode != access.AgentsChosen && out.Mode != access.AgentsAll {
		out.Mode = access.AgentsOff
	}
	out.SkipConfirm = d.Agents.SkipConfirm && out.Mode != access.AgentsOff
	for _, p := range m.Projects() {
		a := AgentProject{ID: p.ID, Name: p.Name, Path: p.Path, Allowed: d.Agents.Allows(p.ID, p.Path)}
		if out.Mode == access.AgentsChosen && !a.Allowed {
			for _, chosen := range d.Agents.Projects {
				a.Changed = a.Changed || chosen.ID == p.ID
			}
		}
		for _, t := range p.Terminals {
			if t.Origin != nil && t.Origin.Device == d.ID && !t.Origin.Moved {
				a.Sessions++
			}
		}
		out.Projects = append(out.Projects, a)
	}
	return out
}

// unconfirmed is in the log for prompts that the user is not asked about.
const unconfirmed = "without confirmation"

// SetAgents changes what agents on a device may use, and whether the user is asked about their prompts.
// Only the app window may call this. The paths in a are the ones that the owner saw: a project that is
// somewhere else by now has to be chosen again.
//
// A prompt that the user was already asked about still waits for the answer.
//
// Sessions that agents lose access to go on, unless closeSessions is set. What they have not sent yet
// is discarded.
func (s *Server) SetAgents(id string, a access.Agents, closeSessions bool) error {
	if a.Mode == access.AgentsChosen {
		paths := map[string]session.Project{}
		for _, p := range s.cfg.Manager.Projects() {
			paths[p.ID] = p
		}
		for _, chosen := range a.Projects {
			switch p, ok := paths[chosen.ID]; {
			case !ok:
				return errors.New("One of the projects no longer exists. Check the list again.")
			case p.Path != chosen.Path:
				return fmt.Errorf("The folder of project %q has changed. Check the list again.", p.Name)
			}
		}
	}
	if err := s.revoke(func() error { return s.cfg.Access.SetAgents(id, a) }); err != nil {
		return err
	}
	d, _ := s.cfg.Access.Device(id)
	e := access.Event{Event: "agents-allowed", Result: string(a.Mode), Person: string(d.Role), Device: d.Name, DeviceID: id}
	if a.Mode == access.AgentsChosen {
		e.Result = fmt.Sprintf("chosen: %d", len(a.Projects))
	}
	if s.cfg.Access.SkipsConfirm(id) {
		e.Result += ", " + unconfirmed
	}
	s.cfg.Access.Log.Add(e)
	if closeSessions {
		var closing sync.WaitGroup
		for _, i := range s.cfg.Manager.Delegated(id) {
			if !i.Origin.Moved && !s.mayUse(id, i.ProjectID) {
				closing.Go(func() { _ = s.cfg.Manager.Remove(i.ID) }) // it can only be closed already
			}
		}
		closing.Wait()
	}
	s.cfg.OnChange()
	return nil
}

// mayUse reports whether agents on a device may use a project in the folder where it is now.
func (s *Server) mayUse(device, projectID string) bool {
	for _, p := range s.cfg.Manager.Projects() {
		if p.ID == projectID {
			return s.cfg.Access.MayUse(device, p.ID, p.Path)
		}
	}
	return false
}

// revoke runs change, which can take rights from agents, and discards what agents without access have
// not sent yet. Nothing is done for an agent meanwhile.
func (s *Server) revoke(change func() error) error {
	s.agents.Lock()
	defer s.agents.Unlock()
	err := change()
	// Also after an error, because a part of it may be done.
	paths := map[string]string{}
	for _, p := range s.cfg.Manager.Projects() {
		paths[p.ID] = p.Path
	}
	s.cfg.Manager.Withdraw(func(i session.Info) bool {
		return !s.cfg.Access.MayUse(i.Origin.Device, i.ProjectID, paths[i.ProjectID])
	})
	s.mu.Lock()
	close(s.revoked)
	s.revoked = make(chan struct{})
	s.mu.Unlock()
	return err
}

// revocation returns a channel that is closed the next time that agents may lose access.
func (s *Server) revocation() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.revoked
}

// Answered writes to the log what the user answered an agent, in whichever window.
func (s *Server) Answered(i session.Info, ok bool) {
	e := access.Event{Event: "agent-confirm", Result: "ok", Project: i.Project, Terminal: i.Name}
	if !ok {
		e.Result = "declined"
	}
	if d, found := s.cfg.Access.Device(i.Origin.Device); found {
		e.Device, e.DeviceID, e.Person = d.Name, d.ID, string(d.Role)
	}
	s.cfg.Access.Log.Add(e)
}
