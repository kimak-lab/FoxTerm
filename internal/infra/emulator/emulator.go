// Package emulator is the screen of a terminal, as the program in it would see it.
package emulator

import (
	"cmp"
	"image/color"
	"slices"
	"strings"

	"charm.land/cvt"
	"github.com/charmbracelet/x/ansi"

	"foxterm/internal/domain/session"
)

const defaultScrollback = 10_000

// The colors of the terminal in the UI, see frontend/src/lib/infra/themes.ts. Programs ask for them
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

// Emulator implements session.Emulator.
type Emulator struct {
	emu        *cvt.Emulator
	modes      map[int]bool
	cols, rows int
	scrollback int
	// partial is the start of a sequence or character whose rest has not arrived yet, and sequence
	// has read just that.
	partial  []byte
	sequence *ansi.Parser
	titles   []string
}

func New(cols, rows int) *Emulator {
	t := &Emulator{emu: cvt.NewEmulator(cols, rows), modes: map[int]bool{}, cols: cols, rows: rows, sequence: ansi.NewParser()}
	t.Configure(session.Options{})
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

// Configure applies the options for how the terminal looks.
func (t *Emulator) Configure(o session.Options) {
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

// Write takes output of the program.
func (t *Emulator) Write(p []byte) (int, error) {
	n, err := t.emu.Write(p)
	t.trackPartial(p)
	return n, err
}

// Read returns what the terminal answers to the program.
func (t *Emulator) Read(p []byte) (int, error) { return t.emu.Read(p) }

func (t *Emulator) Close() error { return t.emu.Close() }

func (t *Emulator) Resize(cols, rows int) {
	t.cols, t.rows = cols, rows
	t.emu.Resize(cols, rows)
}

func (t *Emulator) Mode(m int) bool { return t.modes[m] }

func (t *Emulator) Titles() []string {
	titles := t.titles
	t.titles = nil
	return titles
}

// Text returns the screen as plain text, preceded by history lines of scrollback.
func (t *Emulator) Text(history int) string {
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
