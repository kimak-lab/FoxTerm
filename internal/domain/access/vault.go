package access

import (
	"crypto/ed25519"

	"foxterm/internal/domain/store"
)

// Vault is where this computer keeps the keys, the list of devices, and the log. Only its user can read it.
type Vault interface {
	// Exists reports whether it was ever opened. Nothing is created before that.
	Exists() (bool, error)
	// Open creates the vault if needed, and returns the key of this computer as a host, which is made the
	// first time.
	Open() (ed25519.PrivateKey, error)
	// ReplaceKey makes another key as a host.
	ReplaceKey() (ed25519.PrivateKey, error)
	// Devices has the list of devices, and Screen what the owner has decided about sharing the screen.
	Devices() store.File
	Screen() store.File
	// Blocked has the devices that were removed.
	Blocked() store.File
	Log() Log
}
