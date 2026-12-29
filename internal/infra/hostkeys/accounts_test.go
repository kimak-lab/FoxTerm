package hostkeys

import (
	"bytes"
	"path/filepath"
	"testing"
)

func TestAccountKeys(t *testing.T) {
	v := Vault(filepath.Join(t.TempDir(), "remote"))
	if _, err := v.AccountKey("a"); err == nil {
		t.Error("a key was made for an account that has none")
	}
	a, err := v.NewAccountKey("a")
	if err != nil {
		t.Fatal(err)
	}
	b, err := v.NewAccountKey("b")
	if err != nil {
		t.Fatal(err)
	}
	device, err := v.DeviceKey()
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(a, b) || bytes.Equal(a, device) {
		t.Error("a key is used twice")
	}
	if again, err := v.AccountKey("a"); err != nil || !bytes.Equal(a, again) {
		t.Error(err)
	}
	for range 2 {
		if err := v.RemoveAccountKey("a"); err != nil {
			t.Error(err)
		}
	}
	if _, err := v.AccountKey("a"); err == nil {
		t.Error("the key is still there")
	}
	for _, id := range []string{"", "../host", "A", "a/b", "a.b"} {
		if _, err := v.NewAccountKey(id); err == nil {
			t.Errorf("%q was taken", id)
		}
	}
}
