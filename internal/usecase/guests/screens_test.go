package guests

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"foxterm/internal/domain/access"
	"foxterm/protocol/revocation"
)

func theScreen(control bool, left time.Duration) access.ScreenGrant {
	return access.ScreenGrant{Guest: access.Guest{Account: "work", Org: "acme", Member: "rani"}, Name: "Rani", Control: control, Expires: time.Now().Add(left)}
}

func TestScreenGrants(t *testing.T) {
	folder := t.TempDir()
	now := time.Now()
	s, acme, v := setup(t, files(folder, func() time.Time { return now }))
	sees := func(watch, control bool) {
		t.Helper()
		if w, c := s.ScreenOf(v); w != watch || c != control {
			t.Errorf("watch %v, control %v", w, c)
		}
	}
	check(t, s.Approve(v, "Rani", "laptop"))
	sees(false, false) // a project is not the screen
	if s.Can(v, "screen-open") == nil {
		t.Error("the screen comes with a project")
	}
	for name, err := range map[string]error{
		"without the name":                     s.GiveScreen(theScreen(true, time.Hour), ""),
		"with another name":                    s.GiveScreen(theScreen(true, time.Hour), "Budi"),
		"for more than a week":                 s.GiveScreen(theScreen(false, 8*24*time.Hour), ""),
		"without an end":                       s.GiveScreen(access.ScreenGrant{Guest: theScreen(false, 0).Guest, Name: "Rani"}, ""),
		"of an organization that is not known": s.GiveScreen(access.ScreenGrant{Guest: access.Guest{Account: "work", Org: "x", Member: "rani"}, Expires: now.Add(time.Hour)}, ""),
	} {
		if err == nil {
			t.Error("given", name)
		}
	}
	check(t, s.GiveScreen(theScreen(true, time.Hour), " rani "))
	sees(true, true)
	check(t, s.Disapprove(v.Guest, v.Device))
	sees(false, false)
	if !s.NeedsApproval(v) {
		t.Error("nobody is asked about the device")
	}
	if full, screen, control := s.Awaits(v); full || !screen || !control {
		t.Error(full, screen, control)
	}
	check(t, s.Approve(v, "Rani", "laptop"))

	// A policy only takes away.
	check(t, s.Tell("work", "acme", access.Policy{MaxRole: access.Proposer}, nil))
	sees(true, false)
	if s.GiveScreen(theScreen(true, time.Hour), "Rani") == nil {
		t.Error("the policy is not kept")
	}
	check(t, s.Tell("work", "acme", access.Policy{NoScreens: true}, nil))
	sees(false, false)
	if list := s.ScreenShares(); len(list) != 1 || !list[0].Over {
		t.Errorf("%+v", list)
	}
	check(t, s.Tell("work", "acme", access.Policy{}, nil))
	sees(true, true)

	// It stays after a restart, but not after its time, and not for somebody who is removed.
	if list := open(t, folder).ScreenShares(); len(list) != 1 || !list[0].Now {
		t.Errorf("%+v", list)
	}
	now = now.Add(61 * time.Minute)
	sees(false, false)
	now = now.Add(-61 * time.Minute)
	check(t, s.Learn("work", "acme", acme.root.Raw, nil, acme.list(1, 9, map[string]int64{"rani": revocation.All})))
	sees(false, false)
	check(t, s.TakeScreen(func(access.ScreenGrant) bool { return true }))
	if len(s.ScreenShares()) != 0 || len(open(t, folder).ScreenShares()) != 0 {
		t.Error("it is still there")
	}
	if err := os.WriteFile(filepath.Join(folder, "screens.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(files(folder, time.Now)); err == nil {
		t.Error("a broken file is read as an empty one")
	}
}

// Signing out ends all of it, also with a full disk.
func TestForgetScreenOnFullDisk(t *testing.T) {
	cfg := files(t.TempDir(), time.Now)
	d := &disk{File: cfg.Grants}
	cfg.Grants = d
	s, _, v := setup(t, cfg)
	check(t, s.Approve(v, "Rani", "laptop"))
	check(t, s.GiveScreen(theScreen(true, time.Hour), "Rani"))
	d.full = true
	if s.Forget("work") == nil {
		t.Error("nobody hears that the disk is full")
	}
	if watch, _ := s.ScreenOf(v); watch || len(s.Grants()) != 0 {
		t.Error("something is still shared")
	}
}

// Who may only watch does that while the user shares, which ends with the app.
func TestWatchingEndsWithTheApp(t *testing.T) {
	folder := t.TempDir()
	s, _, _ := setup(t, files(folder, time.Now))
	check(t, s.GiveScreen(theScreen(false, time.Hour), ""))
	if len(s.ScreenShares()) != 1 || len(open(t, folder).ScreenShares()) != 0 {
		t.Error("it is there after a restart")
	}
}
