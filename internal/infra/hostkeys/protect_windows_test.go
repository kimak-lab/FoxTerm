package hostkeys

import (
	"bytes"
	"crypto/ed25519"
	"path/filepath"
	"regexp"
	"testing"

	"foxterm/internal/domain/access"
	"foxterm/internal/usecase/devices"
	"golang.org/x/sys/windows"
)

func TestOnlyTheOwnerCanRead(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "remote")
	s, err := devices.Open(Vault(folder))
	if err != nil {
		t.Fatal(err)
	}
	key, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Add(key, "Laptop"); err != nil {
		t.Fatal(err)
	}
	s.Log.Add(access.Event{Event: "x"})
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{folder, filepath.Join(folder, hostKeyFile), filepath.Join(folder, devicesFile), filepath.Join(folder, logFile)} {
		sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
		if err != nil {
			t.Fatal(err)
		}
		entries := regexp.MustCompile(`\((\w+);[^)]*;([^;)]+)\)`).FindAllStringSubmatch(sd.String(), -1)
		if len(entries) != 2 {
			t.Errorf("%s: %s", path, sd)
		}
		for _, e := range entries {
			// The text form can have a short name for the user, such as LA for the administrator.
			sid, err := windows.StringToSid(e[2])
			if e[1] != "A" || err == nil && !sid.Equals(user.User.Sid) && !sid.IsWellKnown(windows.WinLocalSystemSid) {
				t.Errorf("%s: %s", path, sd)
			}
		}
	}
}

func TestSeal(t *testing.T) {
	key := []byte("a private key")
	sealed, err := seal(key)
	if err != nil || bytes.Contains(sealed, key) {
		t.Fatal("the key can be read", err)
	}
	if got, err := unseal(sealed); err != nil || !bytes.Equal(got, key) {
		t.Fatal(got, err)
	}
	sealed[len(sealed)/2] ^= 1
	if _, err := unseal(sealed); err == nil {
		t.Error("a changed key was accepted")
	}
}
