package devices

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"slices"
	"time"

	"foxterm/internal/domain/access"
)

// Computers of the same member of an organization get into the list by themselves, see access.Device.Via. So removing one is
// not enough: it would be back at once. That is what the list of blocked ones is for.

const (
	// maxBlocked keeps the file small. The oldest ones go first.
	maxBlocked = 500
	// maxOwn is more computers than one person has.
	maxOwn = 100
)

var (
	// ErrBlocked is for a computer that the owner has removed.
	ErrBlocked = errors.New("The owner has removed this computer.")
	// ErrTooMany is for one more than maxOwn.
	ErrTooMany = errors.New("Too many computers are in the list of the other one. Remove some there first.")
)

func (s *Store) loadBlocked() error {
	body, err := s.vault.Blocked().Read()
	if errors.Is(err, fs.ErrNotExist) {
		s.blockEarlier()
		return nil
	} else if err != nil {
		return err
	}
	// Without it, a computer that was removed could be back.
	if err := json.Unmarshal(body, &s.blocked); err != nil {
		return fmt.Errorf("the list of removed devices is corrupt: %w", err)
	}
	return nil
}

// blockEarlier blocks what was removed before there was a list of that, when no computer could get in by itself. The log knows it.
func (s *Store) blockEarlier() {
	events, err := s.Log.Recent(100_000)
	if err != nil {
		log.Printf("cannot tell which devices were removed before: %v", err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	for _, e := range events { // the newest first
		known := func(id string) bool { return id == e.DeviceID }
		if e.DeviceID == "" || e.Guest != nil || e.Person != string(access.Owner) || slices.ContainsFunc(s.devices, func(d access.Device) bool { return known(d.ID) }) ||
			slices.ContainsFunc(s.blocked, func(b access.Blocked) bool { return known(b.ID) }) || len(s.blocked) >= maxBlocked {
			continue
		}
		s.blocked = append(s.blocked, access.Blocked{ID: e.DeviceID, Name: e.Device, At: now})
	}
	if err := s.writeBlocked(s.blocked); err != nil {
		log.Printf("cannot save which devices were removed before: %v", err)
	}
}

// AddOwn lets in a computer of the owner, because its organization says that it is one. fresh is false if it was in the list
// already: then nothing changes that the owner has decided. With another key than before, it takes the place of what it was, so
// that no computer is in the list twice.
func (s *Store) AddOwn(key ed25519.PublicKey, name string, via access.Via) (d access.Device, fresh bool, err error) {
	if len(key) != ed25519.PublicKeySize || via.Device == "" {
		return d, false, errors.New("not a key")
	}
	if name = access.CleanName(name); name == "" {
		name = "computer"
	}
	d = access.Device{ID: access.DeviceID(key), Role: access.Owner, Key: key, Added: time.Now().UTC().Truncate(time.Second), Via: &via}
	err = s.change(func(list []access.Device) ([]access.Device, error) {
		if slices.ContainsFunc(s.blocked, func(b access.Blocked) bool { return b.ID == d.ID || b.InOrg == via.Device }) {
			return nil, ErrBlocked
		}
		list = slices.DeleteFunc(list, func(o access.Device) bool { return o.ID != d.ID && o.Via != nil && o.Via.Device == via.Device })
		if i := slices.IndexFunc(list, func(o access.Device) bool { return o.ID == d.ID }); i >= 0 {
			if list[i].Via != nil { // it has signed in again
				list[i].Via = &via
			} else {
				list[i].Seen = via.Device
			}
			d = list[i]
			return list, nil
		}
		own := 0
		for _, o := range list {
			if o.Via != nil {
				own++
			}
		}
		if own >= maxOwn {
			return nil, ErrTooMany
		}
		fresh, d.Name = true, name
		for n := 2; slices.ContainsFunc(list, func(o access.Device) bool { return o.Name == d.Name }); n++ {
			end := fmt.Sprintf(" (%d)", n)
			d.Name = access.CleanName(string([]rune(name)[:min(len([]rune(name)), 64-len(end))])) + end
		}
		return append(list, d), nil
	})
	return d, fresh && err == nil, err
}

// Expel removes the devices that came by themselves and that gone says are not the owner's anymore. They are gone here even if
// that cannot be written. It does not block them: if the organization says that they are back, they are.
func (s *Store) Expel(gone func(access.Via) bool) (out []access.Device) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := slices.DeleteFunc(slices.Clone(s.devices), func(d access.Device) bool {
		if d.Via == nil || !gone(*d.Via) {
			return false
		}
		out = append(out, d)
		return true
	})
	if len(out) == 0 {
		return nil
	}
	body, err := json.MarshalIndent(next, "", "  ")
	if err == nil {
		err = s.vault.Devices().Write(body)
	}
	if err != nil {
		log.Printf("cannot save that a device is gone: %v", err)
	}
	s.devices = next
	return out
}

// Blocked returns the computers that were removed, the last one first.
func (s *Store) Blocked() []access.Blocked {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := slices.Clone(s.blocked)
	slices.Reverse(out)
	return out
}

// Unblock lets a computer that was removed get in by itself again, or does nothing.
func (s *Store) Unblock(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.blocked, func(b access.Blocked) bool { return b.ID == id })
	if i < 0 {
		return nil
	}
	it := s.blocked[i]
	next := slices.DeleteFunc(slices.Clone(s.blocked), func(b access.Blocked) bool { return b.ID == id || it.InOrg != "" && b.InOrg == it.InOrg })
	if err := s.writeBlocked(next); err != nil {
		return err
	}
	s.blocked = next
	return nil
}

// block removes the devices that match, and everything else that is the same computer. They are blocked first, so whatever
// fails, none that is gone can get in by itself again.
func (s *Store) block(match func(access.Device) bool) error {
	return s.change(func(list []access.Device) ([]access.Device, error) {
		var same []string
		for _, d := range list {
			if in := d.InOrg(); in != "" && match(d) {
				same = append(same, in)
			}
		}
		out := func(d access.Device) bool { return match(d) || slices.Contains(same, d.InOrg()) }
		next, now := slices.Clone(s.blocked), time.Now().UTC().Truncate(time.Second)
		for _, d := range list {
			if out(d) {
				next = slices.DeleteFunc(next, func(b access.Blocked) bool { return b.ID == d.ID })
				next = append(next, access.Blocked{ID: d.ID, Name: d.Name, InOrg: d.InOrg(), At: now})
			}
		}
		next = next[max(0, len(next)-maxBlocked):]
		if err := s.writeBlocked(next); err != nil {
			return nil, err
		}
		s.blocked = next
		return slices.DeleteFunc(list, out), nil
	})
}

func (s *Store) writeBlocked(list []access.Blocked) error {
	if list == nil {
		list = []access.Blocked{}
	}
	body, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	return s.vault.Blocked().Write(body)
}
