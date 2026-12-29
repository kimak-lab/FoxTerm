package guests

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"foxterm/internal/domain/access"
)

func (s *Store) loadScreens() error {
	if s.cfg.Screens == nil {
		return nil
	}
	if err := read(s.cfg.Screens, &s.screens); err != nil {
		return fmt.Errorf("the list of who may see the screen is corrupt: %w", err)
	}
	// Who may only watch does that while the user shares, and a FoxTerm that has just started shares nothing.
	s.screens = slices.DeleteFunc(s.screens, func(g access.ScreenGrant) bool { return !g.Control })
	return nil
}

// changeScreens is like change: only what takes something away counts also if it cannot be written.
func (s *Store) changeScreens(takes bool, fn func([]access.ScreenGrant) ([]access.ScreenGrant, error)) error {
	if s.cfg.Screens == nil {
		if takes {
			return nil
		}
		return errors.New("The screen cannot be shared from this FoxTerm.")
	}
	s.mu.Lock()
	next, err := fn(slices.Clone(s.screens))
	same := err == nil && slices.Equal(next, s.screens)
	if err == nil && (!same || s.screensUnsaved) {
		if next == nil {
			next = []access.ScreenGrant{}
		}
		if err = write(s.cfg.Screens, next); err == nil || takes {
			s.screens, s.screensUnsaved = next, err != nil
		}
	}
	s.mu.Unlock()
	if !same && (err == nil || takes) {
		s.cfg.OnChange()
	}
	return err
}

// GiveScreen lets a member watch what the user shares of the screen until they stop, or also open it at any time and use the
// mouse and keyboard. That needs their name, typed by the owner:
// it is as much as sitting at this computer.
func (s *Store) GiveScreen(g access.ScreenGrant, typed string) error {
	if g.Control && !sameName(typed, g.Name) {
		return errTypeScreenName
	}
	now := s.cfg.Now().UTC().Truncate(time.Second)
	g.Name, g.Email, g.Created, g.Expires = access.CleanName(g.Name), access.CleanName(g.Email), now, g.Expires.UTC().Truncate(time.Second)
	if err := g.Check(now); err != nil {
		return err
	}
	return s.changeScreens(false, func(list []access.ScreenGrant) ([]access.ScreenGrant, error) {
		if !slices.ContainsFunc(s.known, func(o organization) bool { return o.is(g.Account, g.Org) }) {
			return nil, errUnknownYet
		}
		left, ok := g.Under(s.policyLocked(g.Account, g.Org))
		if !ok || left.Control != g.Control {
			return nil, errPolicy
		}
		list = slices.DeleteFunc(list, func(o access.ScreenGrant) bool { return o.Guest == g.Guest || !o.Expires.After(now) })
		return append(list, left), nil
	})
}

var errTypeScreenName = errors.New("Type the name of the person to let them use the mouse and keyboard.")

// TakeScreen ends the grants for the screen that match.
func (s *Store) TakeScreen(match func(access.ScreenGrant) bool) error {
	return s.changeScreens(true, func(list []access.ScreenGrant) ([]access.ScreenGrant, error) {
		return slices.DeleteFunc(list, match), nil
	})
}

// ScreenShare is a grant for the screen as the owner sees it.
type ScreenShare struct {
	access.ScreenGrant
	// Over means that its time has ended, or that the policy of the organization does not allow it anymore.
	Over bool `json:"over"`
	// Now and Until are what is left of Control and Expires under that policy.
	Now   bool      `json:"now"`
	Until time.Time `json:"until"`
}

func (s *Store) ScreenShares() []ScreenShare {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []ScreenShare{}
	for _, g := range s.screens {
		left, ok := g.Under(s.policyLocked(g.Account, g.Org))
		out = append(out, ScreenShare{ScreenGrant: g, Over: !ok || !left.Expires.After(s.cfg.Now()), Now: left.Control, Until: left.Expires})
	}
	return out
}

// screenCountsLocked reports whether a grant still gives something.
func (s *Store) screenCountsLocked(g access.ScreenGrant) bool {
	left, ok := g.Under(s.policyLocked(g.Account, g.Org))
	return ok && left.Check(s.cfg.Now()) == nil
}

func (s *Store) screenAllowsLocked(who access.Caller, op string) bool {
	return slices.ContainsFunc(s.screens, func(g access.ScreenGrant) bool {
		return g.Allows(who, s.policyLocked(who.Account, who.Org), op, s.cfg.Now())
	})
}

// ScreenOf returns whether a visitor may watch the screen now, and use its mouse and keyboard.
func (s *Store) ScreenOf(v Visitor) (watch, control bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lookLocked(v) != nil {
		return false, false
	}
	who := s.callerLocked(v)
	return s.screenAllowsLocked(who, "screen-open"), s.screenAllowsLocked(who, "screen-control")
}

// Awaits returns what the approval of a device would give, besides connections over the internet: full access in some project,
// the screen, and its mouse and keyboard.
func (s *Store) Awaits(v Visitor) (full, screen, control bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	who := s.callerLocked(v)
	full = s.grants.NeedsApproval(who, s.policyLocked(v.Account, v.Org), s.cfg.Now())
	who.Approved = true
	return full, s.screenAllowsLocked(who, "screen-open"), s.screenAllowsLocked(who, "screen-control")
}
