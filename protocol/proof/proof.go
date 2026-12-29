// Package proof shows that a request comes from the computer that has a key, so that a stolen token is of no use. This is
// DPoP, RFC 9449, with Ed25519 as the only kind of key.
package proof

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// Header is the name of the HTTP header, and Scheme comes before the token in Authorization.
const (
	Header = "DPoP"
	Scheme = "DPoP"
)

const (
	// Age is how far the clocks of the two computers may differ.
	Age = 5 * time.Minute
	// maxLength is far more than a proof needs. Whoever has not signed in can send one, too.
	maxLength = 4 << 10
)

var (
	ErrInvalid = errors.New("the request does not prove that it comes from this device")
	ErrClock   = errors.New("the time of the request is wrong: check the clock of the computer")
)

// key is a JSON Web Key. The order of the fields is the one for the thumbprint, RFC 7638.
type key struct {
	Curve string `json:"crv"`
	Type  string `json:"kty"`
	X     string `json:"x"`
}

type header struct {
	Type string `json:"typ"`
	Alg  string `json:"alg"`
	Key  key    `json:"jwk"`
}

type claims struct {
	ID     string `json:"jti"`
	Method string `json:"htm"`
	URL    string `json:"htu"`
	Issued int64  `json:"iat"`
	Token  string `json:"ath,omitempty"`
}

// Strict: otherwise one signature could be written in several ways.
var b64 = base64.RawURLEncoding.Strict()

// Hash is how a secret is named where the secret itself must not be, such as the token in a proof.
func Hash(secret string) string {
	h := sha256.Sum256([]byte(secret))
	return b64.EncodeToString(h[:])
}

func jwk(k ed25519.PublicKey) key { return key{"Ed25519", "OKP", b64.EncodeToString(k)} }

// Thumbprint is the name of a device: the one of its key, as in RFC 7638.
func Thumbprint(k ed25519.PublicKey) string {
	body, _ := json.Marshal(jwk(k)) // only text
	return Hash(string(body))
}

// New makes a proof for one request. token is empty before there is one.
func New(k ed25519.PrivateKey, method, url, token string, now time.Time) string {
	c := claims{ID: rand.Text(), Method: method, URL: withoutQuery(url), Issued: now.Unix()}
	if token != "" {
		c.Token = Hash(token)
	}
	h, _ := json.Marshal(header{"dpop+jwt", "EdDSA", jwk(k.Public().(ed25519.PublicKey))})
	b, _ := json.Marshal(c)
	signed := b64.EncodeToString(h) + "." + b64.EncodeToString(b)
	return signed + "." + b64.EncodeToString(ed25519.Sign(k, []byte(signed)))
}

func withoutQuery(url string) string {
	url, _, _ = strings.Cut(url, "#")
	url, _, _ = strings.Cut(url, "?")
	return url
}

// Proof is one that is good. It is good only once: whoever checks it has to remember ID until Until.
type Proof struct {
	Key   ed25519.PublicKey
	ID    string
	Until time.Time
}

// Check says whether proof belongs to this request. url is the one that the server has for itself, never one from the
// request, because a proxy or an attacker can choose that.
func Check(proof, method, url, token string, now time.Time) (Proof, error) {
	if len(proof) > maxLength {
		return Proof{}, ErrInvalid
	}
	parts := strings.Split(proof, ".")
	if len(parts) != 3 {
		return Proof{}, ErrInvalid
	}
	var h header
	var c claims
	if decode(parts[0], &h) != nil || decode(parts[1], &c) != nil || h.Type != "dpop+jwt" || h.Alg != "EdDSA" || h.Key.Type != "OKP" || h.Key.Curve != "Ed25519" {
		return Proof{}, ErrInvalid
	}
	k, err := b64.DecodeString(h.Key.X)
	if err != nil || len(k) != ed25519.PublicKeySize { // Verify panics with another length
		return Proof{}, ErrInvalid
	}
	sig, err := b64.DecodeString(parts[2])
	if err != nil || !ed25519.Verify(k, []byte(parts[0]+"."+parts[1]), sig) {
		return Proof{}, ErrInvalid
	}
	want := ""
	if token != "" {
		want = Hash(token)
	}
	if c.Method != method || c.URL != withoutQuery(url) || c.Token != want || len(c.ID) < 16 || len(c.ID) > 128 {
		return Proof{}, ErrInvalid
	}
	issued := time.Unix(c.Issued, 0)
	if issued.Before(now.Add(-Age)) || issued.After(now.Add(Age)) {
		return Proof{}, ErrClock
	}
	return Proof{Key: k, ID: c.ID, Until: issued.Add(Age)}, nil
}

func decode(part string, v any) error {
	body, err := b64.DecodeString(part)
	if err != nil {
		return err
	}
	return json.Unmarshal(body, v)
}
