package host

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/delegate"
	"foxterm/internal/domain/session"
	"foxterm/internal/usecase/sessions"
)

// What agents on a device can do. They only reach sessions that agents on the same device opened, in
// projects that the owner allows. Everything else looks as if it did not exist.
//
// This is a limit for the agent, not for the device: its user can do everything, and the host cannot
// tell whether the client says the truth about who asks.

const (
	// maxAgentSessions is how many sessions of a device can run at the same time.
	maxAgentSessions = 4
	// maxAgentWait must be less than the time after which the client gives up on an answer.
	maxAgentWait = 20 * time.Second
)

var (
	errAgentNotFound = &api.Error{Code: api.NotFound, Message: "There is no such project or session that agents may use."}
	errAgentBusy     = &api.Error{Code: api.Busy, Message: "Too many requests of agents are running at the same time."}
	errAgentTooMany  = &api.Error{Code: api.TooMany, Message: fmt.Sprintf("%d sessions of this device are already running.", maxAgentSessions)}
	errAgentStart    = errors.New("The session could not be opened. Ask the user to open one in this project on the other computer, to see why.")
)

// refusals replace errors of package session that name tools which agents on a device do not have.
var refusals = map[session.Status]error{
	session.Working:  errors.New("The session is still working. Wait for it first."),
	session.Confirm:  errors.New("The user has not decided yet whether to send the last text. Nothing was changed."),
	session.Question: errors.New("The session is showing a multiple-choice question. Only the user may answer it."),
	session.Ended:    errors.New("The session is not running. Only the user can reopen it."),
	session.Saved:    errors.New("The session is not running. Only the user can reopen it."),
}

func refusal(i session.Info, err error) error {
	if err != nil && refusals[i.Status] != nil {
		return refusals[i.Status]
	}
	return err
}

// byAgent is with for an operation of an agent.
func byAgent[A any](fn func(*conn, A) (any, error)) func(*conn, api.Request) (any, error) {
	run := with(fn)
	return func(c *conn, req api.Request) (any, error) {
		result, err := run(c, req)
		if e := (*api.Error)(nil); errors.As(err, &e) {
			c.logRefused("request "+req.Op, e.Code)
		}
		return result, err
	}
}

// logAgent writes what an agent did to the log. It never has a text.
func (c *conn) logAgent(name string, i session.Info, err error) { c.logAgentAs(name, "ok", i, err) }

// logAgentAs is logAgent with another result than "ok".
func (c *conn) logAgentAs(name, result string, i session.Info, err error) {
	e := c.event(name, result)
	e.Via, e.Project, e.Terminal = "agent", i.Project, i.Name
	if err != nil {
		e.Result = "failed"
	}
	c.server.cfg.Access.Log.Add(e)
}

// agentMay returns why agents on the device may not use a project now, or nil.
func (c *conn) agentMay(projectID string) error {
	if c.ctx.Err() != nil {
		return c.ctx.Err()
	}
	if err := c.server.cfg.Access.Can(c.device, "agent-list"); err != nil {
		return refused(err)
	}
	if !c.server.mayUse(c.device, projectID) {
		return errAgentNotFound
	}
	return nil
}

// agentMayUse is agentMay for a session.
func (c *conn) agentMayUse(d *sessions.Delegated) error {
	i := d.Info()
	if err := c.agentMay(i.ProjectID); err != nil {
		return err
	}
	if i.Origin.Moved {
		return errAgentNotFound
	}
	return nil
}

func (c *conn) agentSession(a api.AgentArgs) (*sessions.Delegated, error) {
	d, err := c.server.cfg.Manager.DelegatedAt(c.device, a.Project+"/"+a.Terminal)
	if err != nil {
		return nil, errAgentNotFound
	}
	return d, c.agentMayUse(d)
}

func agentSession(i session.Info) delegate.Session {
	return delegate.Session{Project: i.Project, Name: i.Name, Kind: i.Kind, Status: i.Status, Declined: i.Declined, Unsent: i.Unsent}
}

