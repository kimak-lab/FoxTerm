package access

import (
	"errors"
	"slices"
	"testing"
	"time"
)

var (
	now  = time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	rani = Guest{Account: "work", Org: "acme", Member: "rani"}
)

func shop() Grant {
	return Grant{Guest: rani, Name: "Rani", Role: Viewer, Project: "shop", Path: "/src/shop", Created: now, Expires: now.Add(time.Hour)}
}

func as(g Guest) Caller { return Caller{Guest: g, Approved: true} }

func TestGuestRights(t *testing.T) {
	viewer := []string{"projects", "watch", "unwatch", "presence", "direct"} // direct is about no project
	proposer := append(slices.Clone(viewer), "draft-open", "draft-push", "draft-close", "draft-ask")
	full := append(slices.Clone(proposer), "draft-send", "input", "resize", "take-control", "control-ask", "control-answer", "confirm", "start", "open", "remove")
	for role, want := range map[Role][]string{Viewer: viewer, Proposer: proposer, Full: full} {
		if !slices.Equal(guestRights[role], want) || len(guestRights) != 3 {
			t.Errorf("a %s may do something else now: %v. Each operation must check the project", role, guestRights[role])
		}
		one := shop()
		one.Role = role
		l := Grants{one}
		// Everything that the owner may do, and what nobody knows.
		for _, op := range append(slices.Clone(rights[Owner]), "", "new-operation") {
			allowed := slices.Contains(want, op)
			if err := l.Can(as(rani), Policy{}, op, now); (err == nil) != allowed || !allowed && !errors.Is(err, ErrNoRight) {
				t.Errorf("%s, %q: %v", role, op, err)
			}
			if l.Allows(as(rani), Policy{}, op, "shop", "/src/shop", now) != allowed {
				t.Errorf("%s, %q in the project: %v", role, op, !allowed)
			}
		}
		// A device in the list of the owner's cannot be a guest.
		for _, op := range want {
			if err := (Device{Role: role}).Can(op); !errors.Is(err, ErrNoRight) {
				t.Errorf("a device with the role of a guest may %s: %v", op, err)
			}
		}
	}
}

// Another key of the same member, which a server that was broken into could make, gets nothing of full access.
func TestFullNeedsTheDevice(t *testing.T) {
	g := shop()
	g.Role = Full
	other := Caller{Guest: rani}
	l := Grants{g}
	if got := l.RoleIn(other, Policy{}, "shop", "/src/shop", now); got != Viewer || !l.NeedsApproval(other, Policy{}, now) {
		t.Errorf("a device that was not approved: %q", got)
	}
	if got := l.RoleIn(as(rani), Policy{}, "shop", "/src/shop", now); got != Full || l.NeedsApproval(as(rani), Policy{}, now) {
		t.Errorf("one that was: %q", got)
	}
	if l.NeedsApproval(other, Policy{MaxRole: Proposer}, now) || l.NeedsApproval(Caller{Guest: Guest{"work", "acme", "budi"}}, Policy{}, now) {
		t.Error("a device has to be approved for nothing")
	}
}

func TestGroups(t *testing.T) {
	g := shop()
	g.Member, g.Group = "", "backend"
	l := Grants{g}
	in, out := Caller{Guest: rani, Groups: []string{"design", "backend"}}, Caller{Guest: rani, Groups: []string{"design"}}
	if l.Can(in, Policy{}, "watch", now) != nil || !errors.Is(l.Can(out, Policy{}, "watch", now), ErrNotShared) || !errors.Is(l.Can(Caller{Guest: rani}, Policy{}, "watch", now), ErrNotShared) {
		t.Error("the group decides nothing")
	}
	for _, who := range []Guest{{"home", "acme", "rani"}, {"work", "other", "rani"}} {
		if l.Can(Caller{Guest: who, Groups: in.Groups}, Policy{}, "watch", now) == nil {
			t.Errorf("a group with the same ID elsewhere: %v", who)
		}
	}
	// The higher of both counts.
	own := shop()
	own.Role = Proposer
	if got := (Grants{own, g}).RoleIn(in, Policy{}, "shop", "/src/shop", now); got != Proposer {
		t.Error(got)
	}
	if own.Same(g) {
		t.Error("a person and a group are the same")
	}
	g.Role = Full
	if g.Check(now) == nil || (Grants{g}).Can(in, Policy{}, "projects", now) == nil {
		t.Error("a group has full access")
	}
	both := shop()
	both.Group = "backend"
	if both.Check(now) == nil {
		t.Error("a grant is for a person and a group")
	}
}

