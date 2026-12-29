package guests

import (
	"net/netip"
	"slices"
	"time"

	"foxterm/internal/domain/access"
	"foxterm/internal/domain/session"
	"foxterm/protocol/api"
)

// maxAddresses and maxShares are what a server takes.
const maxAddresses, maxShares = 32, 2000

// Report is what the server of an organization learns, so that members find this computer: only projects that are shared
// now, without their names, and only addresses in a local network or a VPN. Without an open port, there is nothing to find.
func (s *Store) Report(account, org string, projects []session.Project, addrs []netip.Addr, port int) api.HostReport {
	out := api.HostReport{Addresses: []string{}, Shares: []api.Share{}}
	if port == 0 {
		return out
	}
	s.mu.Lock()
	for _, g := range s.grants {
		if g.Account != account || g.Org != org || !s.countsLocked(g) || len(out.Shares) >= maxShares {
			continue
		}
		if slices.ContainsFunc(projects, func(p session.Project) bool { return p.ID == g.Project && p.Path == g.Path }) {
			out.Shares = append(out.Shares, api.Share{Member: g.Member, Group: g.Group, Project: g.Project})
		}
	}
	for _, g := range s.screens {
		if g.Account == account && g.Org == org && s.screenCountsLocked(g) && len(out.Shares) < maxShares {
			out.Shares = append(out.Shares, api.Share{Member: g.Member, Project: api.ShareScreen})
		}
	}
	p := Place{account, org}
	out.Own = slices.Contains(s.internet.Own, p) && s.goodLocked(p)
	out.Relay = len(out.Shares) > 0 && slices.Contains(s.internet.On, p)
	s.mu.Unlock()
	if len(out.Shares) == 0 {
		return out // the other computers of the user know the address already
	}
	out.Port = port
	for _, a := range addrs {
		a = a.Unmap()
		if access.AllowedAddr(a) && !a.IsLoopback() && !a.IsLinkLocalUnicast() && len(out.Addresses) < maxAddresses {
			out.Addresses = append(out.Addresses, a.WithZone("").String())
		}
	}
	slices.Sort(out.Addresses) // the system can return them in another order
	return out
}

// Share is a grant as the owner sees it.
type Share struct {
	access.Grant
	// Over means that its time has ended, and Moved that the project is in another folder now, which is not shared.
	Over  bool `json:"over"`
	Moved bool `json:"moved"`
	// Now and Until are what is left of Role and Expires under the policy of the organization.
	Now   access.Role `json:"now"`
	Until time.Time   `json:"until"`
}

// Shared returns what is shared of a project, also what is over.
func (s *Store) Shared(project, path string) []Share {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Share{}
	for _, g := range s.grants {
		if g.Project == project {
			left := g.Under(s.policyLocked(g.Account, g.Org))
			out = append(out, Share{Grant: g, Over: !left.Expires.After(s.cfg.Now()), Moved: g.Path != path, Now: left.Role, Until: left.Expires})
		}
	}
	return out
}