func (c *conn) agentList(struct{}) (any, error) {
	out := api.AgentProjects{Projects: []delegate.Project{}}
	for _, p := range c.server.cfg.Manager.Projects() {
		if !c.server.cfg.Access.MayUse(c.device, p.ID, p.Path) {
			continue
		}
		allowed := delegate.Project{Name: p.Name, Sessions: []delegate.Session{}}
		for _, i := range p.Terminals {
			if i.Kind.IsAgent() && i.Origin != nil && i.Origin.Device == c.device && !i.Origin.Moved {
				allowed.Sessions = append(allowed.Sessions, agentSession(i))
			}
		}
		out.Projects = append(out.Projects, allowed)
	}
	return out, nil
}

func (c *conn) agentStart(a delegate.Start) (any, error) {
	s := c.server
	s.agents.RLock()
	defer s.agents.RUnlock()
	list := s.cfg.Manager.Projects()
	n := slices.IndexFunc(list, func(p session.Project) bool { return p.Name == a.Project })
	if n < 0 {
		return nil, errAgentNotFound
	}
	// The folder must be the one that was checked, whatever happens to the project meanwhile.
	p := list[n]
	if err := c.agentMay(p.ID); err != nil {
		return nil, err
	}
	if !s.cfg.Access.MayUse(c.device, p.ID, p.Path) {
		return nil, errAgentNotFound
	}
	if a.Name == "" {
		return nil, errors.New("Choose a name for the session.")
	}
	s.starting.Lock()
	defer s.starting.Unlock()
	running := 0 // also in folders that a project had before: they still take the resources of this computer
	for _, i := range s.cfg.Manager.Delegated(c.device) {
		if i.Status != session.Ended && i.Status != session.Saved {
			running++
		}
	}
	if running >= maxAgentSessions {
		return nil, errAgentTooMany
	}
	d, ok := s.cfg.Access.Device(c.device)
	if !ok {
		return nil, refused(access.ErrUnknownDevice)
	}
	i, err := s.cfg.Manager.StartDelegated(session.Origin{Device: d.ID, Name: d.Name}, session.StartOptions{
		ProjectID: p.ID, Cwd: p.Path, Kind: a.Kind, Name: a.Name, Model: a.Model, PermissionMode: a.PermissionMode,
	})
	if err != nil {
		c.logAgent("agent-start", session.Info{Project: p.Name}, err)
		if errors.Is(err, session.ErrMoved) {
			return nil, errAgentNotFound
		}
		if hasPath(err) {
			return nil, errAgentStart // it has the path of the project or of the CLI
		}
		return nil, err
	}
	c.logAgent("agent-start", i, nil)
	return agentSession(i), nil
}

