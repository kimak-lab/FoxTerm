package client

import (
	"cmp"
	"context"
	"errors"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"foxterm/internal/adapter/remote/h3"
	"foxterm/internal/adapter/remote/wire"
	"foxterm/internal/domain/access"
)

// Guide explains how to set up remote access.
const Guide = "https://github.com/kimak-lab/FoxTerm/blob/main/docs/remote-access.md"

// OpenTimeout limits one try of Open until the host has answered.
const OpenTimeout = 10 * time.Second

// maxTried is how many addresses of one name are tried at the same time.
const maxTried = 8

// Error is a connection that failed.
type Error struct {
	Message string
	// Permanent means that trying again later does not help. The user has to do something first.
	Permanent bool
	// over means that nothing is shared with this computer anymore.
	over bool
}

func (e *Error) Error() string { return e.Message }

// ErrNoAnswer is what Open returns if nothing answers. A computer cannot tell the reasons apart.
var ErrNoAnswer = &Error{Message: "The other computer does not answer. Check that it is on and in the same network or VPN, that FoxTerm is open there " +
	"with remote access turned on, that its firewall allows the port, and that both computers have the newest FoxTerm. In another network, choose it in Your computers instead, when you add it. See " + Guide}

var errNotLocal = &Error{Permanent: true, Message: "FoxTerm only connects to computers in your local network or a VPN. " +
	"Over the internet, choose the computer in Your computers instead, or use its address in a VPN. See " + Guide}

// ParseAddress reads an address that the user has entered: a name or an IP address, and a port if it is not the usual
// one.
func ParseAddress(text string) (host string, port int, err error) {
	refused := &Error{Permanent: true, Message: "Enter the name or the IP address of the computer, such as desktop.local or 192.168.1.20."}
	if a, err := netip.ParseAddr(strings.Trim(text, "[]")); err == nil {
		return a.String(), access.DefaultPort, nil
	}
	host, port = text, access.DefaultPort
	if strings.Contains(text, ":") {
		var digits string
		if host, digits, err = net.SplitHostPort(text); err != nil {
			return "", 0, refused
		}
		if port, err = strconv.Atoi(digits); err != nil || port < 1 || port > 65535 {
			return "", 0, refused
		}
	}
	if host == "" || len(host) > 253 || strings.HasPrefix(host, "-") || strings.ContainsFunc(host, func(r rune) bool {
		return !unicode.IsPrint(r) || strings.ContainsRune(" /\\@?#", r)
	}) {
		return "", 0, refused
	}
	return host, port, nil
}

// Dial is the real Open. It connects to a host in the local network or a VPN.
func Dial(ctx context.Context, address string) (net.Conn, error) {
	host, port, err := ParseAddress(address)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, OpenTimeout)
	defer cancel()
	found, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		// Without a network, this can work again later.
		return nil, &Error{Message: "No computer called " + strconv.Quote(host) + " was found. Check the address. A name from the settings of ssh does not work here."}
	}
	found = slices.DeleteFunc(found, func(a netip.Addr) bool { return !access.AllowedAddr(a) })
	if len(found) == 0 {
		return nil, errNotLocal
	}
	return dialAny(ctx, found[:min(len(found), maxTried)], port, h3.Dial)
}

// dialAny returns the first connection that works.
func dialAny(ctx context.Context, to []netip.Addr, port int, dial func(context.Context, *net.UDPAddr) (net.Conn, error)) (net.Conn, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type result struct {
		conn net.Conn
		err  error
	}
	results := make(chan result, len(to))
	for _, a := range to {
		go func() {
			c, err := dial(ctx, net.UDPAddrFromAddrPort(netip.AddrPortFrom(a, uint16(port))))
			results <- result{c, err}
		}()
	}
	var failed error
	for left := len(to) - 1; left >= 0; left-- {
		r := <-results
		if r.err == nil {
			go func() {
				for range left {
					if o := <-results; o.conn != nil {
						o.conn.Close()
					}
				}
			}()
			return r.conn, nil
		}
		var refused *h3.Refused
		if errors.As(r.err, &refused) {
			failed = &Error{Permanent: true, Message: "The other computer does not accept connections from this address. " + errNotLocal.Message}
		}
	}
	return nil, cmp.Or[error](failed, ErrNoAnswer)
}

// purpose is the key of a context for a connection that is only for one thing, such as the screen. The value is the
// wire.Hello that says so.
type purpose struct{}

func withHello(ctx context.Context, hello wire.Hello) context.Context {
	return context.WithValue(ctx, purpose{}, hello)
}
