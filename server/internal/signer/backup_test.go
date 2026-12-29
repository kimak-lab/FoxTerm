package signer

import (
	"bytes"
	"crypto/rand"
	"testing"
	"time"
)

func TestBackupKeys(t *testing.T) {
	dir := t.TempDir()
	keys, err := OpenKeys(dir, secret)
	if err != nil {
		t.Fatal(err)
	}
	orgs := []string{rand.Text(), rand.Text()}
	for _, o := range orgs {
		if _, err := keys.Create(o, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	var b bytes.Buffer
	if err := BackupKeys(dir, secret, &b); err != nil {
		t.Fatal(err)
	}
	if err := BackupKeys(dir, secret+"x", &bytes.Buffer{}); err == nil {
		t.Error("a backup with a wrong secret")
	}
	next := t.TempDir()
	for name, x := range map[string][]byte{"half": b.Bytes()[:b.Len()/2], "without its end": b.Bytes()[:b.Len()-4], "nothing": nil} {
		if _, err := RestoreKeys(next, secret, bytes.NewReader(x)); err == nil {
			t.Errorf("%s: restored", name)
		}
	}
	if _, err := RestoreKeys(next, secret+"x", bytes.NewReader(b.Bytes())); err == nil {
		t.Error("restored with another secret")
	}
	for range 2 { // again does no harm
		if n, err := RestoreKeys(next, secret, bytes.NewReader(b.Bytes())); err != nil || n != 2 {
			t.Fatal(n, err)
		}
	}
	restored, err := OpenKeys(next, secret)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range orgs {
		x, err := keys.open(o)
		y, err2 := restored.open(o)
		if err != nil || err2 != nil || !x.key.Equal(y.key) {
			t.Error(err, err2)
		}
	}
	// Another key for the same organization is never replaced.
	other := t.TempDir()
	k, _ := OpenKeys(other, secret)
	if _, err := k.Create(orgs[0], time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := RestoreKeys(other, secret, bytes.NewReader(b.Bytes())); err == nil {
		t.Error("replaced a key")
	}
}
