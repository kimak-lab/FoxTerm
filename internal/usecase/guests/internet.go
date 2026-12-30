package guests

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"foxterm/internal/domain/access"
	"foxterm/protocol/revocation"
)

// Two things need a device that the owner has approved: connections over the internet, and full access, see
// access.Grants.NeedsApproval.
//
// Over the internet, everybody in an organization can knock, not only those in the same network. So it is off until the owner
// turns it on, and each computer that comes this way for the first time waits for the owner, who compares a code with its
// user. Until then, it learns nothing. A server can only ask for this, never do it.

// Place is an organization as one account knows it.
type Place struct {
	Account string `json:"account"`
	Org     string `json:"org"`
}

// Approval is a device of a member that the owner has compared a code with.
type Approval struct {
	access.Guest
	Device string `json:"device"`
	// Name is the one of the member, and Computer what they called the device, both at that time.
	Name     string    `json:"name"`
	Computer string    `json:"computer"`
	Added    time.Time `json:"added"`
}

type internet struct {
	On []Place `json:"on"`
	// Relayed are the organizations where connections always stay on the relay.
	Relayed []Place `json:"relayed,omitempty"`
	// NotOwn are the organizations whose relay the other computers of the user may not take to this one, see SetOwn. Versions
	// before 0.16 had a list of those that may, which is not read anymore.
	NotOwn   []Place    `json:"notOwn,omitempty"`
	Approved []Approval `json:"approved"`
}

// maxApprovals keeps the file small. Nobody has that many colleagues who watch.
const maxApprovals = 1000

func (s *Store) loadInternet() error {
	if s.cfg.Internet == nil {
		return nil
	}
	if err := read(s.cfg.Internet, &s.internet); err != nil {
		return fmt.Errorf("the list of who may connect over the internet is corrupt: %w", err)
	}
	return nil
}

// changeInternet is like change: only what takes something away counts also if it cannot be written.
func (s *Store) changeInternet(takes bool, fn func(*internet) error) error {
	if s.cfg.Internet == nil {
		return errors.New("Nothing can be shared from this FoxTerm.")
	}
	s.mu.Lock()
	next := internet{On: slices.Clone(s.internet.On), Relayed: slices.Clone(s.internet.Relayed), NotOwn: slices.Clone(s.internet.NotOwn), Approved: slices.Clone(s.internet.Approved)}
	err := fn(&next)
	same := err == nil && slices.Equal(next.On, s.internet.On) && slices.Equal(next.Relayed, s.internet.Relayed) && slices.Equal(next.NotOwn, s.internet.NotOwn) && slices.Equal(next.Approved, s.internet.Approved)
	if err == nil && (!same || s.internetUnsaved) {
		if err = write(s.cfg.Internet, next); err == nil || takes {
			s.internet, s.internetUnsaved = next, err != nil
		}
	}
	s.mu.Unlock()
	if !same && (err == nil || takes) {
		s.cfg.OnChange()
	}
	return err
}

// SetInternet turns connections over the internet on or off for an organization.
func (s *Store) SetInternet(p Place, on bool) error {
	return s.changeInternet(!on, func(next *internet) error {
		next.On = slices.DeleteFunc(next.On, func(o Place) bool { return o == p })
		if !on {
			return nil
		}
		if !slices.ContainsFunc(s.known, func(o organization) bool { return o.is(p.Account, p.Org) }) {
			return errUnknownYet
		}
		next.On = append(next.On, p)
		return nil
	})
}

// Internet reports whether members of an organization may connect over the internet.
func (s *Store) Internet(p Place) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Contains(s.internet.On, p)
}

// SetOwn lets the other computers of the user connect through the relay of an organization, or not. That is on until the user
// turns it off. A computer that is not in the list of devices yet gets into it if the organization says that it belongs to the
// same member. After that, the organization can only take it out again.
func (s *Store) SetOwn(p Place, on bool) error {
	return s.changeInternet(!on, func(next *internet) error {
		next.NotOwn = slices.DeleteFunc(next.NotOwn, func(o Place) bool { return o == p })
		if !on {
			next.NotOwn = append(next.NotOwn, p)
		}
		return nil
	})
}

// Own reports that.
func (s *Store) Own(p Place) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ownLocked(p)
}

func (s *Store) ownLocked(p Place) bool {
	return s.cfg.Internet != nil && !slices.Contains(s.internet.NotOwn, p) && s.goodLocked(p)
}

// Gone reports whether a computer that an organization has said is the user's is not anymore: it or the member was removed, or
// this computer has left the organization. While a new key waits for the user, nobody can say that, and so nothing is gone.
func (s *Store) Gone(v access.Via) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.known, func(o organization) bool { return o.is(v.Account, v.Org) })
	return i < 0 || s.known[i].revokes(Visitor{Guest: v.Guest, Generation: revocation.All, Device: v.Device})
}

