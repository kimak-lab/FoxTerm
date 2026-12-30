// Package client uses the terminals of another computer with FoxTerm. It connects with package h3, and connects
// again when the network was gone.
package client

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"slices"
	"strings"
	"sync"

	"foxterm/internal/domain/access"
	"foxterm/internal/domain/store"
)

// Host is another computer that this one has been approved on.
type Host struct {
	// ID is made on this computer. The IDs of its projects and terminals start with it.
	ID   string `json:"id"`
	Name string `json:"name"`
	// Address is the name or the IP address of the computer, with its port if that is not the usual one. It is empty for one
	// that was added without it, see AddOwn.
	Address string `json:"address"`
	// Device is the one that an organization knows the computer by, if it was reached that way. It is only a hint: Key decides.
	Device string `json:"device,omitempty"`
	// Nearby are the addresses with ports that the computer had in local networks and VPNs when it was last connected.
	Nearby []string `json:"nearby,omitempty"`
	// Editors lets editors here open projects of it. The user of it must allow that too.
	Editors bool `json:"editors,omitzero"`
	// Key is the one that the computer had when it was added.
	Key ed25519.PublicKey `json:"key"`
}

// withoutSSH changes an address from before version 0.14, which was for ssh: name@computer or ssh://name@computer:22.
// A name that only the settings of ssh know stays, and cannot be found then.
func withoutSSH(address string) string {
	rest, isURL := strings.CutPrefix(address, "ssh://")
	_, after, found := strings.Cut(rest, "@")
	if found {
		rest = after
	}
	if isURL {
		rest = strings.TrimSuffix(rest, "/")
		if host, _, err := net.SplitHostPort(rest); err == nil {
			rest = host // the port was the one of ssh
		}
	}
	return rest
}

// Hosts is the list of computers that the user has added.
type Hosts struct {
	file store.File
	mu   sync.Mutex
	list []Host
}

// OpenHosts reads the list in the folder.
func OpenHosts(folder Folder) (*Hosts, error) {
	h := &Hosts{file: folder.File("hosts.json")}
	body, err := h.file.Read()
	if errors.Is(err, fs.ErrNotExist) {
		return h, nil
	} else if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(body, &h.list); err != nil {
		return nil, fmt.Errorf("the list of computers is corrupt: %w", err)
	}
	h.list = slices.DeleteFunc(h.list, func(o Host) bool {
		return len(o.Key) != ed25519.PublicKeySize || o.ID == "" || o.Address == "" && o.Device == ""
	})
	for i, o := range h.list {
		h.list[i].Address = withoutSSH(o.Address)
	}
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

// where changes only where a computer is, and nothing if it was removed meanwhile.
func (h *Hosts) where(id, device string, nearby []string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	next := slices.Clone(h.list)
	i := slices.IndexFunc(next, func(o Host) bool { return o.ID == id })
	if i < 0 {
		return nil
	}
	next[i].Device, next[i].Nearby = device, nearby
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
	if err := h.file.Write(body); err != nil {
		return err
	}
	h.list = next
	return nil
}
