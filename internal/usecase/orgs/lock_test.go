package orgs

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"foxterm/internal/domain/org"
	"foxterm/internal/usecase/guests"
	"foxterm/protocol/api"
	"foxterm/protocol/cert"
)

// TestLock goes through the rules, without a server.
func TestLock(t *testing.T) {
	now := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	in := func(account string, ago time.Duration) *membership {
		return &membership{Account: account, Org: api.Organization{ID: "o-" + account, Member: "me"}, Seen: now.Add(-ago)}
	}
	old := in("a", 0)
	old.Seen, old.Got = time.Time{}, now.Add(-time.Hour) // from version 0.14
	outsider := in("a", 0)
	outsider.Org.Member = ""
	a, b, out := org.Account{ID: "a"}, org.Account{ID: "b"}, org.Account{ID: "a", SignedOut: true}
	day := 24 * time.Hour
	for name, c := range map[string]struct {
		accounts []org.Account
		in       []*membership
		silent   map[string]bool
		reason   Reason // "" if it is open
		left     time.Duration
	}{
		"nothing":                       {reason: NoAccount},
		"signed out":                    {accounts: []org.Account{out}, in: []*membership{in("a", 0)}, reason: SignedOut},
		"no organization":               {accounts: []org.Account{a}, reason: NoMember},
		"one signed out, one without":   {accounts: []org.Account{out, b}, reason: NoMember},
		"runs the server only":          {accounts: []org.Account{a}, in: []*membership{outsider}, reason: NoMember},
		"of an account that is gone":    {accounts: []org.Account{b}, in: []*membership{in("a", 0)}, reason: NoMember},
		"member":                        {accounts: []org.Account{a}, in: []*membership{in("a", 0)}},
		"saved by an older version":     {accounts: []org.Account{a}, in: []*membership{old}},
		"not asked yet":                 {accounts: []org.Account{a}, in: []*membership{in("a", 2*day)}},
		"silent for a moment":           {accounts: []org.Account{a}, in: []*membership{in("a", time.Minute)}, silent: map[string]bool{"a": true}},
		"silent for two days":           {accounts: []org.Account{a}, in: []*membership{in("a", 2*day)}, silent: map[string]bool{"a": true}, left: 5 * day},
		"silent until the last second":  {accounts: []org.Account{a}, in: []*membership{in("a", 7*day-time.Second)}, silent: map[string]bool{"a": true}, left: time.Second},
		"silent for seven days":         {accounts: []org.Account{a}, in: []*membership{in("a", 7*day)}, silent: map[string]bool{"a": true}, reason: Offline},
		"seven days, and not asked yet": {accounts: []org.Account{a}, in: []*membership{in("a", 7*day)}, reason: Offline},
		"one of two servers is silent":  {accounts: []org.Account{a, b}, in: []*membership{in("a", 8*day), in("b", 0)}, silent: map[string]bool{"a": true}},
		"silent, and signed out there":  {accounts: []org.Account{out, b}, in: []*membership{in("a", 0), in("b", 8*day)}, silent: map[string]bool{"b": true}, reason: Offline},
	} {
		s := New(Config{Refuse: func() error { return nil }, Now: func() time.Time { return now }})
		s.loaded, s.membershipsLoaded, s.accounts, s.memberships, s.silent = true, true, c.accounts, c.in, c.silent
		got := s.Lock()
		if got.Locked != (c.reason != "") || got.Reason != c.reason || (got.Until != nil) != (c.left != 0) || got.Until != nil && got.Until.Sub(now) != c.left {
			t.Errorf("%s: %+v", name, got)
		}
	}
	s := New(Config{Refuse: func() error { return errors.New("started by an agent") }})
	if got := s.Lock(); !got.Locked || got.Reason != Refused || got.Problem != "started by an agent" {
		t.Errorf("refused: %+v", got)
	}
}

// TestLockFollowsServer has a server that goes away, comes back, and removes the user.
func TestLockFollowsServer(t *testing.T) {
	s := newServer(t, "a")
	a := newAcme(t, s)
	f := follow(t, s)
	var ahead atomic.Int64
	restart := func() {
		f.stop()
		f.cfg.Now = func() time.Time { return time.Now().Add(time.Duration(ahead.Load())) }
		f.Service = New(f.cfg)
		f.start(t)
	}
	restart()
	if l := f.Lock(); l.Locked || l.Until != nil {
		t.Fatalf("a member: %+v", l)
	}
	a.change(func() { a.down = true })
	ahead.Store(int64(6 * 24 * time.Hour))
	eventually(t, "the warning", func() bool { l := f.Lock(); return !l.Locked && l.Until != nil })
	restart()
	eventually(t, "the warning after a restart", func() bool { l := f.Lock(); return !l.Locked && l.Until != nil })
	ahead.Store(int64(7*24*time.Hour + time.Minute))
	if l := f.Lock(); !l.Locked || l.Reason != Offline {
		t.Fatalf("after seven days: %+v", l)
	}
	restart()
	if l := f.Lock(); !l.Locked {
		t.Fatalf("a restart has opened it: %+v", l)
	}
	a.change(func() { a.down = false })
	eventually(t, "the server again", func() bool { l := f.Lock(); return !l.Locked && l.Until == nil })
	// Each answer counts, also without any change there.
	ahead.Add(int64(6 * 24 * time.Hour))
	time.Sleep(50 * time.Millisecond)
	ahead.Add(int64(6 * 24 * time.Hour))
	eventually(t, "a quiet server", func() bool { return !f.Lock().Locked })

	start := time.Now()
	a.change(func() { a.member = "" })
	eventually(t, "the lock", func() bool { l := f.Lock(); return l.Locked && l.Reason == NoMember })
	t.Log("locked after", time.Since(start))
	if err := f.SignOut(t.Context(), f.account, false); err != nil {
		t.Fatal(err)
	}
	if l := f.Lock(); l.Reason != NoAccount {
		t.Errorf("%+v", l)
	}
}

