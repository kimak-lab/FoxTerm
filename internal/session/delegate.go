package session

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
)

// Agents on another computer of the user can open sessions here. They only ever get the sessions
// that were opened from their own computer, through Delegated.

// ErrMoved is why nothing is done in the folder that a project had before.
var ErrMoved = errors.New("The project is in another folder now.")

// Origin is the other computer whose agent opened a session.
type Origin struct {
	// Device is the ID of the computer, and Name what the user calls it here.
	Device string `json:"device"`
	Name   string `json:"name"`
	// Moved means that the project got another folder after that. Agents on the computer can then never use
	// the session again, because the user did not allow them the folder that it is in.
	Moved bool `json:"moved,omitempty"`
}

// StartDelegated is StartAgent for an agent on another computer. The settings of this computer choose
// the model, but modes that only the user may choose are not taken from them.
func (m *Manager) StartDelegated(from Origin, o StartOptions) (Info, error) {
	if err := checkAgentStart(o); err != nil {
		return Info{}, err
	}
	o = m.withPreset(o)
	if o.PermissionMode == AutoMode || o.PermissionMode == DefaultMode {
		o.PermissionMode = "" // the strictest one, see createLocked
	}
	return m.start(o, &from)
}

// Delegated is a session that an agent on another computer opened. It stays the same session if it
// gets another name.
type Delegated struct {
	m *Manager
	s *session
	// first is the result of First.
	first bool
}

func (s *session) isFrom(device string) bool {
	return s.spec.Kind.IsAgent() && s.spec.Origin != nil && s.spec.Origin.Device == device
}

// movedLocked reports whether agents lost the session because of the folder of its project.
func (s *session) movedLocked() bool { return s.spec.Origin != nil && s.spec.Origin.Moved }

// Delegated returns the sessions that were opened from a device, also the ones that agents lost.
func (m *Manager) Delegated(device string) []Info {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Info{}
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
	project, name, _ := strings.Cut(address, "/")
	if s := m.find(func(s *session) bool {
		return s.isFrom(device) && !s.movedLocked() && s.project.name == project && s.spec.Name == name
	}); s != nil {
		return &Delegated{m: m, s: s}, nil
	}
	return nil, errNoSession(address)
}

func (d *Delegated) Info() Info { return d.m.info(d.s) }

// WaitFor is what Delegated.Wait waits for.
type WaitFor string

const (
	// ForReady is until a session that was just opened accepts a prompt.
	ForReady WaitFor = "ready"
	// ForAnswer is until the user has answered the question of Ask.
	ForAnswer WaitFor = "answer"
	// ForDone is until the session finishes working, asks something, or needs permission.
	ForDone WaitFor = "done"
)

// Reached reports whether there is nothing left to wait for with a status.
func (w WaitFor) Reached(s Status) bool {
	switch w {
	case ForReady:
		return s != Starting
	case ForAnswer:
		return s != Confirm
	}
	return !slices.Contains([]Status{Working, Starting, Confirm}, s)
}

func (w WaitFor) reachedBy(i Info) bool { return w.Reached(i.Status) }

// Wait returns the latest state once that happens, the session ends, agents lose it, or time runs out.
func (d *Delegated) Wait(ctx context.Context, until WaitFor, timeout time.Duration) Info {
	return d.m.until(ctx, d.s, timeout, func(i Info) bool { return until.reachedBy(i) || i.Origin.Moved })
}

// Screen reads the screen as plain text.
func (d *Delegated) Screen(history int) string { return d.s.text(history) }

// HangUp starts to close the session, and returns right away. Stop has to follow.
func (d *Delegated) HangUp() error {
	d.m.mu.Lock()
	defer d.m.mu.Unlock()
	if d.s.movedLocked() {
		return ErrMoved
	}
	d.s.hangUp()
	return nil
}

// Stop closes the session. Its conversation can still be continued on this computer.
func (d *Delegated) Stop() Info { return d.m.remove(d.s) }
