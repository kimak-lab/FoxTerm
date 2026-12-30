// Package devices keeps which devices may use this computer from elsewhere, see package access.
//
// Only the app window may change any of it. Nothing here can be reached over MCP.
package devices

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"slices"
	"sync"
	"time"

	"foxterm/internal/domain/access"
)

// Store has the devices and the key of this computer as a host. Every change is on disk before the
// method returns, so that a device that was removed stays removed whatever happens next.
type Store struct {
	vault access.Vault
	Log   access.Log

	mu      sync.Mutex
	key     ed25519.PrivateKey
	devices []access.Device
	blocked []access.Blocked // see own.go
	screen  screenChoice
	// screenSaved is false if the file does not have what screen says. screenHolds counts HoldScreen.
	screenSaved bool
	screenHolds int
	// screenSaving is held while the file is written. It is taken before mu.
	screenSaving sync.Mutex
}

// screenChoice is what the owner has decided about sharing the screen.
type screenChoice struct {
	// Stopped means that nobody can open it, until the owner allows it again.
	Stopped bool `json:"stopped"`
	// NoClipboard means that whoever has control cannot copy and paste between the two computers.
	NoClipboard bool `json:"noClipboard,omitempty"`
}

// Open reads the vault, and creates it with a new key the first time.
func Open(vault access.Vault) (*Store, error) {
	key, err := vault.Open()
	if err != nil {
		return nil, err
	}
	s := &Store{vault: vault, key: key, screenSaved: true, Log: vault.Log()}
	if body, err := vault.Screen().Read(); !errors.Is(err, fs.ErrNotExist) {
		s.screenSaved = err == nil && json.Unmarshal(body, &s.screen) == nil
		if !s.screenSaved {
			s.screen.Stopped = true // the owner may have stopped it
		}
	}
	body, err := vault.Devices().Read()
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	// Unlike for the settings, there is no safe guess for a list that cannot be read.
	if err == nil {
		if err := json.Unmarshal(body, &s.devices); err != nil {
			return nil, fmt.Errorf("the list of devices is corrupt: %w", err)
		}
	}
	s.devices = slices.DeleteFunc(s.devices, func(d access.Device) bool {
		return len(d.Key) != ed25519.PublicKeySize || d.ID != access.DeviceID(d.Key)
	})
	if err := s.loadBlocked(); err != nil {
		return nil, err
	}
	return s, nil
}

// ScreenStopped reports whether the owner has stopped sharing the screen, and not allowed it again.
func (s *Store) ScreenStopped() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.screen.Stopped
}

// HoldScreen stops sharing the screen at once. SetScreenStopped has to save it.
func (s *Store) HoldScreen() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.screenHolds++
	if !s.screen.Stopped {
		s.screen.Stopped, s.screenSaved = true, false
	}
}

// SetScreenStopped saves what the owner has decided. Stopping holds even if it cannot be saved.
func (s *Store) SetScreenStopped(stopped bool) error {
	if stopped {
		s.HoldScreen()
	}
	s.screenSaving.Lock()
	defer s.screenSaving.Unlock()
	s.mu.Lock()
	holds, done, next := s.screenHolds, s.screenSaved && s.screen.Stopped == stopped, s.screen
	s.mu.Unlock()
	if done {
		return nil
	}
	next.Stopped = stopped
	body, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if err := s.vault.Screen().Write(body); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !stopped && s.screenHolds != holds {
		s.screenSaved = false // the owner has stopped it meanwhile, which is saved next
		return nil
	}
	s.screen, s.screenSaved = next, true
	return nil
}

// ScreenClipboard reports whether whoever has control of the screen can copy and paste between the computers.
func (s *Store) ScreenClipboard() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.screen.NoClipboard
}

// SetScreenClipboard saves what the owner has decided about it.
func (s *Store) SetScreenClipboard(on bool) error {
	s.screenSaving.Lock()
	defer s.screenSaving.Unlock()
	s.mu.Lock()
	next := s.screen
	s.mu.Unlock()
	next.NoClipboard = !on
	body, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if err := s.vault.Screen().Write(body); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// The owner may have stopped sharing meanwhile, which is saved next.
	s.screen.NoClipboard, s.screenSaved = next.NoClipboard, s.screen.Stopped == next.Stopped
	return nil
}

// Key returns the key that this computer proves itself with as a host.
func (s *Store) Key() ed25519.PrivateKey {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.key
}

