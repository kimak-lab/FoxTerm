package guests

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"foxterm/protocol/cert"
	"foxterm/protocol/revocation"
)

func TestInternet(t *testing.T) {
	folder := t.TempDir()
	s := open(t, folder)
	acme := newTeam("acme")
	place := Place{"work", "acme"}
	if s.SetInternet(place, true) == nil {
		t.Error("on for an organization that is not known")
	}
	check(t, s.Learn("work", "acme", acme.root.Raw, nil, acme.list(1, 1, nil)))
	v := must(s.Identify("acme", acme.cert("budi", 1, device(), cert.Client, time.Now().Add(time.Hour)), cert.Client))
	if _, err := s.MayRelay(v); !errors.Is(err, ErrNoInternet) {
		t.Error("on by itself:", err)
	}
	check(t, s.SetInternet(place, true))
	if len(s.OnInternet()) != 0 {
		t.Error("a relay without a share")
	}
	check(t, s.Give(shop("work", "acme", "budi")))
	if got := s.OnInternet(); len(got) != 1 || got[0] != place {
		t.Error(got)
	}
	if ok, err := s.MayRelay(v); ok || err != nil {
		t.Error("let in without the owner:", ok, err)
	}
	check(t, s.Approve(v, "Budi", "laptop"))

	// It survives a restart, and is only for this device of this member in this account.
	s = open(t, folder)
	if ok, err := s.MayRelay(v); !ok || err != nil {
		t.Error(ok, err)
	}
	for name, change := range map[string]func(*Visitor){
		"another device":  func(v *Visitor) { v.Device = "other" },
		"another member":  func(v *Visitor) { v.Member = "sari" },
		"another account": func(v *Visitor) { v.Account = "home" },
	} {
		o := v
		change(&o)
		if ok, _ := s.MayRelay(o); ok {
			t.Error(name)
		}
	}
	if !s.Direct(place) {
		t.Error("it stays on the relay by itself")
	}
	check(t, s.SetDirect(place, false))
	if s = open(t, folder); s.Direct(place) || !s.Direct(Place{"home", "acme"}) {
		t.Errorf("%+v", s.internet)
	}
	check(t, s.SetDirect(place, true))
	if s = open(t, folder); !s.Direct(place) {
		t.Errorf("%+v", s.internet)
	}
	check(t, s.Disapprove(v.Guest, v.Device))
	if ok, _ := open(t, folder).MayRelay(v); ok {
		t.Error("it comes back")
	}

	// Whoever has left is not in the list anymore.
	check(t, s.Approve(v, "Budi", "laptop"))
	if len(s.Approvals(place)) != 1 {
		t.Error(s.Approvals(place))
	}
	check(t, s.Learn("work", "acme", acme.root.Raw, nil, acme.list(1, 2, map[string]int64{"budi": revocation.All})))
	if len(s.Approvals(place)) != 0 {
		t.Error(s.Approvals(place))
	}

	// Signing out ends all of it.
	check(t, s.Forget("work"))
	if s = open(t, folder); s.Internet(place) || len(s.internet.Approved) != 0 {
		t.Errorf("%+v", s.internet)
	}
	check(t, os.WriteFile(filepath.Join(folder, "internet.json"), []byte("{"), 0o600))
	if _, err := Open(files(folder, time.Now)); err == nil {
		t.Error("a list that cannot be read counts as one")
	}
}