// TestLockWithoutCertificates is a server after a restore: it gives no certificates until an Owner has looked.
func TestLockWithoutCertificates(t *testing.T) {
	s := newServer(t, "a")
	a := newAcme(t, s)
	a.review = true
	l := newLab(t, s)
	l.cfg.Memberships = l.vault.File("memberships.json")
	f := &following{lab: l}
	l.cfg.Sharing = must(guests.Open(guests.Config{Grants: l.vault.File("grants.json"), Known: l.vault.File("known.json"), Met: l.vault.File("met.json")}))
	f.cfg.Report = func(string, string) api.HostReport { return api.HostReport{} }
	f.Service = New(f.cfg)
	f.start(t)
	must(f.SignIn(t.Context(), s.URL))
	eventually(t, "membership", func() bool { return !f.Lock().Locked })
	if _, _, err := f.Certificate("", "acme", cert.Host); err == nil {
		t.Error("has a certificate")
	}
}

func TestDoor(t *testing.T) {
	var mu sync.Mutex
	now := Lock{Locked: true, Reason: NoAccount}
	d := NewDoor(func() Lock { mu.Lock(); defer mu.Unlock(); return now })
	if !errors.Is(d.Refused(), ErrLocked) {
		t.Fatal("open at the start")
	}
	ctx, stop := context.WithCancel(t.Context())
	got, done := make(chan Lock, 10), make(chan struct{})
	go func() {
		defer close(done)
		d.Run(ctx, func(l Lock) {
			if (d.Refused() != nil) != l.Locked {
				t.Error("Refused says something else than what is applied")
			}
			got <- l
		})
	}()
	if l := <-got; !l.Locked {
		t.Error(l)
	}
	d.Changed() // but nothing is different
	mu.Lock()
	now = Lock{}
	mu.Unlock()
	d.Changed()
	if l := <-got; l.Locked || d.Refused() != nil {
		t.Error(l)
	}
	stop()
	<-done
	if len(got) != 0 {
		t.Error("told twice", <-got)
	}
}

// TestFound is what a new operator does: a code, a name, and they are in.
func TestFound(t *testing.T) {
	s := newServer(t, "a")
	l := newLab(t, s)
	id := must(l.SignIn(t.Context(), s.URL))
	var mu sync.Mutex
	claimed, made, joined, broken := 0, 0, 0, true
	s.more = func(r *http.Request, _ string, body []byte) (any, *api.Error) {
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case api.PathMe:
			return api.Me{Person: api.Person{ID: "1", Email: "rani@example.com"}}, nil
		case api.PathOperator:
			var in api.ClaimRequest
			_ = json.Unmarshal(body, &in)
			if in.Code != "CODE" || claimed > 0 {
				return nil, &api.Error{Code: api.CodeForbidden, Message: "no"}
			}
			claimed++
			return struct{}{}, nil
		case api.PathOperatorOrgs:
			var in api.NewOrganization
			_ = json.Unmarshal(body, &in)
			if in.Name != "Acme" || in.Owner != "rani@example.com" {
				t.Errorf("%+v", in)
			}
			made++
			return api.Invitation{Link: s.URL + api.PathInvite + "#SECRET"}, nil
		case api.PathAccept:
			if broken {
				return nil, &api.Error{Code: api.CodeInternal, Message: "down"}
			}
			joined++
			return api.Accepted{Organization: "acme"}, nil
		}
		return nil, nil
	}
	if _, err := l.Found(t.Context(), id, "WRONG", "Acme"); err == nil || made != 0 {
		t.Fatal("made with a wrong code", err)
	}
	if _, err := l.Found(t.Context(), id, " CODE ", " Acme "); err == nil {
		t.Fatal("joined")
	}
	mu.Lock()
	broken = false
	mu.Unlock()
	out, err := l.Found(t.Context(), id, "", "Acme")
	if err != nil || out.Organization != "acme" || claimed != 1 || made != 1 || joined != 1 {
		t.Error(out, err, claimed, made, joined)
	}
}