func (s *Store) Devices() []access.Device {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.devices)
}

// Device returns an approved device.
func (s *Store) Device(id string) (access.Device, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := slices.IndexFunc(s.devices, func(d access.Device) bool { return d.ID == id }); i >= 0 {
		return s.devices[i], true
	}
	return access.Device{}, false
}

// Can returns why a device may not do something, or nil if it may.
func (s *Store) Can(id, op string) error {
	d, ok := s.Device(id)
	if !ok {
		return access.ErrUnknownDevice
	}
	return d.Can(op)
}

// MayUse reports whether agents on a device may use a project that is in a folder now.
func (s *Store) MayUse(id, projectID, path string) bool {
	d, ok := s.Device(id)
	return ok && d.MayUse(projectID, path)
}

// SkipsConfirm reports whether prompts of agents on a device are sent without asking the user.
func (s *Store) SkipsConfirm(id string) bool {
	d, ok := s.Device(id)
	return ok && d.SkipsConfirm()
}

// SetAgents changes what agents on a device may use, and whether the user is asked about their prompts.
func (s *Store) SetAgents(id string, a access.Agents) error {
	switch a.Mode {
	case access.AgentsOff:
		a = access.Agents{Mode: access.AgentsOff} // so that the user is asked again if this is turned on later
	case access.AgentsAll:
		a.Projects = nil
	case access.AgentsChosen:
		if len(a.Projects) == 0 {
			return errors.New("Choose at least one project.")
		}
		a.Projects = slices.Clone(a.Projects)
	default:
		return fmt.Errorf("Unknown choice for agents: %s", a.Mode)
	}
	return s.change(func(list []access.Device) ([]access.Device, error) {
		i := slices.IndexFunc(list, func(d access.Device) bool { return d.ID == id })
		if i < 0 {
			return nil, errors.New("This device is no longer approved.")
		}
		list[i].Agents = a
		return list, nil
	})
}

// SetEditors lets the editors on a device open projects of this computer, or not.
func (s *Store) SetEditors(id string, on bool) error {
	return s.change(func(list []access.Device) ([]access.Device, error) {
		i := slices.IndexFunc(list, func(d access.Device) bool { return d.ID == id })
		if i < 0 {
			return nil, errors.New("This device is no longer approved.")
		}
		list[i].Editors = on
		return list, nil
	})
}

// Add approves a device under the name that the owner chose. One that was removed is not blocked anymore.
func (s *Store) Add(key ed25519.PublicKey, name string) (access.Device, error) {
	if len(key) != ed25519.PublicKeySize {
		return access.Device{}, errors.New("not a key")
	}
	if name = access.CleanName(name); name == "" {
		return access.Device{}, errors.New("Enter a name for the device.")
	}
	d := access.Device{ID: access.DeviceID(key), Name: name, Role: access.Owner, Key: key, Added: time.Now().UTC().Truncate(time.Second)}
	err := s.change(func(list []access.Device) ([]access.Device, error) {
		if slices.ContainsFunc(list, func(o access.Device) bool { return o.ID != d.ID && o.Name == name }) {
			return nil, fmt.Errorf("Another device is already called %q.", name)
		}
		return append(slices.DeleteFunc(list, func(o access.Device) bool { return o.ID == d.ID }), d), nil
	})
	if err == nil {
		if err := s.Unblock(d.ID); err != nil {
			log.Printf("cannot save that a device is not blocked anymore: %v", err) // it is in the list, which is what counts
		}
	}
	return d, err
}

// Remove takes all rights from a device, and from every other one that is the same computer, and blocks it.
func (s *Store) Remove(id string) error {
	return s.block(func(d access.Device) bool { return d.ID == id })
}

// ReplaceKey gives this computer a new key and removes all devices, so that they have to be approved
// again. None gets in by itself: the owner does this if somebody may have the files of FoxTerm.
func (s *Store) ReplaceKey() error {
	if err := s.block(func(access.Device) bool { return true }); err != nil {
		return err
	}
	key, err := s.vault.ReplaceKey()
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.key = key
	return nil
}

func (s *Store) change(fn func([]access.Device) ([]access.Device, error)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next, err := fn(slices.Clone(s.devices))
	if err != nil {
		return err
	}
	if next == nil {
		next = []access.Device{}
	}
	body, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	if err := s.vault.Devices().Write(body); err != nil {
		return err
	}
	s.devices = next
	return nil
}
