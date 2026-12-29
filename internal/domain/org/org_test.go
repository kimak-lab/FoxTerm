package org

import (
	"testing"

	"foxterm/protocol/api"
)

func TestParseAddress(t *testing.T) {
	for in, want := range map[string]string{
		"foxterm.example.com":             "https://foxterm.example.com",
		" https://FoxTerm.example.com/ ":  "https://foxterm.example.com",
		"https://foxterm.example.com:443": "https://foxterm.example.com",
		"foxterm.example.com:8443":        "https://foxterm.example.com:8443",
		"https://[fd00::1]:8443":          "https://[fd00::1]:8443",
		"http://127.0.0.1:8080":           "http://127.0.0.1:8080",
		"http://localhost":                "http://localhost",
		"http://foxterm.example.com":      "",
		"http://127.0.0.1.example.com":    "",
		"https://foxterm.example.com/x":   "",
		"https://a@foxterm.example.com":   "",
		"https://foxterm.example.com?a=b": "",
		"https://foxterm.example.com#a":   "",
		"javascript:alert(1)":             "",
		"file:///etc/passwd":              "",
		"ftp://foxterm.example.com":       "",
		"":                                "",
		"https://":                        "",
		"two words":                       "",
	} {
		if got, err := ParseAddress(in); got != want || (err == nil) != (want != "") {
			t.Errorf("%q: %q, %v", in, got, err)
		}
	}
}

func TestParseInvitation(t *testing.T) {
	address, secret, err := ParseInvitation(" https://FoxTerm.example.com/invite#SECRET\n")
	if err != nil || address != "https://foxterm.example.com" || secret != "SECRET" {
		t.Error(address, secret, err)
	}
	for _, in := range []string{"", "SECRET", "https://foxterm.example.com/invite", "https://foxterm.example.com/invite#", "https://foxterm.example.com/other#SECRET",
		"http://foxterm.example.com/invite#SECRET", "https://foxterm.example.com/invite?x=y#SECRET", "https://a:b@foxterm.example.com/invite#SECRET"} {
		if _, _, err := ParseInvitation(in); err == nil {
			t.Errorf("%q was taken", in)
		}
	}
}

func TestCompatible(t *testing.T) {
	for _, c := range []struct {
		versions []int
		ok       bool
	}{{[]int{1}, true}, {[]int{1, 2}, true}, {[]int{2, 3}, false}, {[]int{0}, false}, {nil, false}} {
		if err := Compatible(api.Server{Versions: c.versions}); (err == nil) != c.ok {
			t.Error(c.versions, err)
		}
	}
}

func TestPath(t *testing.T) {
	if got := Path(api.PathMember, "a/../b", "c?d"); got != "/v1/organizations/a%2F..%2Fb/members/c%3Fd" {
		t.Error(got)
	}
}
