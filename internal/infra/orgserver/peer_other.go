//go:build !linux && !windows

package orgserver

import "net/netip"

func owner(from, to netip.AddrPort) int { return 0 }
