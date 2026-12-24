package session

import (
	"cmp"
	"image/color"
	"slices"
	"strings"
	"sync"

	"charm.land/cvt"
	"github.com/charmbracelet/x/ansi"
)

const defaultScrollback = 10_000

// The colors of the terminal in the UI, see frontend/src/lib/terminal.ts. Programs ask for them
// to choose readable colors of their own.
var (
	darkBackground  = color.RGBA{0x0a, 0x0a, 0x0a, 0xff}
	darkForeground  = color.RGBA{0xdf, 0xe1, 0xe7, 0xff}
	lightBackground = color.RGBA{0xff, 0xff, 0xff, 0xff}
	lightForeground = color.RGBA{0x24, 0x29, 0x2f, 0xff}
)

// restorableModes are the DEC modes that must be restored when the UI reattaches:
// application cursor keys, mouse, focus, and bracketed paste.
var restorableModes = []int{1, 1000, 1002, 1003, 1004, 1005, 1006, 1015, 1016, 2004}

// terminal keeps the screen on the Go side, so that MCP can read a session without the UI and
// the UI can attach at any time. This emulator is also the only one that answers terminal
// queries from the program; xterm.js in the UI does not answer them.
type terminal struct {
	mu         sync.Mutex
	emu        *cvt.Emulator
	modes      map[int]bool
	cols, rows int
	scrollback int
	viewers    []*Viewer
	// controller is the ID of the viewer that decides on the size, or "" for the app window.
	controller string
	// onControl is called when control goes back to the app window, without holding mu.
	onControl func()
	// partial is the start of a sequence or character whose rest has not arrived yet, and sequence
	// has read just that.
	partial  []byte
	sequence *ansi.Parser
	// ended is closed when no more output follows.
	ended chan struct{}
	// onTitle is called for every new title, without holding mu. It is set before the first write.
	onTitle func(string)
	titles  []string
}

func newTerminal(cols, rows int) *terminal {
	t := &terminal{emu: cvt.NewEmulator(cols, rows), modes: map[int]bool{}, cols: cols, rows: rows, sequence: ansi.NewParser(), ended: make(chan struct{})}
	t.configure(Options{})
	t.emu.SetCallbacks(cvt.Callbacks{Title: func(title string) { t.titles = append(t.titles, title) }})
	track := func(on bool) cvt.CsiHandler {
		return func(params ansi.Params) bool {
			for i := range params {
				if mode, _, ok := params.Param(i, 0); ok && slices.Contains(restorableModes, mode) {
					t.modes[mode] = on
				}
			}
			return false // continue to the default handler
		}
	}
	t.emu.RegisterCsiHandler(ansi.Command('?', 0, 'h'), track(true))
	t.emu.RegisterCsiHandler(ansi.Command('?', 0, 'l'), track(false))
	t.emu.RegisterEscHandler('c', func() bool { clear(t.modes); return false })
	// xterm.js sends keys in the regular format, so the Kitty keyboard protocol is not advertised.
	t.emu.RegisterCsiHandler(ansi.Command('?', 0, 'u'), func(ansi.Params) bool { return true })
	return t
}

// configure applies the options for how the terminal looks.
func (t *terminal) configure(o Options) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if n := cmp.Or(o.Scrollback, defaultScrollback); n != t.scrollback {
		t.scrollback = n
		t.emu.SetScrollbackSize(n)
	}
	fg, bg := darkForeground, darkBackground
	if o.Light {
		fg, bg = lightForeground, lightBackground
	}
	t.emu.SetDefaultForegroundColor(fg)
	t.emu.SetDefaultBackgroundColor(bg)
}

func (t *terminal) write(p []byte) {
	t.mu.Lock()
	_, _ = t.emu.Write(p)
	t.trackPartial(p)
	for _, v := range t.viewers {
		v.outputLocked(p)
	}
	titles := t.titles
	t.titles = nil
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

func (t *terminal) mode(m int) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.modes[m]
}

// resize returns false if controller does not have control.
func (t *terminal) resize(controller string, size Size) bool {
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

func (t *terminal) controlledBy() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.controller
}

// text returns the screen as plain text, preceded by history lines of scrollback.
func (t *terminal) text(history int) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	var lines []string
	sb := t.emu.Scrollback()
	for i := max(0, sb.Len()-history); i < sb.Len(); i++ {
		lines = append(lines, sb.Line(i).String())
	}
	lines = append(lines, strings.Split(t.emu.String(), "\n")...)

	out := lines[:0]
	blank := false
	for _, l := range lines {
		l = strings.TrimRight(l, " \t\r")
		if l == "" && blank {
			continue
		}
		blank = l == ""
		out = append(out, l)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}
