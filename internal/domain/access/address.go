package access

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
)

// DefaultPort is the one that the host listens on, and that an address without a port means. It is below the ports that
// systems give to programs that do not ask for one.
const DefaultPort = 27443

// allowed are the addresses of local networks and VPNs. There is no setting to add others: over the
// internet, a VPN is required.
var allowed = []netip.Prefix{
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"),
	netip.MustParsePrefix("100.64.0.0/10"), // Tailscale and NetBird
	netip.MustParsePrefix("169.254.0.0/16"),
	netip.MustParsePrefix("fc00::/7"),
	netip.MustParsePrefix("fe80::/10"),
}

// AllowedAddr reports whether an address belongs to a local network or a VPN. It is false for the
// loopback address too, because programs on this computer are not other devices.
func AllowedAddr(a netip.Addr) bool {
	a = plain(a)
	return slices.ContainsFunc(allowed, func(p netip.Prefix) bool { return p.Contains(a) })
}

// plain removes what does not matter for comparing: a zone, and an IPv4 address written as IPv6.
func plain(a netip.Addr) netip.Addr { return a.Unmap().WithZone("") }

// Reachable returns the addresses of a computer that others in its networks can use, as text, and in the same order each time.
func Reachable(addrs []netip.Addr, most int) []string {
	out := []string{}
	for _, a := range addrs {
		if a = plain(a); AllowedAddr(a) && !a.IsLoopback() && !a.IsLinkLocalUnicast() && len(out) < most {
			out = append(out, a.String())
		}
	}
	slices.Sort(out)
	return out
}

// ErrAddress means that a connection does not come from another computer in a local network or VPN.
var ErrAddress = errors.New("the connection does not come from a local network or a VPN")

// CheckAddrs checks the two ends of a connection, as text. An agent on this computer can also connect to it, so a
// connection from one of its own addresses, which local returns, is refused.
func CheckAddrs(from, to string, local func() ([]netip.Addr, error)) error {
	var ends [2]netip.Addr
	for i, s := range []string{from, to} {
		a, err := netip.ParseAddr(s)
		if err != nil {
			return fmt.Errorf("%w: it has no address", ErrAddress)
		}
		if ends[i] = plain(a); !AllowedAddr(a) {
			return fmt.Errorf("%w: %s", ErrAddress, a)
		}
	}
	if local == nil {
		return fmt.Errorf("%w: the addresses of this computer are not known", ErrAddress)
	}
	own, err := local()
	if err != nil {
		return fmt.Errorf("%w: %w", ErrAddress, err)
	}
	if ends[0] == ends[1] || slices.ContainsFunc(own, func(a netip.Addr) bool { return plain(a) == ends[0] }) {
		return fmt.Errorf("%w: %s is this computer", ErrAddress, ends[0])
	}
	return nil
}
