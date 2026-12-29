package orgs

import (
	"context"
	"errors"
	"sync/atomic"
	"time"
)

const (
	// openFor is how long FoxTerm stays open after a server has last said that the user is a member.
	openFor = 7 * 24 * time.Hour
	// warnAfter is how long a server may be silent before the user is told. A short interruption is nothing to worry about.
	warnAfter = 10 * time.Minute
	// seenEvery is how often it is written down when the servers have answered.
	seenEvery = time.Hour
	// lookEvery is for what happens without any news, which is that time runs out.
	lookEvery = 30 * time.Second
)

// ErrLocked is what everybody gets who wants something from a locked FoxTerm, agents too. They cannot unlock it.
var ErrLocked = errors.New("FoxTerm is locked, because the user is not in an organization now. Ask them to open the FoxTerm window and to follow what it says there. Nobody else can do that.")

// Reason is why FoxTerm is locked.
type Reason string

const (
	NoAccount Reason = "no-account" // the user has not signed in to any server
	SignedOut Reason = "signed-out" // the servers do not know this computer anymore
	NoMember  Reason = "no-member"  // the user is in no organization
	Offline   Reason = "offline"    // no server has answered for too long
	Refused   Reason = "refused"    // organizations do not work here, see Problem
)

// Lock says whether FoxTerm can be used, which needs an organization. It is a rule for how FoxTerm is used, and does not
// protect the terminals from the user, who has the files and the clock of this computer.
type Lock struct {
	Locked  bool   `json:"locked"`
	Reason  Reason `json:"reason"`
	Problem string `json:"problem"`
	// Until is when FoxTerm locks itself, if no server answers before. It is only set while none does.
	Until *time.Time `json:"until"`
}

func (l Lock) equal(o Lock) bool {
	return l.Locked == o.Locked && l.Reason == o.Reason && l.Problem == o.Problem && (l.Until == nil) == (o.Until == nil) && (l.Until == nil || l.Until.Equal(*o.Until))
}

// seen is when the server has last said that the user is in this organization.
func (m *membership) seen() time.Time {
	if m.Seen.IsZero() {
		return m.Got // it was saved by a version that did not know Seen
	}
	return m.Seen
}

// Lock says whether FoxTerm can be used now. One organization is enough. Everything else asks this, through a Door.
func (s *Service) Lock() Lock {
	if err := s.cfg.Refuse(); err != nil {
		return Lock{Locked: true, Reason: Refused, Problem: err.Error()}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadLocked(); err != nil {
		return Lock{Locked: true, Reason: Refused, Problem: err.Error()}
	}
	return s.lockLocked()
}

func (s *Service) lockLocked() Lock {
	s.loadMembershipsLocked()
	reason, now := NoAccount, s.cfg.Now()
	var last time.Time
	silent := true
	for _, a := range s.accounts {
		if a.SignedOut {
			if reason == NoAccount {
				reason = SignedOut
			}
			continue
		}
		if reason != Offline {
			reason = NoMember
		}
		for _, m := range s.memberships {
			if m.Account != a.ID || m.Org.Member == "" {
				continue
			}
			reason = Offline
			if m.seen().After(last) {
				last = m.seen()
			}
			silent = silent && s.silent[a.ID]
		}
	}
	until := last.Add(openFor)
	if reason != Offline || !now.Before(until) {
		return Lock{Locked: true, Reason: reason}
	}
	if silent && now.Sub(last) >= warnAfter {
		return Lock{Until: &until}
	}
	return Lock{}
}

// answered records that a server has said which organizations the user is in, or that it has not answered.
func (s *Service) answered(account string, organizations map[string]string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	before := s.lockLocked()
	if s.silent == nil {
		s.silent = map[string]bool{}
	}
	s.silent[account] = err != nil
	if err == nil {
		now, write := s.cfg.Now(), false
		for _, m := range s.memberships {
			if _, in := organizations[m.Org.ID]; in && m.Account == account {
				age := now.Sub(m.kept)
				write = write || age >= seenEvery || age < 0
				m.Seen = now
			}
		}
		if write {
			s.keepMembershipsLocked()
		}
	}
	if !before.equal(s.lockLocked()) {
		s.cfg.OnChange()
	}
}

// Door keeps what Lock has said last, so that everybody can ask at any time, also with locks of their own held.
type Door struct {
	look  func() Lock
	last  atomic.Pointer[Lock]
	again chan struct{}
}

// NewDoor looks right away, so that nothing is open by mistake at the start.
func NewDoor(look func() Lock) *Door {
	d := &Door{look: look, again: make(chan struct{}, 1)}
	now := look()
	d.last.Store(&now)
	return d
}

func (d *Door) Now() Lock { return *d.last.Load() }

// Refused returns an error while FoxTerm is locked.
func (d *Door) Refused() error {
	if d.Now().Locked {
		return ErrLocked
	}
	return nil
}

// Changed lets Run look again. It returns at once.
func (d *Door) Changed() {
	select {
	case d.again <- struct{}{}:
	default:
	}
}

// Run calls apply with what is the case now, and then each time that it is different, until ctx ends. By then, Refused says
// the same already.
func (d *Door) Run(ctx context.Context, apply func(Lock)) {
	tick := time.NewTicker(lookEvery)
	defer tick.Stop()
	if ctx.Err() != nil {
		return
	}
	apply(d.Now())
	for {
		if next := d.look(); !next.equal(d.Now()) {
			d.last.Store(&next)
			apply(next)
		}
		select {
		case <-d.again:
		case <-tick.C:
		case <-ctx.Done():
			return
		}
	}
}
