package access

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const pemType = "PRIVATE KEY"

// DeviceKey returns the key that this computer proves itself with when it connects to others. It is
// made the first time. It differs from the key as a host, so that each can be replaced alone.
func DeviceKey(folder string) (ed25519.PrivateKey, error) {
	if err := makePrivate(folder); err != nil {
		return nil, err
	}
	return loadKey(filepath.Join(folder, "device.key"))
}

func loadKey(path string) (ed25519.PrivateKey, error) {
	body, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return newKey(path)
	} else if err != nil {
		return nil, err
	}
	// A file that cannot be read is not replaced: with another key, no device would trust this
	// computer anymore, and the user would not know why.
	key, err := decodeKey(body)
	if err != nil {
		return nil, fmt.Errorf("cannot read the key in %s: %w", path, err)
	}
	return key, nil
}

func newKey(path string) (ed25519.PrivateKey, error) {
	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	if der, err = seal(der); err != nil {
		return nil, err
	}
	return key, WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: pemType, Bytes: der}))
}

func decodeKey(body []byte) (ed25519.PrivateKey, error) {
	block, _ := pem.Decode(body)
	if block == nil || block.Type != pemType {
		return nil, errors.New("it is not a private key")
	}
	der, err := unseal(block.Bytes)
	if err != nil {
		return nil, err
	}
	any, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		return nil, err
	}
	key, ok := any.(ed25519.PrivateKey)
	if !ok {
		return nil, errors.New("it is another type of key")
	}
	return key, nil
}
