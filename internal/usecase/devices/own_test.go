package devices

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"foxterm/internal/domain/access"
	"foxterm/internal/infra/hostkeys"
)

func newPublic(t *testing.T) ed25519.PublicKey {
	key, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func TestAddOwn(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "remote")
	open := func() *Store {
		s, err := Open(hostkeys.Vault(folder))
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open()
	key, via := newPublic(t), access.Via{Guest: access.Guest{Account: "work", Org: "acme", Member: "rani"}, Device: "d1"}
	d, fresh, err := s.AddOwn(key, "laptop", via)
	if err != nil || !fresh || d.Via == nil || d.Role != access.Owner {
		t.Fatal(d, fresh, err)
	}
	if _, fresh, err := s.AddOwn(key, "laptop", via); err != nil || fresh {
		t.Error("new again:", fresh, err)
	}
	long := strings.Repeat("a", 64)
	for _, name := range []string{"laptop", "", long, long} {
		if _, _, err := s.AddOwn(newPublic(t), name, access.Via{Guest: via.Guest, Device: "other" + name}); err != nil {
			t.Error(name, err)
		}
	}
	names := map[string]bool{}
	for _, d := range s.Devices() {
		if names[d.Name] || d.Name != access.CleanName(d.Name) || d.Name == "" {
			t.Errorf("name %q", d.Name)
		}
		names[d.Name] = true
	}
	if !names["laptop (2)"] {
		t.Error(names)
	}

	if err := s.Remove(d.ID); err != nil {
		t.Fatal(err)
	}
	s = open() // also after a restart
	if _, _, err := s.AddOwn(key, "laptop", access.Via{Device: "d2"}); !errors.Is(err, ErrBlocked) {
		t.Error("the same key is back:", err)
	}
	if _, _, err := s.AddOwn(newPublic(t), "laptop", via); !errors.Is(err, ErrBlocked) {
		t.Error("the same computer is back with another key:", err)
	}
	// Approving it with a code is as good as allowing it again.
	if _, err := s.Add(key, "laptop"); err != nil || len(s.Blocked()) != 0 {
		t.Error(err, s.Blocked())
	}
}

func TestExpelCountsWithAFullDisk(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "remote")
	s, err := Open(hostkeys.Vault(folder))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Add(newPublic(t), "paired"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.AddOwn(newPublic(t), "own", access.Via{Device: "d"}); err != nil {
		t.Fatal(err)
	}
	if os.Getuid() != 0 {
		if err := os.Chmod(folder, 0o500); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(folder, 0o700)
	}
	if out := s.Expel(func(access.Via) bool { return true }); len(out) != 1 || out[0].Name != "own" {
		t.Error(out)
	}
	if list := s.Devices(); len(list) != 1 || list[0].Name != "paired" {
		t.Error(list)
	}
}

func TestCorruptBlockedList(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "remote")
	if _, err := Open(hostkeys.Vault(folder)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "blocked.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(hostkeys.Vault(folder)); err == nil {
		t.Error("removed computers could be back")
	}
}

// A computer that was approved with a code can sign in with another key later, so its organization is remembered too.
func TestRemovedApprovedDeviceStaysOut(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "remote")
	s, err := Open(hostkeys.Vault(folder))
	if err != nil {
		t.Fatal(err)
	}
	key := newPublic(t)
	d, err := s.Add(key, "laptop")
	if err != nil {
		t.Fatal(err)
	}
	via := access.Via{Guest: access.Guest{Account: "work", Org: "acme", Member: "rani"}, Device: "d1"}
	if got, fresh, err := s.AddOwn(key, "x", via); err != nil || fresh || got.Via != nil || got.Seen != "d1" {
		t.Fatal(got, fresh, err)
	}
	if out := s.Expel(func(access.Via) bool { return true }); len(out) != 0 {
		t.Error("the organization removes what was approved here")
	}
	// It is there once more with another key, which goes with it.
	if _, _, err := s.AddOwn(newPublic(t), "x", via); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove(d.ID); err != nil || len(s.Devices()) != 0 || len(s.Blocked()) != 2 {
		t.Fatal(err, s.Devices(), s.Blocked())
	}
	via.Account = "signed in again" // which is another account for this computer
	if _, _, err := s.AddOwn(newPublic(t), "x", via); !errors.Is(err, ErrBlocked) {
		t.Error("it is back:", err)
	}
	if err := s.Unblock(d.ID); err != nil || len(s.Blocked()) != 0 {
		t.Error(err, s.Blocked())
	}
	if _, _, err := s.AddOwn(newPublic(t), "x", via); err != nil {
		t.Error(err)
	}
}

func TestDevicesRemovedByAnOlderVersion(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "remote")
	open := func() *Store {
		s, err := Open(hostkeys.Vault(folder))
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open()
	gone, stays := newPublic(t), newPublic(t)
	if _, err := s.Add(stays, "stays"); err != nil {
		t.Fatal(err)
	}
	for _, e := range []access.Event{
		{Event: "connect", Result: "ok", Person: "owner", Device: "gone", DeviceID: access.DeviceID(gone)},
		{Event: "remove-device", Result: "ok", Person: "owner", Device: "gone", DeviceID: access.DeviceID(gone)},
		{Event: "connect", Result: "ok", Person: "owner", Device: "stays", DeviceID: access.DeviceID(stays)},
		{Event: "connect", Result: "ok", Person: "Budi", DeviceID: "guest", Guest: &access.Guest{}},
		{Event: "connect", Result: "refused", DeviceID: "stranger"},
	} {
		s.Log.Add(e)
	}
	if err := os.Remove(filepath.Join(folder, "blocked.json")); err != nil {
		t.Fatal(err)
	}
	s = open()
	if list := s.Blocked(); len(list) != 1 || list[0].Name != "gone" {
		t.Fatalf("%+v", list)
	}
	if _, _, err := s.AddOwn(gone, "gone", access.Via{Device: "d"}); !errors.Is(err, ErrBlocked) {
		t.Error("it is back:", err)
	}
	// Only once: what the owner allows later stays allowed.
	if err := s.Unblock(access.DeviceID(gone)); err != nil || len(open().Blocked()) != 0 {
		t.Error("blocked again", err)
	}
}

func TestOwnComputersHaveALimit(t *testing.T) {
	s, err := Open(hostkeys.Vault(filepath.Join(t.TempDir(), "remote")))
	if err != nil {
		t.Fatal(err)
	}
	for n := range maxOwn + 1 {
		if _, _, err = s.AddOwn(newPublic(t), "x", access.Via{Device: fmt.Sprint(n)}); (err != nil) != (n == maxOwn) {
			t.Fatal(n, err)
		}
	}
	if !errors.Is(err, ErrTooMany) {
		t.Error(err)
	}
}
