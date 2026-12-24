package wire

import (
	"errors"
	"net"
	"strings"
	"testing"
)

func hello(app string, min, max int) Hello {
	return Hello{Protocol: Range{min, max}, App: app, OS: "linux", Features: []string{"x"}}
}

func TestVersions(t *testing.T) {
	for _, c := range []struct {
		client, host Range
		want         int
		old          string // the app that has to be updated
	}{
		{client: Range{1, 1}, host: Range{1, 1}, want: 1},
		{client: Range{1, 3}, host: Range{2, 5}, want: 3},
		{client: Range{2, 5}, host: Range{1, 3}, want: 3},
		{client: Range{1, 9}, host: Range{4, 4}, want: 4},
		{client: Range{1, 1}, host: Range{2, 3}, old: "client"},
		{client: Range{3, 4}, host: Range{1, 2}, old: "host"},
	} {
		a, b := net.Pipe()
		mine, other := hello("client", c.client.Min, c.client.Max), hello("host", c.host.Min, c.host.Max)
		type result struct {
			version int
			theirs  Hello
			err     error
		}
		done := make(chan result, 1)
		go func() {
			version, theirs, err := Welcome(b, other)
			done <- result{version, theirs, err}
		}()
		version, theirs, err := Greet(a, mine)
		client, host := result{version, theirs, err}, <-done

		if client.theirs.App != "host" || host.theirs.App != "client" || client.theirs.Features[0] != "x" {
			t.Errorf("%v: %+v %+v", c, client.theirs, host.theirs)
		}
		if client.version != c.want || host.version != c.want {
			t.Errorf("%v: got %d and %d", c, client.version, host.version)
		}
		if c.old == "" {
			if client.err != nil || host.err != nil {
				t.Errorf("%v: %v %v", c, client.err, host.err)
			}
			continue
		}
		// Both name both versions and the same computer.
		for name, err := range map[string]error{"client": client.err, "host": host.err} {
			var v *VersionError
			if !errors.As(err, &v) || v.TheirsIsOld() != (name != c.old) {
				t.Errorf("%v: the %s got %v", c, name, err)
				continue
			}
			where := "Update FoxTerm on this computer."
			if name != c.old {
				where = "Update FoxTerm on the other computer."
			}
			if s := err.Error(); !strings.Contains(s, "client") || !strings.Contains(s, "host") || !strings.HasSuffix(s, where) {
				t.Errorf("the %s shows %q", name, s)
			}
		}
	}
}

func TestStrangeHello(t *testing.T) {
	frame := func(kind, body string) string { return "\x00\x00\x00" + string(rune(len(body))) + kind + body }
	for body, ok := range map[string]bool{
		frame("\x00", `{"protocol":{"min":1,"max":1},"app":"9","new":[1]}`): true, // from a later version
		frame("\x00", `{"protocol":{"min":2,"max":1}}`):                     false,
		frame("\x00", `{"op":"input"}`):                                     false,
		frame("\x00", `hello`):                                              false,
		frame("\x01", `{"protocol":{"min":1,"max":1}}`):                     false,
		"SSH-2.0-OpenSSH_10.0\r\n":                                          false,
		"":                                                                  false,
	} {
		if _, err := readHello(strings.NewReader(body)); (err == nil) != ok {
			t.Errorf("%q: %v", body, err)
		}
	}
}
