package cert

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"
)

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func newKey() ed25519.PrivateKey {
	_, k, err := ed25519.GenerateKey(nil)
	return must(k, err)
}

func pub(k ed25519.PrivateKey) ed25519.PublicKey { return k.Public().(ed25519.PublicKey) }

var rani = Identity{Org: "a", Member: "rani", Generation: 3, Groups: []string{"backend", "ops"}}

func TestVerify(t *testing.T) {
	now := time.Now()
	from, until := now.Add(-time.Minute), now.Add(24*time.Hour)
	aKey, bKey, fakeKey, device := newKey(), newKey(), newKey(), newKey()
	a := must(NewRoot("a", aKey, now.AddDate(0, -1, 0)))
	b := must(NewRoot("b", bKey, now.AddDate(0, -1, 0)))
	fake := must(NewRoot("a", fakeKey, now))

	unsorted := rani
	unsorted.Groups = []string{"ops", "backend"}
	good := must(Issue(a, aKey, pub(device), unsorted, Client, from, until))
	// change signs a template with the key of the organization after fn has changed it.
	change := func(fn func(*x509.Certificate)) *x509.Certificate {
		x := must(template(rani, Client, from, until))
		fn(x)
		return must(sign(x, a, pub(device), aKey))
	}
	claims := func(v any) *x509.Certificate {
		return change(func(x *x509.Certificate) { x.ExtraExtensions[0].Value = must(asn1.Marshal(v)) })
	}
	type later struct {
		Version     int
		Org, Member string `asn1:"utf8"`
		Generation  int64
		Groups      []string `asn1:"set"`
		More        string   `asn1:"utf8"`
	}
	for name, x := range map[string]*x509.Certificate{"good": good, "with a later field": claims(later{1, "a", "rani", 3, rani.Groups, "x"})} {
		if id, err := Verify([]*x509.Certificate{x}, a, Client, now); err != nil || !reflect.DeepEqual(id, rani) {
			t.Error(name, id, err)
		}
	}

	ec := must(ecdsa.GenerateKey(elliptic.P256(), rand.Reader))
	t256 := must(template(rani, Client, from, until))
	t256.SerialNumber = must(serial())
	otherKind := must(x509.ParseCertificate(must(x509.CreateCertificate(rand.Reader, t256, a, ec.Public(), aKey))))
	byDevice := must(sign(must(template(rani, Client, from, until)), good, pub(newKey()), device))
	self := must(template(rani, Client, from, until))
	ofB := rani
	ofB.Org = "b"

	type list = []*x509.Certificate
	for name, c := range map[string]struct {
		shown list
		want  error
	}{
		"expired":               {list{must(Issue(a, aKey, pub(device), rani, Client, now.Add(-48*time.Hour), now.Add(-time.Hour)))}, ErrClock},
		"not yet valid":         {list{must(Issue(a, aKey, pub(device), rani, Client, now.Add(time.Hour), until))}, ErrClock},
		"other organization":    {list{must(Issue(b, bKey, pub(device), ofB, Client, from, until))}, ErrOrg},
		"b says a":              {list{must(sign(must(template(rani, Client, from, until)), b, pub(device), bKey))}, ErrInvalid},
		"a says b":              {list{must(sign(must(template(ofB, Client, from, until)), a, pub(device), aKey))}, ErrOrg},
		"forged organization":   {list{must(Issue(fake, fakeKey, pub(device), rani, Client, from, until))}, ErrInvalid},
		"signed by itself":      {list{must(sign(self, self, pub(device), device))}, ErrInvalid},
		"signed by a device":    {list{byDevice}, ErrInvalid},
		"with its device":       {list{byDevice, good}, ErrInvalid},
		"organization added":    {list{good, a}, ErrInvalid},
		"forged one added":      {list{good, fake}, ErrInvalid},
		"the organization":      {list{a}, ErrInvalid},
		"host as client":        {list{must(Issue(a, aKey, pub(device), rani, Host, from, until))}, ErrInvalid},
		"both sides":            {list{change(func(x *x509.Certificate) { x.ExtKeyUsage = append(x.ExtKeyUsage, x509.ExtKeyUsageServerAuth) })}, ErrInvalid},
		"any side":              {list{change(func(x *x509.Certificate) { x.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageAny} })}, ErrInvalid},
		"no side":               {list{change(func(x *x509.Certificate) { x.ExtKeyUsage = nil })}, ErrInvalid},
		"a side of its own too": {list{change(func(x *x509.Certificate) { x.UnknownExtKeyUsage = []asn1.ObjectIdentifier{{1, 2, 3}} })}, ErrInvalid},
		"may sign":              {list{change(func(x *x509.Certificate) { x.IsCA, x.KeyUsage = true, x509.KeyUsageCertSign })}, ErrInvalid},
		"no identity":           {list{change(func(x *x509.Certificate) { x.ExtraExtensions = nil })}, ErrInvalid},
		"no member":             {list{claims(encoded{1, "a", "", 3, nil})}, ErrInvalid},
		"no organization":       {list{claims(encoded{1, "", "rani", 3, nil})}, ErrInvalid},
		"no generation":         {list{claims(encoded{1, "a", "rani", 0, nil})}, ErrInvalid},
		"other version":         {list{claims(encoded{2, "a", "rani", 3, nil})}, ErrInvalid},
		"more after it":         {list{change(func(x *x509.Certificate) { x.ExtraExtensions[0].Value = append(x.ExtraExtensions[0].Value, 5, 0) })}, ErrInvalid},
		"unknown critical": {list{change(func(x *x509.Certificate) {
			x.ExtraExtensions = append(x.ExtraExtensions, pkix.Extension{Id: asn1.ObjectIdentifier{1, 2, 3, 4}, Critical: true, Value: []byte{5, 0}})
		})}, ErrInvalid},
		"other kind of key": {list{otherKind}, ErrInvalid},
		"nothing":           {nil, ErrInvalid},
	} {
		if id, err := Verify(c.shown, a, Client, now); !errors.Is(err, c.want) {
			t.Errorf("%s: %+v, %v", name, id, err)
		}
	}
	twice := must(template(rani, Client, from, until))
	twice.ExtraExtensions = append(twice.ExtraExtensions, twice.ExtraExtensions[0])
	if _, err := sign(twice, a, pub(device), aKey); err == nil {
		t.Error("crypto/x509 reads two identities now, and identity takes the first")
	}
	// Each changed byte breaks it.
	for i := range good.Raw {
		raw := append([]byte{}, good.Raw...)
		raw[i] ^= 1
		if x, err := x509.ParseCertificate(raw); err == nil {
			if id, err := Verify([]*x509.Certificate{x}, a, Client, now); err == nil {
				t.Errorf("byte %d changed: %+v", i, id)
			}
		}
	}
}

