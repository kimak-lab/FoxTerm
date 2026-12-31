package access

import (
	"errors"
	"slices"
	"time"
)

// The roles of members of an organization, each with all that the one before it may do.
const (
	// Viewer may see the terminals of a project, and nothing else.
	Viewer Role = "viewer"
	// Proposer may also write in the shared drafts, and ask the owner to send them. Nothing that they write runs by itself.
	Proposer Role = "proposer"
	// Full may type in the terminals, and open and close them. That is as much as an account on the computer: whoever types
	// in a shell can do everything that the owner can. So it is only for a person, on a device that the owner has approved.
	Full Role = "full"
)

// guestRoles are in order, from the lowest.
var guestRoles = []Role{Viewer, Proposer, Full}

// guestRights lists the operations of guests. It is apart from rights: those are for the owner, and most of them do not look
// at the project. So a device in the list of the owner's cannot have the role of a guest, and an operation that is added
// there is not open to guests.
var guestRights = func() map[Role][]string {
	viewer := []string{"projects", "watch", "unwatch", "presence", "direct"}
	proposer := append(slices.Clone(viewer), "draft-open", "draft-push", "draft-close", "draft-ask")
	full := append(slices.Clone(proposer), "draft-send", "input", "resize", "take-control", "control-ask", "control-answer", "confirm", "start", "open", "remove")
	return map[Role][]string{Viewer: viewer, Proposer: proposer, Full: full}
}()

// GuestOperations returns what a role may do as a guest.
func (r Role) GuestOperations() []string { return guestRights[r] }

// Guest is who a certificate of an organization belongs to. That alone gives no rights.
type Guest struct {
	// Account is the sign-in of this computer that knows the organization. Another server could use the same IDs.
	Account string `json:"account"`
	Org     string `json:"org"`
	// Member is a new one each time that a person joins.
	Member string `json:"member"`
}

// Caller is a guest who is here, and what the owner decides about them depends on.
type Caller struct {
	Guest
	// Groups are the ones of the organization that the certificate says the guest is in.
	Groups []string
	// Approved means that the owner has compared a code with the user of this very device.
	Approved bool
}

// Grant lets a guest, or everybody in a group, use one project. Only the owner makes one, in the app window. Nothing that a server sends does.
type Grant struct {
	Guest
	// Group is one of the organization, instead of Member.
	Group string `json:"group,omitempty"`
	// Name and Email are what the owner saw, for lists and the log.
	Name  string `json:"name"`
	Email string `json:"email"`
	Role  Role   `json:"role"`
	// Project is only shared in the folder that the owner saw: an agent on this computer can move it to another.
	Project string    `json:"project"`
	Path    string    `json:"path"`
	Created time.Time `json:"created"`
	// Expires is always set. Without it, the grant is over.
	Expires time.Time `json:"expires"`
}

// Same reports whether two grants are for the same guest or group, and the same project. Only one of them can be in a list.
func (g Grant) Same(o Grant) bool {
	return g.Guest == o.Guest && g.Group == o.Group && g.Project == o.Project
}

// Check returns why a grant cannot be given.
func (g Grant) Check(now time.Time) error {
	switch {
	case g.Account == "" || g.Org == "" || (g.Member == "") == (g.Group == ""):
		return errors.New("Choose a person or a group.")
	case g.Project == "" || g.Path == "":
		return errors.New("Choose a project.")
	case len(guestRights[g.Role]) == 0:
		return errors.New("Choose what the person may do.")
	case g.Role == Full && g.Group != "":
		return errors.New("Full access is only for a person, not for a group.")
	case !g.Expires.After(now):
		return errors.New("Choose a time in the future.")
	}
	return nil
}

// Policy is what an organization asks of the computers that share something there. It can only allow less than the owner.
type Policy struct {
	MaxRole Role `json:"maxRole,omitempty"` // empty is no limit
	MaxDays int  `json:"maxDays,omitempty"` // 0 is no limit
	// ConfirmAgents makes agents ask the user before they send something in a project that is shared there.
	ConfirmAgents bool `json:"confirmAgents,omitempty"`
	// NoScreens keeps members from sharing their screens there.
	NoScreens bool `json:"noScreens,omitempty"`
	// NoWikiAgents keeps agents from its wiki.
	NoWikiAgents bool `json:"noWikiAgents,omitempty"`
}

// Under returns what is left of a grant under a policy.
func (g Grant) Under(p Policy) Grant {
	if p.MaxRole != "" && slices.Index(guestRoles, g.Role) > slices.Index(guestRoles, p.MaxRole) {
		g.Role = Viewer // also if a newer server has a role that is not known here
		if slices.Contains(guestRoles, p.MaxRole) {
			g.Role = p.MaxRole
		}
	}
	if p.MaxDays > 0 {
		if end := g.Created.AddDate(0, 0, p.MaxDays); end.Before(g.Expires) {
			g.Expires = end
		}
	}
	return g
}

// Grants are all that the owner has given.
type Grants []Grant

// of returns what counts for a guest, as far as the policy of their organization lets it.
func (l Grants) of(who Caller, p Policy, now time.Time) func(func(Grant) bool) {
	return func(yield func(Grant) bool) {
		for _, g := range l {
			if g.Account != who.Account || g.Org != who.Org {
				continue
			}
			if g.Group == "" && g.Member != who.Member || g.Group != "" && !slices.Contains(who.Groups, g.Group) {
				continue
			}
			if g = g.Under(p); g.Check(now) == nil && !yield(g) {
				return
			}
		}
	}
}

// role is what a grant lets a guest do with this device.
func (g Grant) role(who Caller) Role {
	if g.Role == Full && !who.Approved {
		return Viewer
	}
	return g.Role
}

// Can returns why a guest may not do something, or nil if they may do it in some project. RoleIn says in which.
func (l Grants) Can(who Caller, p Policy, op string, now time.Time) error {
	err := ErrNotShared
	for g := range l.of(who, p, now) {
		if slices.Contains(guestRights[g.role(who)], op) {
			return nil
		}
		err = ErrNoRight
	}
	return err
}

// RoleIn returns the highest role of a guest in a project that is in a folder now, or "".
func (l Grants) RoleIn(who Caller, p Policy, project, path string, now time.Time) Role {
	best := Role("")
	for g := range l.of(who, p, now) {
		if r := g.role(who); g.Project == project && g.Path == path && slices.Index(guestRoles, r) > slices.Index(guestRoles, best) {
			best = r
		}
	}
	return best
}

// Allows reports whether a guest may do something in a project that is in a folder now.
func (l Grants) Allows(who Caller, p Policy, op, project, path string, now time.Time) bool {
	return slices.Contains(guestRights[l.RoleIn(who, p, project, path, now)], op)
}

// NeedsApproval reports whether the owner has to approve this device first, also in the same network: the guest has Full
// for some project, and a server that was broken into could say that any device is theirs.
func (l Grants) NeedsApproval(who Caller, p Policy, now time.Time) bool {
	for g := range l.of(who, p, now) {
		if g.Role == Full && !who.Approved {
			return true
		}
	}
	return false
}

// ErrNotShared means that the owner shares nothing with the guest, or not anymore. It does not say which.
var ErrNotShared = errors.New("Nothing on the other computer is shared with you.")
