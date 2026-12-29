package h3

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/url"

	"foxterm/protocol/api"
)

// RelayRoots are the certificate authorities for relays, or nil for the ones of the system. Only tests set it.
var RelayRoots *x509.CertPool

// DialRelay opens a connection at a path of the relay of a server. Unlike a computer, it has a certificate for its name.
// That does not matter for what goes through it, see package wire. header is called for each request, which needs a proof of
// its own.
func DialRelay(ctx context.Context, address, path string, header func(*http.Request)) (net.Conn, error) {
	t, err := relayTarget(address, path, header)
	if err != nil {
		return nil, err
	}
	return t.dial(ctx)
}

func relayTarget(address, path string, header func(*http.Request)) (target, error) {
	u, err := url.Parse(address)
	if err != nil || u.Host == "" || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return target{}, errors.New("the server has given an address of its relay that makes no sense")
	}
	t := target{url: address + path, upgrade: api.RelayProtocol, header: header}
	port := u.Port()
	switch ip := net.ParseIP(u.Hostname()); {
	case u.Scheme == "https":
		if port == "" {
			port = "443"
		}
		t.tls = &tls.Config{MinVersion: tls.VersionTLS13, ServerName: u.Hostname(), RootCAs: RelayRoots}
	case u.Scheme == "http" && (u.Hostname() == "localhost" || ip != nil && ip.IsLoopback()) && port != "": // to try a server on this computer
	default:
		return target{}, errors.New("the relay of the server has no address with https://")
	}
	t.tcp = net.JoinHostPort(u.Hostname(), port)
	t.lookup = func(ctx context.Context) ([]*net.UDPAddr, error) {
		n, err := net.DefaultResolver.LookupPort(ctx, "udp", port)
		if err != nil {
			return nil, err
		}
		list, err := net.DefaultResolver.LookupNetIP(ctx, "ip", u.Hostname())
		if err != nil {
			return nil, err
		}
		var four, six []*net.UDPAddr
		for _, a := range list {
			if to := (&net.UDPAddr{IP: a.Unmap().AsSlice(), Zone: a.Zone(), Port: n}); a.Unmap().Is4() {
				four = append(four, to)
			} else {
				six = append(six, to)
			}
		}
		return append(four[:min(len(four), 1)], six[:min(len(six), 1)]...), nil
	}
	t.udp = func(ctx context.Context) (*net.UDPAddr, error) {
		list, err := t.lookup(ctx)
		if err != nil {
			return nil, err
		}
		return list[0], nil // HTTPS tries all of them, if this one does not work
	}
	return t, nil
}