// hasPath reports whether an error can have a path, which agents must not see. On Windows, a path in the
// settings can have either separator.
func hasPath(err error) bool { return strings.ContainsAny(err.Error(), `/\`) }

func (c *conn) agentDraft(a api.AgentDraftArgs) (any, error) {
	c.server.agents.RLock()
	defer c.server.agents.RUnlock()
	d, err := c.agentSession(a.AgentArgs)
	if err != nil {
		return nil, err
	}
	text, err := d.Write(a.Text, a.Replace)
	lost := c.agentKeeps(d)
	i := d.Info()
	if d.First() {
		c.logAgent("agent-draft", i, errors.Join(err, lost))
	}
	if lost != nil {
		return nil, lost
	}
	if err != nil {
		return nil, refusal(i, err)
	}
	return delegate.Draft{Session: agentSession(i), Text: text}, nil
}

// agentSubmit asks the user, or sends the draft right away if the user has chosen that. It then holds the
// lock until everything is typed, so that nothing is sent anymore once the user has taken that back.
func (c *conn) agentSubmit(a api.AgentArgs) (any, error) {
	c.server.agents.RLock()
	defer c.server.agents.RUnlock()
	d, err := c.agentSession(a)
	if err != nil {
		return nil, err
	}
	var i session.Info
	asked, result := true, "ok"
	if c.server.cfg.Access.SkipsConfirm(c.device) && !c.server.cfg.Manager.MustConfirm(d.Info().ProjectID) {
		i, asked, err = d.Send()
	} else {
		i, err = d.Ask()
	}
	failed := err
	if !asked && err == nil {
		result = unconfirmed
		if i.Unsent != "" {
			failed = errors.New(string(i.Unsent))
		}
	}
	lost := c.agentKeeps(d)
	if err != nil || lost != nil {
		i = d.Info()
	}
	c.logAgentAs("agent-submit", result, i, errors.Join(failed, lost))
	if lost != nil {
		return nil, lost
	}
	if err != nil {
		return nil, refusal(i, err)
	}
	return agentSession(i), nil
}

// agentKeeps discards the draft again if the project got another folder after it was checked. The lock
// only keeps the choice of the owner the same.
func (c *conn) agentKeeps(d *sessions.Delegated) error {
	err := c.agentMayUse(d)
	if err != nil {
		id := d.Info().ID
		c.server.cfg.Manager.Withdraw(func(o session.Info) bool { return o.ID == id })
	}
	return err
}

func (c *conn) agentWait(a api.AgentWaitArgs) (any, error) {
	if !slices.Contains([]session.WaitFor{session.ForReady, session.ForAnswer, session.ForDone}, a.Until) {
		return nil, fmt.Errorf("Unknown state to wait for: %s", access.CleanName(string(a.Until)))
	}
	timeout := time.Duration(a.Seconds) * time.Second
	if a.Seconds < 1 || timeout > maxAgentWait {
		return nil, fmt.Errorf("Wait for 1 to %d seconds.", int(maxAgentWait/time.Second))
	}
	d, err := c.agentSession(a.AgentArgs)
	if err != nil {
		return nil, err
	}
	for deadline := time.Now().Add(timeout); ; {
		// Taken before the check, so that no change is missed.
		revoked := c.server.revocation()
		if err := c.agentMayUse(d); err != nil {
			return nil, err
		}
		ctx, cancel := context.WithCancel(c.ctx)
		go func() {
			select {
			case <-revoked:
				cancel()
			case <-ctx.Done():
			}
		}()
		i := d.Wait(ctx, a.Until, time.Until(deadline))
		changed := ctx.Err() != nil
		cancel()
		if !changed {
			return c.agentView(d, i, 0)
		}
	}
}

func (c *conn) agentRead(a api.AgentReadArgs) (any, error) {
	if a.History < 0 || a.History > delegate.MaxHistory {
		return nil, fmt.Errorf("Ask for 0 to %d lines above the screen.", delegate.MaxHistory)
	}
	d, err := c.agentSession(a.AgentArgs)
	if err != nil {
		return nil, err
	}
	return c.agentView(d, d.Info(), a.History)
}

func (c *conn) agentView(d *sessions.Delegated, i session.Info, history int) (any, error) {
	v := delegate.View{Session: agentSession(i), Waiting: i.Waiting, Error: i.Error, Draft: d.Draft()}
	var cut [2]bool
	v.LastMessage, cut[0] = delegate.End(i.LastMessage, delegate.MaxText)
	v.Screen, cut[1] = delegate.End(d.Screen(history), delegate.MaxText)
	v.Cut = cut[0] || cut[1]
	// Again, now that everything is read: the owner may have taken the access away meanwhile.
	if err := c.agentMayUse(d); err != nil {
		return nil, err
	}
	c.mu.Lock()
	logged := c.read[i.ID]
	c.read[i.ID] = true
	c.mu.Unlock()
	if !logged {
		c.logAgent("agent-read", i, nil)
	}
	return v, nil
}

// agentHangUp only holds the lock until the session begins to stop, because the end can take seconds.
func (c *conn) agentHangUp(a api.AgentArgs) (*sessions.Delegated, error) {
	c.server.agents.RLock()
	defer c.server.agents.RUnlock()
	d, err := c.agentSession(a)
	if err == nil && d.HangUp() != nil {
		err = errAgentNotFound
	}
	return d, err
}

func (c *conn) agentStop(a api.AgentArgs) (any, error) {
	d, err := c.agentHangUp(a)
	if err != nil {
		return nil, err
	}
	c.logAgent("agent-stop", d.Stop(), nil)
	return struct{}{}, nil
}
