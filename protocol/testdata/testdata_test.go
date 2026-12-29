// Package testdata checks that this version still accepts what earlier ones have made.
package testdata

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"foxterm/protocol/cert"
	"foxterm/protocol/proof"
	"foxterm/protocol/revocation"
)

var write = flag.String("write", "", "make a new folder of examples. The ones that there are never change")

// at is the time of all examples.
var at = time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)

const (
	address = "https://foxterm.example.com/v1/me"
	token   = "example-token"
)

var identity = cert.Identity{Org: "org-example", Member: "member-example", Generation: 2, Groups: []string{"group-a", "group-b"}}

// key makes the same key each time. It protects nothing.
func key(n byte) ed25519.PrivateKey {
	seed := make([]byte, ed25519.SeedSize)
	seed[0] = n
	return ed25519.NewKeyFromSeed(seed)
}

func TestExamples(t *testing.T) {
	org, next, device := key(1), key(2), key(3)
	devicePub := device.Public().(ed25519.PublicKey)
	if *write != "" {
		if err := os.Mkdir(*write, 0o755); err != nil { // so it never replaces any
			t.Fatal(err)
		}
		save := func(name string, body []byte, err error) {
			if err == nil {
				err = os.WriteFile(filepath.Join(*write, name), body, 0o644)
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		saveCert := func(name string, x *x509.Certificate, err error) *x509.Certificate {
			if err != nil {
				t.Fatal(err)
			}
			save(name, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: x.Raw}), nil)
			return x
		}
		x, err := cert.NewRoot(identity.Org, org, at)
		root := saveCert("root.pem", x, err)
		x, err = cert.Issue(root, org, devicePub, identity, cert.Client, at, at.Add(24*time.Hour))
		saveCert("client.pem", x, err)
		x, err = cert.Issue(root, org, devicePub, identity, cert.Host, at, at.Add(24*time.Hour))
		saveCert("host.pem", x, err)
		x, err = cert.NewRoot(identity.Org, next, at)
		nextRoot := saveCert("next-root.pem", x, err)
		x, err = cert.Endorse(root, org, nextRoot, at)
		saveCert("next-statement.pem", x, err)
		s, err := revocation.Sign(org, revocation.List{Org: identity.Org, Epoch: 1, Number: 7, Members: map[string]int64{identity.Member: 1, "member-out": revocation.All}, Devices: []string{proof.Thumbprint(next.Public().(ed25519.PublicKey))}})
		if err != nil {
			t.Fatal(err)
		}
		body, err := json.Marshal(s)
		save("revocations.json", body, err)
		save("proof.txt", []byte(proof.New(device, "GET", address, token, at)), nil)
	}

	versions, err := filepath.Glob("v*")
	if err != nil || len(versions) == 0 {
		t.Fatal("no examples", err)
	}
	for _, v := range versions {
		t.Run(v, func(t *testing.T) {
			read := func(name string) []byte {
				b, err := os.ReadFile(filepath.Join(v, name))
				if err != nil {
					t.Fatal(err)
				}
				return b
			}
			parse := func(name string) *x509.Certificate {
				b, _ := pem.Decode(read(name))
				x, err := x509.ParseCertificate(b.Bytes)
				if err != nil {
					t.Fatal(name, err)
				}
				return x
			}
			root := parse("root.pem")
			for name, side := range map[string]cert.Side{"client.pem": cert.Client, "host.pem": cert.Host} {
				if id, err := cert.Verify([]*x509.Certificate{parse(name)}, root, side, at); err != nil || !reflect.DeepEqual(id, identity) {
					t.Error(name, id, err)
				}
			}
			if err := cert.Follow(root, parse("next-root.pem"), parse("next-statement.pem"), at); err != nil {
				t.Error(err)
			}
			var s revocation.Signed
			if err := json.Unmarshal(read("revocations.json"), &s); err != nil {
				t.Fatal(err)
			}
			l, err := revocation.Open(root.PublicKey.(ed25519.PublicKey), identity.Org, s)
			if err != nil || l.Number != 7 || !l.Revokes("member-out", 9, "") || !l.Revokes(identity.Member, 1, "") || l.Revokes(identity.Member, 2, "") ||
				!l.Revokes("x", 1, proof.Thumbprint(next.Public().(ed25519.PublicKey))) {
				t.Error(l, err)
			}
			if p, err := proof.Check(string(read("proof.txt")), "GET", address, token, at); err != nil || !devicePub.Equal(p.Key) {
				t.Error(err)
			}
		})
	}
}
