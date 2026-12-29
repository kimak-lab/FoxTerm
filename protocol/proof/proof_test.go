package proof

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

const at = "https://foxterm.example.com/v1/me"

func newKey(t *testing.T) ed25519.PrivateKey {
	_, k, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// The example of RFC 8037, appendix A.3.
func TestThumbprint(t *testing.T) {
	k, err := b64.DecodeString("11qYAYKxCrfVS_7TyWQHOg7hcvPapiMlrwIaaPcHURo")
	if got := Thumbprint(k); err != nil || got != "kPrK_qmxVWaYVA9wwBF6Iuo3vVzz7TxHCTwXBygrS4k" {
		t.Error(got, err)
	}
}

// signed makes a proof with any contents, really signed by k.
func signed(k ed25519.PrivateKey, h, c any) string {
	x, _ := json.Marshal(h)
	y, _ := json.Marshal(c)
	s := b64.EncodeToString(x) + "." + b64.EncodeToString(y)
	return s + "." + b64.EncodeToString(ed25519.Sign(k, []byte(s)))
}

func TestCheck(t *testing.T) {
	k, now := newKey(t), time.Now()
	x := b64.EncodeToString(k.Public().(ed25519.PublicKey))
	head := func(change ...any) map[string]any {
		h := map[string]any{"typ": "dpop+jwt", "alg": "EdDSA", "jwk": map[string]any{"kty": "OKP", "crv": "Ed25519", "x": x, "kid": "more"}, "more": 1}
		for i := 0; i < len(change); i += 2 {
			h[change[i].(string)] = change[i+1]
		}
		return h
	}
	body := func(change ...any) map[string]any {
		c := map[string]any{"jti": "0123456789abcdef", "htm": "GET", "htu": at, "iat": now.Unix(), "ath": Hash("token"), "nonce": "more"}
		for i := 0; i < len(change); i += 2 {
			c[change[i].(string)] = change[i+1]
		}
		return c
	}
	jwk := func(kty, crv, x string) map[string]any { return map[string]any{"kty": kty, "crv": crv, "x": x} }
	good := New(k, "GET", at+"?secret=1#x", "token", now)
	other := b64.EncodeToString(newKey(t).Public().(ed25519.PublicKey))
	parts := strings.Split(good, ".")

	for name, p := range map[string]string{"ours": good, "with fields that we do not know": signed(k, head(), body())} {
		got, err := Check(p, "GET", at+"?other=2", "token", now)
		if err != nil || !k.Public().(ed25519.PublicKey).Equal(got.Key) || got.ID == "" || !got.Until.After(now) {
			t.Error(name, got, err)
		}
	}
	if strings.Contains(good, "secret") {
		t.Error("the proof has the query")
	}
	if _, err := Check(New(k, "POST", at, "", now), "POST", at, "", now); err != nil {
		t.Error("before there is a token:", err)
	}
	for name, c := range map[string]struct {
		proof string
		want  error
	}{
		"other method":        {signed(k, head(), body("htm", "POST")), ErrInvalid},
		"other address":       {signed(k, head(), body("htu", at+"/x")), ErrInvalid},
		"other server":        {signed(k, head(), body("htu", "https://evil.example.com/v1/me")), ErrInvalid},
		"other token":         {New(k, "GET", at, "token2", now), ErrInvalid},
		"no token":            {New(k, "GET", at, "", now), ErrInvalid},
		"old":                 {New(k, "GET", at, "token", now.Add(-Age-time.Minute)), ErrClock},
		"from the future":     {New(k, "GET", at, "token", now.Add(Age+time.Minute)), ErrClock},
		"no time":             {signed(k, head(), body("iat", nil)), ErrClock},
		"short ID":            {signed(k, head(), body("jti", "1")), ErrInvalid},
		"long ID":             {signed(k, head(), body("jti", strings.Repeat("1", 200))), ErrInvalid},
		"no signature":        {parts[0] + "." + parts[1] + ".", ErrInvalid},
		"two parts":           {parts[0] + "." + parts[1], ErrInvalid},
		"four parts":          {good + ".x", ErrInvalid},
		"padded":              {good + "=", ErrInvalid},
		"signed by another":   {signed(newKey(t), head(), body()), ErrInvalid},
		"key of another":      {signed(k, head("jwk", jwk("OKP", "Ed25519", other)), body()), ErrInvalid},
		"short key":           {signed(k, head("jwk", jwk("OKP", "Ed25519", "AAAA")), body()), ErrInvalid},
		"no key":              {signed(k, head("jwk", nil), body()), ErrInvalid},
		"other curve":         {signed(k, head("jwk", jwk("OKP", "X25519", x)), body()), ErrInvalid},
		"other kind of key":   {signed(k, head("jwk", jwk("EC", "Ed25519", x)), body()), ErrInvalid},
		"alg none":            {signed(k, head("alg", "none"), body()), ErrInvalid},
		"other kind of token": {signed(k, head("typ", "JWT"), body()), ErrInvalid},
		"type is a number":    {signed(k, head("typ", 1), body()), ErrInvalid},
		"not JSON":            {b64.EncodeToString([]byte("x")) + "." + parts[1] + "." + parts[2], ErrInvalid},
		"empty":               {"", ErrInvalid},
		"huge":                {strings.Repeat("A", 1<<20), ErrInvalid},
	} {
		if _, err := Check(c.proof, "GET", at, "token", now); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func FuzzCheck(f *testing.F) {
	k := ed25519.NewKeyFromSeed(make([]byte, 32))
	now := time.Unix(1800000000, 0)
	f.Add(New(k, "GET", at, "token", now))
	f.Add(signed(k, header{"dpop+jwt", "EdDSA", key{"Ed25519", "OKP", ""}}, claims{}))
	f.Fuzz(func(t *testing.T, p string) { _, _ = Check(p, "GET", at, "token", now) }) // must not panic
}
