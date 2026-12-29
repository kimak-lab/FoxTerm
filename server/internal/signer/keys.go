// Package signer is the only part of the server that has the keys of the organizations. It runs as a process of its own,
// so that whoever breaks into the API can ask for signatures, but cannot take a key along.
package signer

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"

	"foxterm/protocol/cert"
)

// ids are the ones that the server makes, with rand.Text. They are names of files here.
var ids = regexp.MustCompile(`^[A-Z2-7]{26}$`)

var ErrUnknown = errors.New("there is no key for this organization")

type authority struct {
	key  ed25519.PrivateKey
	root *x509.Certificate
}

// Keys are files, one for each organization, encrypted with a secret that is not next to them.
type Keys struct {
	dir  string
	aead cipher.AEAD

	mu     sync.Mutex
	opened map[string]authority
}

func OpenKeys(dir, secret string) (*Keys, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	key, err := hkdf.Key(sha256.New, []byte(secret), nil, "FoxTerm keys of organizations, version 1", 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	k := &Keys{dir: dir, aead: aead, opened: map[string]authority{}}
	// A wrong secret should be noticed now, not when somebody is removed.
	files, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		if _, err := k.open(filepath.Base(f[:len(f)-len(".json")])); err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
	}
	return k, nil
}

// stored is a file. The certificate is no secret, but belongs to the key.
type stored struct {
	Version int    `json:"version"`
	Key     []byte `json:"key"`
	Root    []byte `json:"root"`
	// Statement is what the key before this one says about it, or nothing, see cert.Endorse.
	Statement []byte `json:"statement,omitempty"`
}

// NewKey is what the database has to know about a key that was replaced.
type NewKey struct {
	Org       string `json:"org"`
	Root      []byte `json:"root"`
	Statement []byte `json:"statement,omitempty"`
}

// Replace gives an organization a new key, for good. Unless somebody else has the old one, that vouches for the new one, and
// then nobody has to compare it. No other process may use the keys meanwhile.
func (k *Keys) Replace(org string, leaked bool, now time.Time) (NewKey, error) {
	old, err := k.open(org)
	if err != nil {
		return NewKey{}, err
	}
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return NewKey{}, err
	}
	root, err := cert.NewRoot(org, key, now)
	if err != nil {
		return NewKey{}, err
	}
	next := stored{Version: 1, Key: k.aead.Seal(nil, nil, key.Seed(), []byte(org)), Root: root.Raw}
	if !leaked {
		said, err := cert.Endorse(old.root, old.key, root, now)
		if err != nil {
			return NewKey{}, err
		}
		next.Statement = said.Raw
	}
	body, err := json.Marshal(next)
	if err != nil {
		return NewKey{}, err
	}
	if err := put(k.path(org), body, os.Rename); err != nil {
		return NewKey{}, err
	}
	k.mu.Lock()
	delete(k.opened, org)
	k.mu.Unlock()
	return k.Current(org)
}

// Current returns the key of an organization as the database has to know it.
func (k *Keys) Current(org string) (NewKey, error) {
	if _, err := k.open(org); err != nil {
		return NewKey{}, err
	}
	body, err := os.ReadFile(k.path(org))
	if err != nil {
		return NewKey{}, err
	}
	var s stored
	if err := json.Unmarshal(body, &s); err != nil {
		return NewKey{}, err
	}
	return NewKey{org, s.Root, s.Statement}, nil
}

func (k *Keys) path(org string) string { return filepath.Join(k.dir, org+".json") }

// Create makes the key of a new organization. If there is one, it stays: the answer may have been lost.
func (k *Keys) Create(org string, now time.Time) (*x509.Certificate, error) {
	if !ids.MatchString(org) {
		return nil, ErrUnknown
	}
	if a, err := k.open(org); err == nil {
		return a.root, nil
	} else if !errors.Is(err, ErrUnknown) {
		return nil, err
	}
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	root, err := cert.NewRoot(org, key, now)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(stored{Version: 1, Key: k.aead.Seal(nil, nil, key.Seed(), []byte(org)), Root: root.Raw})
	if err != nil {
		return nil, err
	}
	if err := write(k.path(org), body); err != nil {
		return nil, err
	}
	a, err := k.open(org) // the one that has won, if two were made at once
	return a.root, err
}

// write makes a file, and never replaces one. It is on the disk when this returns: a certificate of a key that is gone
// after a power failure would be of no use.
func write(path string, body []byte) error {
	return put(path, body, func(from, to string) error {
		if err := os.Link(from, to); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
		return nil
	})
}

func put(path string, body []byte, move func(from, to string) error) error {
	f, err := os.CreateTemp(filepath.Dir(path), "new-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(body)
	if err2 := f.Sync(); err == nil {
		err = err2
	}
	if err2 := f.Close(); err == nil {
		err = err2
	}
	if err != nil {
		return err
	}
	if err := move(f.Name(), path); err != nil {
		return err
	}
	d, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func (k *Keys) open(org string) (authority, error) {
	if !ids.MatchString(org) {
		return authority{}, ErrUnknown
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if a, ok := k.opened[org]; ok {
		return a, nil
	}
	body, err := os.ReadFile(k.path(org))
	if errors.Is(err, fs.ErrNotExist) {
		return authority{}, ErrUnknown
	} else if err != nil {
		return authority{}, err
	}
	a, err := k.decode(org, body)
	if err == nil {
		k.opened[org] = a
	}
	return a, err
}

func (k *Keys) decode(org string, body []byte) (authority, error) {
	var s stored
	if err := json.Unmarshal(body, &s); err != nil || s.Version != 1 {
		return authority{}, errors.New("this is not a key of this version of the server")
	}
	seed, err := k.aead.Open(nil, nil, s.Key, []byte(org))
	if err != nil || len(seed) != ed25519.SeedSize {
		return authority{}, errors.New("cannot decrypt the key: FOXTERM_KEYS_SECRET is another one than when it was made")
	}
	root, err := x509.ParseCertificate(s.Root)
	if err != nil {
		return authority{}, err
	}
	a := authority{ed25519.NewKeyFromSeed(seed), root}
	if !a.key.Public().(ed25519.PublicKey).Equal(root.PublicKey) || root.Subject.CommonName != org {
		return authority{}, errors.New("the certificate does not belong to the key")
	}
	return a, nil
}
