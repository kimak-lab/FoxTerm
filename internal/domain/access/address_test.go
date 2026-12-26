package access

import (
	"errors"
	"net/netip"
	"testing"
)

func TestAllowedAddr(t *testing.T) {
	for addr, want := range map[string]bool{
		"10.1.2.3":             true,
		"172.16.0.1":           true,
		"172.31.255.255":       true,
		"192.168.1.20":         true,
		"100.64.0.1":           true, // Tailscale
		"100.127.255.254":      true,
		"169.254.3.4":          true,
		"fd7a:115c:a1e0::1":    true, // Tailscale
		"fe80::1":              true,
		"fe80::1%eth0":         true,
		"::ffff:192.168.1.20":  true,
		"8.8.8.8":              false,
		"::ffff:8.8.8.8":       false,
		"172.15.255.255":       false,
		"172.32.0.0":           false,
		"100.63.255.255":       false,
		"100.128.0.0":          false,
		"192.169.0.1":          false,
		"2001:4860:4860::8888": false,
		"64:ff9b::c0a8:101":    false, // 192.168.1.1 behind NAT64
		"127.0.0.1":            false,
		"127.8.8.8":            false,
		"::1":                  false,
		"::ffff:127.0.0.1":     false,
		"0.0.0.0":              false,
		"::":                   false,
		"224.0.0.1":            false,
		"255.255.255.255":      false,
		"ff02::1":              false,
		"2002:c0a8:0101::1":    false, // 6to4
		"fec0::1":              false,
	} {
		if got := AllowedAddr(netip.MustParseAddr(addr)); got != want {
			t.Errorf("%s: %v", addr, got)
		}
	}
	if AllowedAddr(netip.Addr{}) {
		t.Error("no address is allowed")
	}
}

func TestCheckAddrs(t *testing.T) {
	local := func() ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("192.168.1.10"), netip.MustParseAddr("172.17.0.1"), netip.MustParseAddr("fe80::5")}, nil
	}
	for _, c := range []struct {
		from, to string
		ok       bool
	}{
		{"192.168.1.20", "192.168.1.10", true},
		{"100.64.0.2", "100.64.0.1", true},
		{"fe80::9%eth0", "fe80::5%eth0", true},
		{"8.8.8.8", "192.168.1.10", false},
		{"192.168.1.20", "8.8.8.8", false}, // a port that is open to the internet
		{"127.0.0.1", "127.0.0.1", false},
		{"192.168.1.10", "192.168.1.10", false},
		{"::ffff:192.168.1.10", "192.168.1.10", false},
		{"172.17.0.1", "192.168.1.10", false}, // another address of this computer
		{"fe80::5%eth0", "fe80::5", false},
		{"", "", false},
		{"192.168.1.20", "", false},
		{"", "192.168.1.10", false},
		{"UNKNOWN", "192.168.1.10", false},
	} {
		if err := CheckAddrs(c.from, c.to, local); (err == nil) != c.ok || err != nil && !errors.Is(err, ErrAddress) {
			t.Errorf("%s to %s: %v", c.from, c.to, err)
		}
	}
	// If the addresses of this computer are not known, nothing can be ruled out.
	local = func() ([]netip.Addr, error) { return nil, errors.New("none") }
	if CheckAddrs("192.168.1.20", "192.168.1.10", local) == nil || CheckAddrs("192.168.1.20", "192.168.1.10", nil) == nil {
		t.Error("accepted without knowing the addresses of this computer")
	}
}
