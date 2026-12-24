package access

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
)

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

// ErrAddress means that a connection does not come from another computer in a local network or VPN.
var ErrAddress = errors.New("the connection does not come from a local network or a VPN")

// localAddrs returns the addresses of this computer. Tests replace it.
var localAddrs = func() ([]netip.Addr, error) {
	list, err := net.InterfaceAddrs()
	if err != nil {
		return nil, err
	}
	var out []netip.Addr
	for _, a := range list {
		if n, ok := a.(*net.IPNet); ok {
			if ip, ok := netip.AddrFromSlice(n.IP); ok {
				out = append(out, ip)
			}
		}
	}
	return out, nil
}

// CheckAddrs checks the two ends of a connection that sshd has accepted, as text. An agent on this
// computer can also run ssh, so a connection from one of its own addresses is refused.
func CheckAddrs(from, to string) error {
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
	local, err := localAddrs()
	if err != nil {
		return fmt.Errorf("%w: %w", ErrAddress, err)
	}
	if ends[0] == ends[1] || slices.ContainsFunc(local, func(a netip.Addr) bool { return plain(a) == ends[0] }) {
		return fmt.Errorf("%w: %s is this computer", ErrAddress, ends[0])
	}
	return nil
}
