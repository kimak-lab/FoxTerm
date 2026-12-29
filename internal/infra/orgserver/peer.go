package orgserver

import (
	"net"
	"net/netip"

	"foxterm/internal/infra/procenv"
)

// FromAgent reports whether the program at the other end of a connection on this computer runs in an AI session.
// isAgent knows the ones of this app. It is false if the program cannot be found, such as on macOS: what protects the
// sign-in is its state, and the question that the page asks the user.
func FromAgent(c net.Conn, isAgent func(pid int) bool) bool {
	theirs, err1 := netip.ParseAddrPort(c.RemoteAddr().String())
	ours, err2 := netip.ParseAddrPort(c.LocalAddr().String())
	if err1 != nil || err2 != nil {
		return false
	}
	seen := map[int]bool{}
	for pid := owner(theirs, ours); pid > 1 && !seen[pid]; pid = procenv.Parent(pid) {
		seen[pid] = true
		if isAgent(pid) || procenv.Marked(pid) {
			return true
		}
	}
	return false
}
