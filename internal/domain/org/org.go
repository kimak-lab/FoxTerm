// Package org has the rules for the servers that a user is signed in to, and for the organizations there.
package org

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"slices"
	"strings"

	"foxterm/protocol/api"
)

// Account is one server that this computer is signed in to.
type Account struct {
	// ID names the key. Each sign-in has a key of its own, so that nothing links the accounts of a user on two servers.
	ID      string     `json:"id"`
	Address string     `json:"address"`
	Token   string     `json:"token"`
	Person  api.Person `json:"person"`
	// SignedOut is set once the server does not take the token anymore.
	SignedOut bool `json:"signedOut,omitempty"`
}

// Credentials prove who sends a request. Before there is a token, only the key does.
type Credentials struct {
	Key   ed25519.PrivateKey
	Token string
}

// Server sends requests to the servers. It returns an *api.Error if one refuses.
type Server interface {
	About(ctx context.Context, address string) (api.Server, error)
	// Call fills in out, unless it is nil.
	Call(ctx context.Context, address string, as Credentials, method, path string, in, out any) error
}

// Keys keeps one key for each account.
type Keys interface {
	NewAccountKey(id string) (ed25519.PrivateKey, error)
	AccountKey(id string) (ed25519.PrivateKey, error)
	RemoveAccountKey(id string) error
}

// Receiver waits for the browser to come back from a sign-in.
type Receiver interface {
	Redirect() string
	// Wait returns the code of the sign-in that was started with state.
	Wait(ctx context.Context, state string) (string, error)
	Close()
}

var errAddress = errors.New("This is not the address of a server. It looks like https://foxterm.example.com.")

// ParseAddress returns the address of a server the way that the server writes its own.
func ParseAddress(s string) (string, error) {
	s = strings.TrimSpace(s)
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Opaque != "" || u.User != nil || u.Path != "" && u.Path != "/" || u.RawQuery != "" || u.Fragment != "" {
		return "", errAddress
	}
	return origin(u)
}

func origin(u *url.URL) (string, error) {
	host := strings.ToLower(u.Hostname())
	if host == "" || strings.ContainsAny(host, " \t%") {
		return "", errAddress
	}
	switch u.Scheme {
	case "https":
	case "http": // only to try a server on the same computer
		if ip, err := netip.ParseAddr(host); host != "localhost" && (err != nil || !ip.IsLoopback()) {
			return "", errors.New("The address of a server starts with https://.")
		}
	default:
		return "", errAddress
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if p := u.Port(); p != "" && !(u.Scheme == "https" && p == "443") && !(u.Scheme == "http" && p == "80") {
		host += ":" + p
	}
	return u.Scheme + "://" + host, nil
}

// ParseInvitation takes the link of an invitation apart.
func ParseInvitation(link string) (address, secret string, err error) {
	u, err := url.Parse(strings.TrimSpace(link))
	if err != nil || u.User != nil || u.Path != api.PathInvite || u.RawQuery != "" || u.Fragment == "" || len(u.Fragment) > 256 {
		return "", "", errors.New("This is not a whole invitation. Copy the address of the page that it opens, with everything after the #.")
	}
	address, err = origin(u)
	return address, u.Fragment, err
}

// Compatible says whether this app can talk to a server.
func Compatible(s api.Server) error {
	if slices.Contains(s.Versions, api.Version) {
		return nil
	}
	if len(s.Versions) > 0 && slices.Min(s.Versions) > api.Version {
		return fmt.Errorf("This server (%s) needs a newer FoxTerm. Update FoxTerm, and try again.", s.Release)
	}
	return fmt.Errorf("This server (%s) is too old for your FoxTerm. Ask whoever runs it to update it.", s.Release)
}

// SignInURL is the page that the browser opens. challenge is the hash of the verifier, and key the thumbprint.
func SignInURL(address, challenge, key, redirect, state, device, system string) string {
	return address + api.PathSignIn + "?" + url.Values{
		api.ParamChallenge: {challenge}, api.ParamKey: {key}, api.ParamRedirect: {redirect}, api.ParamState: {state},
		api.ParamDevice: {device}, api.ParamSystem: {system},
	}.Encode()
}

// Path fills in the IDs of an address of package api.
func Path(pattern string, ids ...string) string {
	for _, id := range ids {
		before, rest, _ := strings.Cut(pattern, "{")
		_, after, _ := strings.Cut(rest, "}")
		pattern = before + url.PathEscape(id) + after
	}
	return pattern
}
