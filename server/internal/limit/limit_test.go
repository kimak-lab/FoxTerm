package limit

import (
	"fmt"
	"net/http"
	"net/netip"
	"testing"
	"time"
)

func TestLimiter(t *testing.T) {
	now := time.Now()
	l := New(3, 1)
	n := 0
	for range 10 {
		if l.Allow("a", now) {
			n++
		}
	}
	if n != 3 || !l.Allow("b", now) || l.Allow("a", now) || !l.Allow("a", now.Add(time.Second)) {
		t.Error(n)
	}
	l.max = 100
	for i := range 1000 {
		l.Allow(fmt.Sprint(i), now)
	}
	if len(l.left) > 100 {
		t.Error("remembers", len(l.left))
	}
}

func TestSeen(t *testing.T) {
	s, now := NewSeen(time.Minute), time.Now()
	if !s.First("a", now) || s.First("a", now) || s.First("a", now.Add(59*time.Second)) || s.First("a", now.Add(61*time.Second)) {
		t.Error("an ID was good twice")
	}
	for i := range 1000 {
		s.First(fmt.Sprint(i), now.Add(time.Duration(i)*time.Second))
	}
	if n := len(s.now) + len(s.before); n > 130 {
		t.Error("remembers", n)
	}
	// An ID that comes just before a turn is remembered for long enough.
	s = NewSeen(time.Minute)
	s.First("x", now)
	s.First("a", now.Add(59*time.Second))
	if s.First("a", now.Add(118*time.Second)) {
		t.Error("forgotten after less than a minute")
	}
}

func TestFrom(t *testing.T) {
	proxies := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	for _, c := range []struct{ remote, forwarded, want string }{
		{"1.2.3.4:5", "", "1.2.3.4"},
		{"1.2.3.4:5", "9.9.9.9", "1.2.3.4"}, // not from a proxy
		{"10.0.0.1:5", "9.9.9.9", "9.9.9.9"},
		{"10.0.0.1:5", "8.8.8.8, 9.9.9.9", "9.9.9.9"}, // the first one is made up
		{"10.0.0.1:5", "9.9.9.9, 10.0.0.2", "9.9.9.9"},
		{"10.0.0.1:5", "x", "10.0.0.1"},
		{"[2001:db8:1:2:3::1]:5", "", "2001:db8:1:2::/64"},
		{"[::ffff:1.2.3.4]:5", "", "1.2.3.4"},
	} {
		r := &http.Request{RemoteAddr: c.remote, Header: http.Header{}}
		if c.forwarded != "" {
			r.Header.Set("X-Forwarded-For", c.forwarded)
		}
		if got := From(r, proxies); got != c.want {
			t.Errorf("%+v: %s", c, got)
		}
	}
}
