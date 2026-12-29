package revocation

import (
	"crypto/ed25519"
	"encoding/json"
	"testing"
)

func TestOpen(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(nil)
	_, other, _ := ed25519.GenerateKey(nil)
	l := List{Org: "a", Epoch: 1, Number: 2, Members: map[string]int64{"rani": 3, "budi": All}, Devices: []string{"stolen"}}
	s, err := Sign(key, l)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Open(pub, "a", s)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		member     string
		generation int64
		device     string
		out        bool
	}{
		{"rani", 3, "laptop", true}, {"rani", 1, "laptop", true}, {"rani", 4, "laptop", false}, {"budi", 1 << 40, "pc", true}, {"budi", All, "pc", true},
		{"sari", 1, "pc", false}, {"sari", 1, "stolen", true}, {"rani", 4, "stolen", true},
	} {
		if got.Revokes(c.member, c.generation, c.device) != c.out {
			t.Errorf("%+v", c)
		}
	}

	sign := func(k ed25519.PrivateKey, body string) Signed {
		return Signed{[]byte(body), ed25519.Sign(k, message([]byte(body)))}
	}
	if _, err := Open(pub, "a", sign(key, `{"org":"a","epoch":1,"number":1,"later":{}}`)); err != nil {
		t.Error("a field of a later version:", err)
	}
	changed := Signed{append([]byte{}, s.Body...), s.Sig}
	changed.Body[len(changed.Body)-3] ^= 1
	for name, c := range map[string]Signed{
		"changed":                   changed,
		"of another":                sign(other, string(s.Body)),
		"other organization":        sign(key, `{"org":"b","epoch":1,"number":1}`),
		"signed for something else": {s.Body, ed25519.Sign(key, s.Body)},
		"no number":                 sign(key, `{"org":"a","epoch":1}`),
		"no epoch":                  sign(key, `{"org":"a","number":1}`),
		"not JSON":                  sign(key, `x`),
		"nothing":                   {},
	} {
		if l, err := Open(pub, "a", c); err == nil {
			t.Errorf("%s: %+v", name, l)
		}
	}
	if _, err := Open(nil, "a", s); err == nil {
		t.Error("without a key")
	}
	if _, err := Sign(key, List{Org: "a", Epoch: 1}); err == nil {
		t.Error("signed a list without a number")
	}
	if b, err := json.Marshal(s); err != nil || json.Unmarshal(b, &changed) != nil {
		t.Error(err)
	} else if _, err := Open(pub, "a", changed); err != nil {
		t.Error("after it was sent:", err)
	}
}

func TestNewer(t *testing.T) {
	old := List{Epoch: 2, Number: 5}
	for _, c := range []struct {
		epoch, number int64
		newer         bool
	}{{2, 6, true}, {2, 5, false}, {2, 4, false}, {3, 1, true}, {1, 99, false}} {
		if (List{Epoch: c.epoch, Number: c.number}).Newer(old) != c.newer {
			t.Errorf("%+v", c)
		}
	}
	if !(List{Epoch: 1, Number: 1}).Newer(List{}) {
		t.Error("the first list is not newer than none")
	}
}
