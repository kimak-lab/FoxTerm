// Package cert has the certificates of an organization. Each says which member a key belongs to. It gives no rights: those
// are only on the host.
package cert

import (
	"bytes"
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"errors"
	"math/big"
	"slices"
	"time"
)

// Side is what a certificate is good for. A computer that is both has two.
type Side int

const (
	Client Side = iota + 1
	Host
)

func (s Side) usage() x509.ExtKeyUsage {
	if s == Host {
		return x509.ExtKeyUsageServerAuth
	}
	return x509.ExtKeyUsageClientAuth
}

// Identity is what the organization says about a key. The device is the key itself: a second name for it could differ.
type Identity struct {
	Org, Member string
	// Generation goes up when the groups change, see the package revocation.
	Generation int64
	// Groups are sorted: a set has no order of its own.
	Groups []string
}

// identityOID is where the identity is in a certificate.
//
// 99999 is not ours: FoxTerm needs a Private Enterprise Number of IANA before any release uses these certificates.
var identityOID = asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 99999, 1, 1}

const version = 1

// encoded can get more fields at the end: older versions ignore those.
type encoded struct {
	Version    int
	Org        string `asn1:"utf8"`
	Member     string `asn1:"utf8"`
	Generation int64
	Groups     []string `asn1:"set"`
}

const (
	// Tolerance is how far the clocks of two computers may differ.
	Tolerance = 5 * time.Minute
	rootYears = 20
)

var (
	ErrClock   = errors.New("the certificate is not valid at this time: check the clock of the computer")
	ErrOrg     = errors.New("the certificate is of another organization")
	ErrInvalid = errors.New("this is not a certificate of a device of the organization")
	ErrNewKey  = errors.New("the organization has a new key that its old one does not vouch for")
)

func serial() (*big.Int, error) { return rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127)) }

func sign(t, parent *x509.Certificate, key ed25519.PublicKey, by crypto.Signer) (*x509.Certificate, error) {
	if _, ok := by.Public().(ed25519.PublicKey); !ok {
		return nil, errors.New("only Ed25519 keys sign")
	}
	if t.SerialNumber == nil {
		n, err := serial()
		if err != nil {
			return nil, err
		}
		t.SerialNumber = n
	}
	der, err := x509.CreateCertificate(rand.Reader, t, parent, key, by)
	if err != nil {
		return nil, err
	}
	return x509.ParseCertificate(der)
}

func rootTemplate(org string, now time.Time) *x509.Certificate {
	return &x509.Certificate{
		Subject: pkix.Name{CommonName: org}, NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(rootYears, 0, 0),
		IsCA: true, BasicConstraintsValid: true, MaxPathLenZero: true, KeyUsage: x509.KeyUsageCertSign,
	}
}

// NewRoot makes the certificate of the organization itself, which all others are checked with.
func NewRoot(org string, key crypto.Signer, now time.Time) (*x509.Certificate, error) {
	pub, ok := key.Public().(ed25519.PublicKey)
	if !ok || org == "" {
		return nil, errors.New("an organization needs an ID and an Ed25519 key")
	}
	t := rootTemplate(org, now)
	return sign(t, t, pub, key)
}

func template(id Identity, side Side, from, until time.Time) (*x509.Certificate, error) {
	if id.Org == "" || id.Member == "" || id.Generation < 1 || side != Client && side != Host || !until.After(from) {
		return nil, errors.New("a certificate needs an organization, a member, a generation, a side, and a time")
	}
	value, err := asn1.Marshal(encoded{version, id.Org, id.Member, id.Generation, id.Groups})
	if err != nil {
		return nil, err
	}
	return &x509.Certificate{
		NotBefore: from, NotAfter: until, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{side.usage()},
		// Critical: other software that is asked about such a certificate must not take it for an ordinary one.
		ExtraExtensions: []pkix.Extension{{Id: identityOID, Critical: true, Value: value}},
	}, nil
}

// Issue makes the certificate of a device.
func Issue(root *x509.Certificate, by crypto.Signer, device ed25519.PublicKey, id Identity, side Side, from, until time.Time) (*x509.Certificate, error) {
	if id.Org != root.Subject.CommonName {
		return nil, ErrOrg
	}
	t, err := template(id, side, from, until)
	if err != nil {
		return nil, err
	}
	return sign(t, root, device, by)
}

