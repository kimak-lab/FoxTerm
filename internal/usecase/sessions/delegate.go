package sessions

import (
	"context"
	"strings"
	"time"

	"foxterm/internal/domain/session"
)

// Agents on another computer of the user can open sessions here. They only ever get the sessions
// that were opened from their own computer, through Delegated.

// StartDelegated is StartAgent for an agent on another computer. The settings of this computer choose
// the model, but modes that only the user may choose are not taken from them.
func (m *Manager) StartDelegated(from session.Origin, o session.StartOptions) (session.Info, error) {
	if err := m.Locked(); err != nil {
		return session.Info{}, err
	}
	if err := session.CheckAgentStart(o); err != nil {
		return session.Info{}, err
	}
	o = m.withPreset(o)
	if o.PermissionMode == session.AutoMode || o.PermissionMode == session.DefaultMode {
		o.PermissionMode = "" // the strictest one, see createLocked
	}
	return m.start(o, &from)
}

// Delegated is a session that an agent on another computer opened. It stays the same session if it
// gets another name.
type Delegated struct {
	m *Manager
	s *record
	// first is the result of First.
	first bool
}

func (s *record) isFrom(device string) bool {
	return s.spec.Kind.IsAgent() && s.spec.Origin != nil && s.spec.Origin.Device == device
}

// movedLocked reports whether agents lost the session because of the folder of its project.
func (s *record) movedLocked() bool { return s.spec.Origin != nil && s.spec.Origin.Moved }

// Delegated returns the sessions that were opened from a device, also the ones that agents lost.
func (m *Manager) Delegated(device string) []session.Info {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []session.Info{}
	for _, s := range m.sessions {
		if s.isFrom(device) {
			out = append(out, m.infoLocked(s))
		}
	}
	return out
}

// DelegatedAt finds a session of a device by its full name. For any other session, and for one that
// agents lost, the error is the same as for one that does not exist.
func (m *Manager) DelegatedAt(device, address string) (*Delegated, error) {
	if err := m.Locked(); err != nil {
		return nil, err
	}
	project, name, _ := strings.Cut(address, "/")
	if s := m.find(func(s *record) bool {
		return s.isFrom(device) && !s.movedLocked() && s.project.name == project && s.spec.Name == name
	}); s != nil {
		return &Delegated{m: m, s: s}, nil
	}
	return nil, errNoSession(address)
}

func (d *Delegated) Info() session.Info { return d.m.info(d.s) }

func reached(w session.WaitFor) func(session.Info) bool {
	return func(i session.Info) bool { return w.Reached(i.Status) }
}

// Wait returns the latest state once that happens, the session ends, agents lose it, or time runs out.
func (d *Delegated) Wait(ctx context.Context, until session.WaitFor, timeout time.Duration) session.Info {
	return d.m.until(ctx, d.s, timeout, func(i session.Info) bool { return until.Reached(i.Status) || i.Origin.Moved })
}

// Screen reads the screen as plain text.
func (d *Delegated) Screen(history int) string { return d.s.text(history) }

// HangUp starts to close the session, and returns right away. Stop has to follow.
func (d *Delegated) HangUp() error {
	d.m.mu.Lock()
	defer d.m.mu.Unlock()
	if d.s.movedLocked() {
		return session.ErrMoved
	}
	d.s.hangUp()
	return nil
}

// Stop closes the session. Its conversation can still be continued on this computer.
func (d *Delegated) Stop() session.Info { return d.m.remove(d.s) }
