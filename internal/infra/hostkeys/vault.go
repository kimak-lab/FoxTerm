// Package hostkeys keeps the keys of this computer, the list of devices that may use it, and the log of what they
// did, in a folder that only its user can read.
package hostkeys

import (
	"crypto/ed25519"
	"errors"
	"os"
	"path/filepath"

	"foxterm/internal/domain/access"
	"foxterm/internal/domain/store"
	"foxterm/internal/infra/storage"
)

const (
	devicesFile = "devices.json"
	hostKeyFile = "host.key"
	logFile     = "access.log"
	screenFile  = "screen.json"
)

// Vault is the path of the folder. It implements access.Vault.
type Vault string

func (v Vault) Exists() (bool, error) {
	_, err := os.Stat(string(v))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func (v Vault) Open() (ed25519.PrivateKey, error) {
	if err := makePrivate(string(v)); err != nil {
		return nil, err
	}
	return loadKey(filepath.Join(string(v), hostKeyFile))
}

func (v Vault) ReplaceKey() (ed25519.PrivateKey, error) {
	return newKey(filepath.Join(string(v), hostKeyFile))
}

func (v Vault) Devices() store.File { return v.File(devicesFile) }

func (v Vault) Screen() store.File { return v.File(screenFile) }

func (v Vault) Log() access.Log {
	path := filepath.Join(string(v), logFile)
	l, _ := logs.LoadOrStore(path, openLog(path))
	return l.(*Log)
}

// DeviceKey returns the key that this computer proves itself with when it connects to others. It is
// made the first time. It differs from the key as a host, so that each can be replaced alone.
func (v Vault) DeviceKey() (ed25519.PrivateKey, error) {
	if err := makePrivate(string(v)); err != nil {
		return nil, err
	}
	return loadKey(filepath.Join(string(v), "device.key"))
}

// File is another file in the folder. Its contents survive a loss of power.
func (v Vault) File(name string) store.File {
	return file{storage.File(filepath.Join(string(v), name))}
}

type file struct{ storage.File }

func (f file) Write(body []byte) error { return writeFile(string(f.File), body) }

// writeFile replaces a file in a folder of this package. Its contents survive a loss of power.
func writeFile(path string, body []byte) error {
	if err := storage.WriteFile(path, body); err != nil {
		return err
	}
	return syncFolder(filepath.Dir(path))
}