// Verify checks what the other computer has shown in the handshake, in which TLS has made sure that it has the key. side
// is the one of the other computer.
func Verify(shown []*x509.Certificate, root *x509.Certificate, side Side, now time.Time) (Identity, error) {
	// There is nothing between an organization and a device. Whoever sends more than one certificate wants something else.
	if len(shown) != 1 {
		return Identity{}, ErrInvalid
	}
	// crypto/x509 writes into what it checks, and connections may share it.
	leaf := *shown[0]
	if _, ok := leaf.PublicKey.(ed25519.PublicKey); !ok || leaf.IsCA {
		return Identity{}, ErrInvalid
	}
	id, err := identity(&leaf)
	if err != nil {
		return Identity{}, err
	}
	if id.Org != root.Subject.CommonName {
		return Identity{}, ErrOrg
	}
	// crypto/x509 has no tolerance, and names only one of several problems. So it gets a time at which both certificates
	// are valid, and the real one is checked below.
	at := leaf.NotBefore
	if at.Before(root.NotBefore) {
		at = root.NotBefore
	}
	if at.After(leaf.NotAfter) {
		at = leaf.NotAfter
	}
	pool := x509.NewCertPool()
	pool.AddCert(root)
	if _, err := leaf.Verify(x509.VerifyOptions{Roots: pool, CurrentTime: at, KeyUsages: []x509.ExtKeyUsage{side.usage()}}); err != nil {
		return Identity{}, errors.Join(ErrInvalid, err)
	}
	// Verify also accepts a certificate for any use, and one that does not say what it is for.
	if len(leaf.ExtKeyUsage) != 1 || leaf.ExtKeyUsage[0] != side.usage() || len(leaf.UnknownExtKeyUsage) > 0 {
		return Identity{}, ErrInvalid
	}
	if now.Add(Tolerance).Before(leaf.NotBefore) || now.Add(-Tolerance).After(leaf.NotAfter) ||
		now.Add(Tolerance).Before(root.NotBefore) || now.Add(-Tolerance).After(root.NotAfter) {
		return Identity{}, ErrClock
	}
	return id, nil
}

// identity reads the extension, and tells crypto/x509 that it was handled.
func identity(leaf *x509.Certificate) (Identity, error) {
	// There is at most one: crypto/x509 does not read a certificate that has the same extension twice.
	i := slices.IndexFunc(leaf.Extensions, func(e pkix.Extension) bool { return e.Id.Equal(identityOID) })
	if i < 0 {
		return Identity{}, ErrInvalid
	}
	var e encoded
	if rest, err := asn1.Unmarshal(leaf.Extensions[i].Value, &e); err != nil || len(rest) > 0 ||
		e.Version != version || e.Org == "" || e.Member == "" || e.Generation < 1 {
		return Identity{}, ErrInvalid
	}
	leaf.UnhandledCriticalExtensions = slices.DeleteFunc(slices.Clone(leaf.UnhandledCriticalExtensions), identityOID.Equal)
	slices.Sort(e.Groups)
	return Identity{e.Org, e.Member, e.Generation, e.Groups}, nil
}

// Endorse makes the statement of the old key of an organization that next is its new one.
func Endorse(root *x509.Certificate, by crypto.Signer, next *x509.Certificate, now time.Time) (*x509.Certificate, error) {
	key, ok := next.PublicKey.(ed25519.PublicKey)
	if !ok || next.Subject.CommonName != root.Subject.CommonName {
		return nil, ErrOrg
	}
	return sign(rootTemplate(root.Subject.CommonName, now), root, key, by)
}

// Follow says whether a computer that trusts root may trust next too, without asking its user.
func Follow(root, next, statement *x509.Certificate, now time.Time) error {
	if statement == nil || !statement.IsCA || !next.IsCA || statement.CheckSignatureFrom(root) != nil || next.CheckSignatureFrom(next) != nil ||
		!bytes.Equal(statement.RawSubjectPublicKeyInfo, next.RawSubjectPublicKeyInfo) {
		return ErrNewKey
	}
	if statement.Subject.CommonName != root.Subject.CommonName || next.Subject.CommonName != root.Subject.CommonName {
		return ErrOrg
	}
	if now.Add(Tolerance).Before(statement.NotBefore) || now.Add(-Tolerance).After(statement.NotAfter) {
		return ErrClock
	}
	return nil
}