func (s *Store) goodLocked(p Place) bool {
	return slices.ContainsFunc(s.known, func(o organization) bool { return o.is(p.Account, p.Org) && !o.Suspended })
}

// SetDirect says whether connections over the internet with members of an organization may leave the relay. Then both computers
// learn the address of the other one. It counts for both directions.
func (s *Store) SetDirect(p Place, on bool) error {
	return s.changeInternet(!on, func(next *internet) error {
		next.Relayed = slices.DeleteFunc(next.Relayed, func(o Place) bool { return o == p })
		if !on {
			next.Relayed = append(next.Relayed, p)
		}
		return nil
	})
}

// Direct reports that.
func (s *Store) Direct(p Place) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !slices.Contains(s.internet.Relayed, p)
}

// OnInternet returns the organizations where that is on and something is shared with somebody, or where the other computers of
// the user may come. For the others, there is no reason to be connected to a relay.
func (s *Store) OnInternet() []Place {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := slices.DeleteFunc(slices.Clone(s.internet.On), func(p Place) bool {
		return !slices.ContainsFunc(s.grants, func(g access.Grant) bool {
			return g.Account == p.Account && g.Org == p.Org && s.countsLocked(g)
		}) && !slices.ContainsFunc(s.screens, func(g access.ScreenGrant) bool {
			return g.Account == p.Account && g.Org == p.Org && s.screenCountsLocked(g)
		})
	})
	for _, o := range s.known {
		if p := (Place{o.Account, o.Org}); s.ownLocked(p) && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return slices.DeleteFunc(out, func(p Place) bool { return !s.goodLocked(p) })
}

// Approve lets a device in over the internet from now on, and lets it use full access if its member has that.
func (s *Store) Approve(v Visitor, name, computer string) error {
	a := Approval{Guest: v.Guest, Device: v.Device, Name: access.CleanName(name), Computer: access.CleanName(computer), Added: s.cfg.Now().UTC().Truncate(time.Second)}
	return s.changeInternet(false, func(next *internet) error {
		next.Approved = slices.DeleteFunc(next.Approved, func(o Approval) bool { return a.same(o) || s.outLocked(o) })
		if len(next.Approved) >= maxApprovals {
			return errors.New("Too many computers are approved. Remove some first.")
		}
		next.Approved = append(next.Approved, a)
		return nil
	})
}

// outLocked reports whether the member or the device of an approval has left for good. Whoever comes back is somebody new.
func (s *Store) outLocked(a Approval) bool {
	return slices.ContainsFunc(s.known, func(o organization) bool {
		return o.is(a.Account, a.Org) && o.revokes(Visitor{Guest: a.Guest, Generation: revocation.All, Device: a.Device})
	})
}

func (a Approval) same(o Approval) bool { return a.Guest == o.Guest && a.Device == o.Device }

// Disapprove takes that back.
func (s *Store) Disapprove(g access.Guest, device string) error {
	return s.changeInternet(true, func(next *internet) error {
		next.Approved = slices.DeleteFunc(next.Approved, Approval{Guest: g, Device: device}.same)
		return nil
	})
}

// Approvals returns the devices of an organization that are approved, by the name of the member.
func (s *Store) Approvals(p Place) []Approval {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Approval{}
	for _, a := range s.internet.Approved {
		if a.Account == p.Account && a.Org == p.Org && !s.outLocked(a) {
			out = append(out, a)
		}
	}
	slices.SortStableFunc(out, func(a, b Approval) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// ErrNoInternet is for somebody who comes over the internet where that is off.
var ErrNoInternet = errors.New("The other computer does not take connections over the internet anymore.")

// MayRelay reports whether a visitor is approved to connect over the internet, or why nobody is.
func (s *Store) MayRelay(v Visitor) (approved bool, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !slices.Contains(s.internet.On, Place{v.Account, v.Org}) {
		return false, ErrNoInternet
	}
	return s.approvedLocked(v), nil
}

func (s *Store) approvedLocked(v Visitor) bool {
	return slices.ContainsFunc(s.internet.Approved, Approval{Guest: v.Guest, Device: v.Device}.same)
}

// forgetInternet is for Forget.
func (s *Store) forgetInternet(gone func(account, org string) bool) error {
	if s.cfg.Internet == nil {
		return nil
	}
	return s.changeInternet(true, func(next *internet) error {
		next.On = slices.DeleteFunc(next.On, func(p Place) bool { return gone(p.Account, p.Org) })
		next.Relayed = slices.DeleteFunc(next.Relayed, func(p Place) bool { return gone(p.Account, p.Org) })
		next.NotOwn = slices.DeleteFunc(next.NotOwn, func(p Place) bool { return gone(p.Account, p.Org) })
		next.Approved = slices.DeleteFunc(next.Approved, func(a Approval) bool { return gone(a.Account, a.Org) })
		return nil
	})
}
