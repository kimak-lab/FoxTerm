// Package notify has what FoxTerm needs to tell the user about sessions that wait for them.
package notify

import (
	"slices"
	"sync"
)

// Visible keeps which terminals the user can see: the ones that the page of the app window shows,
// while that window has the focus. The page reports the first, the app the second. The zero value
// sees nothing, and it is safe to use from several goroutines.
type Visible struct {
	mu      sync.Mutex
	shown   []string
	focused bool
}

// SetShown records the IDs of the terminals that the page shows, on any computer. It reports whether
// this changed what the user sees.
func (v *Visible) SetShown(ids []string) bool {
	ids = slices.Clone(ids)
	slices.Sort(ids)
	v.mu.Lock()
	defer v.mu.Unlock()
	changed := v.focused && !slices.Equal(v.shown, ids)
	v.shown = ids
	return changed
}

// SetFocused records whether the window has the focus. A hidden or minimized window does not have it.
// It reports whether this changed what the user sees.
func (v *Visible) SetFocused(focused bool) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	changed := v.focused != focused && len(v.shown) > 0
	v.focused = focused
	return changed
}

// Seen reports whether the user can see the terminal.
func (v *Visible) Seen(id string) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	_, shown := slices.BinarySearch(v.shown, id)
	return v.focused && shown
}

// IDs returns the IDs of the terminals that the user can see, in order.
func (v *Visible) IDs() []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	if !v.focused {
		return nil
	}
	return slices.Clone(v.shown)
}
