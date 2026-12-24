package session

import (
	"cmp"
	"fmt"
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
	// out is output not yet sent to the UI. It is only filled while a UI is attached.
	out      []byte
	attached bool
	seq      uint64
	// onTitle is called for every new title, without holding mu. It is set before the first write.
	onTitle func(string)
	titles  []string
}

func newTerminal(cols, rows int) *terminal {
	t := &terminal{emu: cvt.NewEmulator(cols, rows), modes: map[int]bool{}, cols: cols, rows: rows}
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
	if t.attached {
		t.out = append(t.out, p...)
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

// take returns the pending output and its sequence number.
func (t *terminal) take() ([]byte, uint64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.out) == 0 {
		return nil, 0
	}
	p := t.out
	t.out = nil
	t.seq++
	return p, t.seq
}

func (t *terminal) mode(m int) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.modes[m]
}

func (t *terminal) resize(cols, rows int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.cols, t.rows = cols, rows
	t.emu.Resize(cols, rows)
}

func (t *terminal) detach() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.attached, t.out = false, nil
}

// Screen is terminal content that can be written to an empty emulator of the same size.
type Screen struct {
	Data string `json:"data"`
	// Seq is the number of the last output already included in Data.
	Seq  uint64 `json:"seq"`
	Cols int    `json:"cols"`
	Rows int    `json:"rows"`
}

func (t *terminal) attach() Screen {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.attached, t.out = true, nil

	var b strings.Builder
	sb := t.emu.Scrollback()
	for i := range sb.Len() {
		b.WriteString(trimLine(sb.Line(i).Render()))
		b.WriteString("\r\n")
	}
	if t.emu.IsAltScreen() {
		b.WriteString("\x1b[?1049h\x1b[H")
	}
	lines := strings.Split(t.emu.Render(), "\n")
	for i := range t.rows {
		if i > 0 {
			b.WriteString("\r\n")
		}
		if i < len(lines) {
			b.WriteString(trimLine(lines[i]))
		}
	}
	for _, m := range restorableModes {
		if t.modes[m] {
			fmt.Fprintf(&b, "\x1b[?%dh", m)
		}
	}
	pos := t.emu.CursorPosition()
	fmt.Fprintf(&b, "\x1b[%d;%dH", pos.Y+1, pos.X+1)
	if t.emu.CursorHidden() {
		b.WriteString("\x1b[?25l")
	}
	return Screen{Data: b.String(), Seq: t.seq, Cols: t.cols, Rows: t.rows}
}

// trimLine drops uncolored spaces at the end of a line. If they were sent, a line as wide as
// the screen would wrap as soon as the UI narrows the terminal.
func trimLine(rendered string) string {
	return strings.TrimRight(rendered, " \r") + "\x1b[m"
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
