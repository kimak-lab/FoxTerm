// Package client uses the terminals of another computer with FoxTerm. It connects over the ssh
// program of the system, and connects again when the network was gone.
package client

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode"

	"foxterm/internal/remote/access"
)

// Host is another computer that this one has been approved on.
type Host struct {
	// ID is made on this computer. The IDs of its projects and terminals start with it.
	ID   string `json:"id"`
	Name string `json:"name"`
	// Address is what the user would give to ssh, such as user@computer or a name from its settings.
	Address string `json:"address"`
	// Command starts "foxterm connect" there. It is empty until one was found.
	Command string `json:"command,omitempty"`
	// Key is the one that the computer had when it was added.
	Key ed25519.PublicKey `json:"key"`
}

// CheckAddress refuses what ssh could take for an option, or what cannot be an address.
func CheckAddress(address string) error {
	if address == "" || strings.HasPrefix(address, "-") || strings.ContainsFunc(address, func(r rune) bool {
		return unicode.IsSpace(r) || !unicode.IsPrint(r)
	}) {
		return errors.New("Enter an address as for ssh, such as name@computer.")
	}
	return nil
}

// Hosts is the list of computers that the user has added.
type Hosts struct {
	path string
	mu   sync.Mutex
	list []Host
}

// OpenHosts reads the list in a folder of package access.
func OpenHosts(folder string) (*Hosts, error) {
	h := &Hosts{path: filepath.Join(folder, "hosts.json")}
	body, err := os.ReadFile(h.path)
	if errors.Is(err, os.ErrNotExist) {
		return h, nil
	} else if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(body, &h.list); err != nil {
		return nil, fmt.Errorf("the list of computers is corrupt: %w", err)
	}
	h.list = slices.DeleteFunc(h.list, func(o Host) bool {
		return len(o.Key) != ed25519.PublicKeySize || o.ID == "" || CheckAddress(o.Address) != nil
	})
	return h, nil
}

func (h *Hosts) List() []Host {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.list)
}

// CheckName reports whether a computer can be called name.
func (h *Hosts) CheckName(id, name string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.checkNameLocked(id, name)
}

func (h *Hosts) checkNameLocked(id, name string) error {
	if name == "" || name != access.CleanName(name) {
		return errors.New("Enter a name for the computer, up to 64 characters.")
	}
	if slices.ContainsFunc(h.list, func(o Host) bool { return o.ID != id && strings.EqualFold(o.Name, name) }) {
		return fmt.Errorf("Another computer is already called %q.", name)
	}
	return nil
}

// Put adds a computer, or replaces the one with the same ID.
func (h *Hosts) Put(host Host) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.checkNameLocked(host.ID, host.Name); err != nil {
		return err
	}
	next := slices.Clone(h.list)
	if i := slices.IndexFunc(next, func(o Host) bool { return o.ID == host.ID }); i >= 0 {
		next[i] = host
	} else {
		next = append(next, host)
	}
	return h.saveLocked(next)
}

// SetCommand keeps the command that has worked, if the computer is still in the list.
func (h *Hosts) SetCommand(id, command string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	next := slices.Clone(h.list)
	i := slices.IndexFunc(next, func(o Host) bool { return o.ID == id })
	if i < 0 || next[i].Command == command {
		return nil
	}
	next[i].Command = command
	return h.saveLocked(next)
}

func (h *Hosts) Remove(id string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.saveLocked(slices.DeleteFunc(slices.Clone(h.list), func(o Host) bool { return o.ID == id }))
}

func (h *Hosts) saveLocked(next []Host) error {
	body, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	if err := access.WriteFile(h.path, body); err != nil {
		return err
	}
	h.list = next
	return nil
}