// Whatever a server says, nobody gets more than the owner has given.
func TestPolicyOnlyTakes(t *testing.T) {
	roles := []Role{Viewer, Proposer, Full}
	for i, given := range roles {
		g := shop()
		g.Role, g.Expires = given, now.AddDate(0, 0, 30)
		for _, most := range []Role{"", Viewer, Proposer, Full, Owner, "newer"} {
			for _, days := range []int{0, 1, 30, 365, -5} {
				p := Policy{MaxRole: most, MaxDays: days}
				left := g.Under(p)
				if slices.Index(roles, left.Role) > i || slices.Index(roles, left.Role) < 0 || left.Expires.After(g.Expires) {
					t.Errorf("%s under %+v is %s until %v", given, p, left.Role, left.Expires)
				}
				if most != "" && slices.Contains(roles, most) && slices.Index(roles, left.Role) > slices.Index(roles, most) || days > 0 && left.Expires.After(now.AddDate(0, 0, days)) {
					t.Errorf("%+v is not kept: %s until %v", p, left.Role, left.Expires)
				}
			}
		}
	}
	g := shop()
	g.Expires = now.AddDate(0, 0, 30)
	if (Grants{g}).Can(as(rani), Policy{MaxDays: 1}, "watch", now.AddDate(0, 0, 2)) == nil {
		t.Error("a share goes on after the longest time")
	}
}

func TestGrants(t *testing.T) {
	change := func(fn func(*Grant)) Grants { g := shop(); fn(&g); return Grants{g} }
	for name, c := range map[string]struct {
		list Grants
		who  Guest
	}{
		"nothing":            {nil, rani},
		"other member":       {Grants{shop()}, Guest{"work", "acme", "budi"}},
		"other organization": {Grants{shop()}, Guest{"work", "other", "rani"}},
		"other server":       {Grants{shop()}, Guest{"home", "acme", "rani"}},
		"nobody":             {change(func(g *Grant) { g.Guest = Guest{} }), Guest{}},
		"over":               {change(func(g *Grant) { g.Expires = now }), rani},
		"without an end":     {change(func(g *Grant) { g.Expires = time.Time{} }), rani},
		"unknown role":       {change(func(g *Grant) { g.Role = "admin" }), rani},
		"role of the owner":  {change(func(g *Grant) { g.Role = Owner }), rani},
		"without a folder":   {change(func(g *Grant) { g.Path = "" }), rani},
	} {
		if err := c.list.Can(as(c.who), Policy{}, "projects", now); !errors.Is(err, ErrNotShared) {
			t.Errorf("%s: %v", name, err)
		}
		for _, path := range []string{"/src/shop", ""} {
			if c.list.Allows(as(c.who), Policy{}, "watch", "shop", path, now) {
				t.Errorf("%s: may watch in %q", name, path)
			}
		}
	}
	l := Grants{shop()}
	if l.Allows(as(rani), Policy{}, "watch", "shop", "/home", now) || l.Allows(as(rani), Policy{}, "watch", "other", "/src/shop", now) {
		t.Error("another folder or project is open too")
	}
	second := shop()
	second.Project, second.Path, second.Expires = "blog", "/src/blog", now.Add(time.Minute)
	l = append(l, second)
	later := now.Add(2 * time.Minute)
	if l.Allows(as(rani), Policy{}, "watch", "blog", "/src/blog", later) || !l.Allows(as(rani), Policy{}, "watch", "shop", "/src/shop", later) {
		t.Error("one grant ends with another")
	}
	if l[0].Same(l[1]) || !l[0].Same(shop()) {
		t.Error("Same")
	}
}