func TestClock(t *testing.T) {
	now := time.Now()
	key := newKey()
	root := must(NewRoot("a", key, now))
	x := must(Issue(root, key, pub(newKey()), rani, Host, now, now.Add(24*time.Hour)))
	for _, c := range []struct {
		at time.Duration
		ok bool
	}{{-4 * time.Minute, true}, {-6 * time.Minute, false}, {24*time.Hour + 4*time.Minute, true}, {24*time.Hour + 6*time.Minute, false}} {
		if _, err := Verify([]*x509.Certificate{x}, root, Host, now.Add(c.at)); (err == nil) != c.ok || !c.ok && !errors.Is(err, ErrClock) {
			t.Errorf("%v: %v", c.at, err)
		}
	}
}

// Connections share the certificate that they check.
func TestVerifyAtOnce(t *testing.T) {
	now := time.Now()
	key := newKey()
	root := must(NewRoot("a", key, now))
	shown := []*x509.Certificate{must(Issue(root, key, pub(newKey()), rani, Client, now, now.Add(time.Hour)))}
	var all sync.WaitGroup
	for range 8 {
		all.Go(func() {
			if _, err := Verify(shown, root, Client, now); err != nil {
				t.Error(err)
			}
		})
	}
	all.Wait()
}

func TestIssueRefuses(t *testing.T) {
	now := time.Now()
	key := newKey()
	root := must(NewRoot("a", key, now))
	for name, c := range map[string]struct {
		id    Identity
		side  Side
		until time.Time
	}{
		"other organization": {Identity{"b", "rani", 1, nil}, Client, now.Add(time.Hour)},
		"no member":          {Identity{"a", "", 1, nil}, Client, now.Add(time.Hour)},
		"no generation":      {Identity{"a", "rani", 0, nil}, Client, now.Add(time.Hour)},
		"no side":            {Identity{"a", "rani", 1, nil}, 0, now.Add(time.Hour)},
		"no time":            {Identity{"a", "rani", 1, nil}, Client, now},
	} {
		if _, err := Issue(root, key, pub(newKey()), c.id, c.side, now, c.until); err == nil {
			t.Errorf("%s: issued", name)
		}
	}
	if _, err := Issue(root, newKey(), pub(newKey()), rani, Client, now, now.Add(time.Hour)); err == nil {
		t.Error("issued with a key that is not the one of the organization")
	}
}

func TestFollow(t *testing.T) {
	now := time.Now()
	oldKey, nextKey, thief, bKey := newKey(), newKey(), newKey(), newKey()
	root, next := must(NewRoot("a", oldKey, now)), must(NewRoot("a", nextKey, now))
	b := must(NewRoot("b", bKey, now))
	statement := must(Endorse(root, oldKey, next, now))
	if err := Follow(root, next, statement, now); err != nil {
		t.Error(err)
	}
	stolen := must(NewRoot("a", thief, now))
	device := must(Issue(root, oldKey, pub(thief), rani, Client, now, now.Add(time.Hour)))
	byB := must(sign(rootTemplate("a", now), b, pub(nextKey), bKey))
	for name, err := range map[string]error{
		"no statement":            Follow(root, next, nil, now),
		"statement of another":    Follow(root, next, byB, now),
		"statement for other key": Follow(root, stolen, statement, now),
		"statement by itself":     Follow(root, stolen, stolen, now),
		"a device":                Follow(root, stolen, device, now),
	} {
		if !errors.Is(err, ErrNewKey) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := Follow(root, next, statement, now.AddDate(rootYears+1, 0, 0)); !errors.Is(err, ErrClock) {
		t.Error("an old statement:", err)
	}
	if _, err := Endorse(root, oldKey, b, now); err == nil {
		t.Error("vouched for another organization")
	}
	x := must(Issue(next, nextKey, pub(newKey()), rani, Client, now, now.Add(time.Hour)))
	if _, err := Verify([]*x509.Certificate{x}, root, Client, now); err == nil {
		t.Error("the old key vouches for certificates of the next one")
	}
}
