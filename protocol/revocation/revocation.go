// Package revocation is the list of who is out before their certificate ends. The server signs it with the key of the
// organization, and hosts keep the newest one.
package revocation

import (
	"crypto"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"math"
	"slices"
)

// All is the generation that revokes a member with all of the certificates that there can be.
const All = math.MaxInt64

// List says who is out. It can only take access away. A new way to say so must come with the fields that older apps know,
// because they ignore the others.
type List struct {
	Org string `json:"org"`
	// Epoch goes up when the server is restored from a backup, because Number goes back then.
	Epoch  int64 `json:"epoch"`
	Number int64 `json:"number"`
	// Members has the last generation of each that is not good any more. The generation of a member goes up when their groups
	// change.
	Members map[string]int64 `json:"members,omitempty"`
	// Devices has the thumbprints of keys, see the package proof.
	Devices []string `json:"devices,omitempty"`
}

// Newer says whether a host that has the list old should take this one.
func (l List) Newer(old List) bool {
	if l.Epoch != old.Epoch {
		return l.Epoch > old.Epoch
	}
	return l.Number > old.Number
}

// Revokes says whether a certificate of this member and device is not good any more.
func (l List) Revokes(member string, generation int64, device string) bool {
	last, ok := l.Members[member]
	return ok && generation <= last || slices.Contains(l.Devices, device)
}

// Signed is a list as it is sent and stored. Body is exactly what was signed.
type Signed struct {
	Body []byte `json:"body"`
	Sig  []byte `json:"sig"`
}

const purpose = "FoxTerm revocation list, version 1\x00"

func message(body []byte) []byte { return append([]byte(purpose), body...) }

// Sign needs the Ed25519 key of the organization. It can be in another process.
func Sign(key crypto.Signer, l List) (Signed, error) {
	if l.Org == "" || l.Epoch < 1 || l.Number < 1 {
		return Signed{}, errors.New("a list needs an organization, an epoch, and a number")
	}
	body, err := json.Marshal(l)
	if err != nil {
		return Signed{}, err
	}
	sig, err := key.Sign(nil, message(body), crypto.Hash(0))
	return Signed{body, sig}, err
}

var ErrInvalid = errors.New("the list of removed members is not signed by this organization")

// Open returns the list if the organization has signed it.
func Open(key ed25519.PublicKey, org string, s Signed) (List, error) {
	var l List
	if len(key) != ed25519.PublicKeySize || !ed25519.Verify(key, message(s.Body), s.Sig) || json.Unmarshal(s.Body, &l) != nil ||
		l.Org != org || l.Epoch < 1 || l.Number < 1 {
		return List{}, ErrInvalid
	}
	return l, nil
}
