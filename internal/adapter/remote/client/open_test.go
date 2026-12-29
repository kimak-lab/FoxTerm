package client

import (
	"errors"
	"net"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"

	"foxterm/internal/adapter/remote/h3"
)

func TestParseAddress(t *testing.T) {
	for text, want := range map[string]string{
		"desktop": "desktop 27443", "desktop.local:5000": "desktop.local 5000", "192.168.1.20": "192.168.1.20 27443", "fd00::5": "fd00::5 27443",
		"[fd00::5]": "fd00::5 27443", "[fd00::5]:5000": "fd00::5 5000", "fe80::1%eth0": "fe80::1%eth0 27443",
		"": "", "a b": "", "a\nb": "", "a\x00": "", "-x": "", "a/b": "", "desktop:": "", "desktop:0": "", "desktop:70000": "", ":5000": "", "a:b:c": "",
	} {
		host, port, err := ParseAddress(text)
		got := ""
		if err == nil {
			got = host + " " + strings.TrimPrefix(net.JoinHostPort("", portText(port)), ":")
		}
		if got != want {
			t.Errorf("%q: got %q, want %q (%v)", text, got, want, err)
		}
	}
}

func portText(port int) string {
	_, p, _ := net.SplitHostPort((&net.TCPAddr{Port: port}).String())
	return p
}

func TestAddressesFromBefore(t *testing.T) {
	for old, want := range map[string]string{
		"me@desktop": "desktop", "desktop": "desktop", "ssh://me@desktop:2222": "desktop", "ssh://desktop/": "desktop", "ssh://me@[fd00::5]:22": "fd00::5",
		"me@100.64.0.2": "100.64.0.2", "desktop:5000": "desktop:5000",
	} {
		if got := withoutSSH(old); got != want {
			t.Errorf("%q: got %q", old, got)
		}
	}
}

func TestDialRefuses(t *testing.T) {
	for _, address := range []string{"8.8.8.8", "127.0.0.1", "localhost"} {
		var e *Error
		if _, err := Dial(t.Context(), address); !errors.As(err, &e) || !e.Permanent || !strings.Contains(e.Message, "VPN") {
			t.Errorf("%s: %v", address, err)
		}
	}
}

func TestDialAny(t *testing.T) {
	var refuse atomic.Bool
	l, err := h3.Listen(h3.Options{Address: "127.0.0.1:0", Knock: func(netip.Addr) bool { return true }, Admit: func(netip.Addr, netip.Addr) error {
		if refuse.Load() {
			return errors.New("no")
		}
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			if _, err := l.Accept(); err != nil {
				return
			}
		}
	}()
	port := l.Addr().(*net.UDPAddr).Port
	// Nothing listens on the first one.
	to := []netip.Addr{netip.MustParseAddr("127.0.0.2"), netip.MustParseAddr("127.0.0.1")}
	c, err := dialAny(t.Context(), to, port, h3.Dial)
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	refuse.Store(true)
	var e *Error
	if _, err := dialAny(t.Context(), to[1:], port, h3.Dial); !errors.As(err, &e) || !e.Permanent {
		t.Error(err)
	}
	if _, err := dialAny(t.Context(), to[:1], port, h3.Dial); !errors.Is(err, ErrNoAnswer) {
		t.Error(err)
	}
}
