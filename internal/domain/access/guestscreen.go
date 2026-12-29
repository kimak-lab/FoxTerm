package access

import (
	"errors"
	"slices"
	"strings"
	"time"
)

// ScreenGrant lets a member of an organization watch what the owner shares of the screen, until the owner stops. With Control,
// they can also open it by themselves at any time, and use its mouse and keyboard. It is apart from Grant, because a screen shows every project and everything else: nobody gets it with a
// project, and no group can have it. The owner always approves the device first, also in the same network.
type ScreenGrant struct {
	Guest
	// Name and Email are what the owner saw, for lists and the log.
	Name    string    `json:"name"`
	Email   string    `json:"email"`
	Control bool      `json:"control,omitempty"`
	Created time.Time `json:"created"`
	// Expires is always set. Without it, the grant is over.
	Expires time.Time `json:"expires"`
}

// MaxScreenDays is short, because somebody who may watch can open the screen whenever they like.
const MaxScreenDays = 7

// Check returns why it cannot be given.
func (g ScreenGrant) Check(now time.Time) error {
	switch {
	case g.Account == "" || g.Org == "" || g.Member == "":
		return errors.New("Choose a person.")
	case !g.Expires.After(now):
		return errors.New("Choose a time in the future.")
	case g.Expires.After(g.Created.AddDate(0, 0, MaxScreenDays)):
		return errors.New("The screen can be shared for 7 days at most.")
	}
	return nil
}

// Under returns what is left of it under a policy, and false if that is nothing.
func (g ScreenGrant) Under(p Policy) (ScreenGrant, bool) {
	if p.MaxRole != "" && p.MaxRole != Full {
		g.Control = false // it is more than typing in the terminals of a project
	}
	if p.MaxDays > 0 {
		if end := g.Created.AddDate(0, 0, p.MaxDays); end.Before(g.Expires) {
			g.Expires = end
		}
	}
	return g, !p.NoScreens
}

// screenWatch and screenControl are the operations of a guest with such a grant. The clipboard is not among them: what the
// owner copies while somebody helps them is not for that person.
var (
	screenWatch   = []string{"projects", "presence", "direct", "screen-open", "screen-close", "screen-ack", "screen-pointer"}
	screenControl = append(slices.Clone(screenWatch), "screen-control", "screen-input")
)

// GuestOperations returns what it allows on an approved device.
func (g ScreenGrant) GuestOperations() []string {
	if g.Control {
		return screenControl
	}
	return screenWatch
}

// Allows reports whether a guest may do something with it. Without the approval, their device can only ask for that.
func (g ScreenGrant) Allows(who Caller, p Policy, op string, now time.Time) bool {
	left, ok := g.Under(p)
	return ok && g.Guest == who.Guest && left.Check(now) == nil && slices.Contains(left.GuestOperations(), op) &&
		(who.Approved || !strings.HasPrefix(op, "screen-"))
}
