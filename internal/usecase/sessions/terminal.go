package sessions

import (
	"slices"
	"sync"
	"time"

	"foxterm/internal/domain/session"
)

// terminal keeps the screen on the Go side, so that MCP can read a session without the UI and
// the UI can attach at any time. This emulator is also the only one that answers terminal
// queries from the program; xterm.js in the UI does not answer them.
type terminal struct {
	mu         sync.Mutex
	emu        session.Emulator // all but Read needs mu
	cols, rows int
	viewers    []*Viewer
	// written is when the program last showed something.
	written time.Time
	// pastes means that the prompt of the shell has taken bracketed pastes, see promptBack.
	pastes bool
	// controller is the ID of the viewer that decides on the size, or "" for the app window.
	controller string
	// onControl is called when control goes back to the app window, without holding mu.
	onControl func()
	// ended is closed when no more output follows.
	ended chan struct{}
	// onTitle is called for every new title, without holding mu. It is set before the first write.
	onTitle func(string)
}

func newTerminal(emulator func(cols, rows int) session.Emulator, cols, rows int) *terminal {
	return &terminal{emu: emulator(cols, rows), cols: cols, rows: rows, ended: make(chan struct{})}
}

// configure applies the options for how the terminal looks.
func (t *terminal) configure(o session.Options) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.emu.Configure(o)
}

func (t *terminal) write(p []byte) {
	t.mu.Lock()
	_, _ = t.emu.Write(p)
	t.written = time.Now()
	for _, v := range t.viewers {
		v.outputLocked(p)
	}
	titles := t.emu.Titles()
	t.mu.Unlock()
	if t.onTitle != nil {
		for _, title := range titles {
			t.onTitle(title)
		}
	}
}

// end tells the viewers that no more output follows.
func (t *terminal) end() {
	t.mu.Lock()
	defer t.mu.Unlock()
	close(t.ended)
	for _, v := range t.viewers {
		v.signal()
	}
}

func (t *terminal) lastOutput() time.Time {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.written
}

// atPrompt notes what the shell takes while it has its prompt.
func (t *terminal) atPrompt() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.pastes = t.pastes || t.emu.Mode(2004)
}

// promptBack reports whether the shell shows its prompt again, as far as that is known: one that takes bracketed pastes there
// turns them off in between.
func (t *terminal) promptBack() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return !t.pastes || t.emu.Mode(2004)
}

func (t *terminal) mode(m int) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.emu.Mode(m)
}

// resize returns false if controller does not have control.
func (t *terminal) resize(controller string, size session.Size) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.controller != controller {
		return false
	}
	if t.cols == size.Cols && t.rows == size.Rows {
		return true
	}
	t.cols, t.rows = size.Cols, size.Rows
	t.emu.Resize(size.Cols, size.Rows)
	for _, v := range t.viewers {
		v.sizeLocked(size)
	}
	return true
}

// controlledFrom reports whether a viewer of a connection decides on the size.
func (t *terminal) controlledFrom(connection string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.ContainsFunc(t.viewers, func(v *Viewer) bool { return v.id == t.controller && v.options.Seat.Connection == connection })
}

// controlledByOther reports whether a viewer of another person decides on the size, who cannot change it while
// this one has control of the typing. The owner always can.
func (t *terminal) controlledByOther(by session.Seat) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.ContainsFunc(t.viewers, func(v *Viewer) bool {
		person := v.options.Seat.Person
		return v.id == t.controller && !person.Owner() && person.ID != by.Person.ID
	})
}

func (t *terminal) controlledBy() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.controller
}

// text returns the screen as plain text, preceded by history lines of scrollback.
func (t *terminal) text(history int) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.emu.Text(history)
}
