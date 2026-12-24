package session

import (
	"fmt"
	"reflect"
	"strings"

	"charm.land/cvt"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/ansi/parser"
)

// Screen is terminal content that can be written to an empty emulator of the same size. After that,
// the emulator handles further output of the program like the one the content comes from.
type Screen struct {
	Data string `json:"data"`
	Cols int    `json:"cols"`
	Rows int    `json:"rows"`
}

// emulatorState reads what cvt.Emulator has no methods for. Its methods also show an old screen
// during synchronized output, while viewers already get the output that follows. go.mod fixes the
// version of the emulator, and TestScreenAtEveryByte fails if its fields change.
type emulatorState struct{ fields reflect.Value }

func stateOf(e *cvt.Emulator) emulatorState { return emulatorState{reflect.ValueOf(e).Elem()} }

func (s emulatorState) flag(name string) bool { return s.fields.FieldByName(name).Bool() }

// screens returns the main screen and the one that is in use.
func (s emulatorState) screens() (main, current *cvt.Screen) {
	main = (*cvt.Screen)(s.fields.FieldByName("scrs").Index(0).Addr().UnsafePointer())
	return main, (*cvt.Screen)(s.fields.FieldByName("scr").UnsafePointer())
}

// inSequence reports whether the output so far ends within a sequence or a character.
func (s emulatorState) inSequence() bool {
	return (*ansi.Parser)(s.fields.FieldByName("parser").UnsafePointer()).State() != parser.GroundState
}

// charsets returns the sequences that select the character sets in use.
func (s emulatorState) charsets() string {
	var b strings.Builder
	for i, designate := range []string{"\x1b(", "\x1b)"} {
		switch s.fields.FieldByName("charsets").Index(i).Len() {
		case 0: // ASCII
		case 1:
			b.WriteString(designate + "A") // UK
		default:
			b.WriteString(designate + "0") // line drawing
		}
	}
	if s.fields.FieldByName("gl").Int() == 1 {
		b.WriteString("\x0e")
	}
	return b.String()
}

// savedCursor returns what a program saved to go back to later.
func savedCursor(s *cvt.Screen) (pos uv.Position, pen string) {
	saved := reflect.ValueOf(s).Elem().FieldByName("saved")
	pos = *(*uv.Position)(saved.FieldByName("Position").Addr().UnsafePointer())
	style := (*uv.Style)(saved.FieldByName("pen").Addr().UnsafePointer())
	link := (*uv.Link)(saved.FieldByName("link").Addr().UnsafePointer())
	return pos, penSequence(style, link)
}

// penSequence returns the sequences for how text is written from now on.
func penSequence(style *uv.Style, link *uv.Link) string {
	s := "\x1b[m"
	if !style.IsZero() {
		s += style.String()
	}
	if !link.IsZero() {
		s += ansi.SetHyperlink(link.URL, link.Params)
	}
	return s
}

func moveTo(x, y int) string { return fmt.Sprintf("\x1b[%d;%dH", y+1, x+1) }

func writeRows(b *strings.Builder, s *cvt.Screen) {
	for y := range s.Height() {
		if y > 0 {
			b.WriteString("\r\n")
		}
		line := make(uv.Line, s.Width())
		for x := range line {
			line[x] = *s.CellAt(x, y)
		}
		b.WriteString(trimLine(line.Render()))
	}
}

func writeSavedCursor(b *strings.Builder, s *cvt.Screen) {
	if pos, pen := savedCursor(s); pos != (uv.Position{}) || pen != "\x1b[m" {
		b.WriteString(moveTo(pos.X, pos.Y) + pen + "\x1b7" + penSequence(&uv.Style{}, &uv.Link{}))
		if strings.Contains(pen, "\x1b]8;") {
			b.WriteString(ansi.ResetHyperlink())
		}
	}
}

// screenLocked returns the screen with history lines above it, or all of them for AllHistory.
func (t *terminal) screenLocked(history int) Screen {
	var b strings.Builder
	sb := t.emu.Scrollback()
	first := 0
	if history != AllHistory {
		first = max(0, sb.Len()-history)
	}
	for i := first; i < sb.Len(); i++ {
		b.WriteString(trimLine(sb.Line(i).Render()))
		b.WriteString("\r\n")
	}
	state := stateOf(t.emu)
	main, current := state.screens()
	writeRows(&b, main)
	writeSavedCursor(&b, main)
	if current != main {
		x, y := main.CursorPosition()
		b.WriteString(moveTo(x, y) + "\x1b[?1047h\x1b[H")
		writeRows(&b, current)
		writeSavedCursor(&b, current)
	}

	for _, m := range restorableModes {
		if t.modes[m] {
			fmt.Fprintf(&b, "\x1b[?%dh", m)
		}
	}
	cursor, margins := current.Cursor(), current.ScrollRegion()
	if cursor.Hidden {
		b.WriteString("\x1b[?25l")
	}
	if cursor.Style != cvt.CursorBlock || cursor.Steady {
		style := 2*int(cursor.Style) + 1
		if cursor.Steady {
			style++
		}
		fmt.Fprintf(&b, "\x1b[%d q", style)
	}
	top := 0
	if margins.Min.Y > 0 || margins.Max.Y < t.rows {
		fmt.Fprintf(&b, "\x1b[%d;%dr", margins.Min.Y+1, margins.Max.Y)
	}
	if state.flag("originMode") {
		b.WriteString("\x1b[?6h")
		top = margins.Min.Y
	}

	// The character before the cursor is written again, because the next one can combine with it. At
	// the end of a line, that also makes the next one wrap.
	x, y := cursor.X, cursor.Y
	if !state.flag("atPhantom") {
		x--
	}
	for x > 0 && current.CellAt(x, y).Width == 0 {
		x--
	}
	pen := penSequence(&cursor.Pen, &cursor.Link)
	if c := current.CellAt(x, y); x >= 0 && c != nil && c.Width > 0 && (state.flag("atPhantom") || x+c.Width == cursor.X) {
		cell := penSequence(&c.Style, &c.Link)
		b.WriteString(moveTo(x, y-top) + cell + c.Content)
		if pen != cell {
			if !c.Link.IsZero() {
				b.WriteString(ansi.ResetHyperlink())
			}
			b.WriteString(pen)
		}
	} else {
		b.WriteString(moveTo(cursor.X, y-top))
		if pen != "\x1b[m" {
			b.WriteString(pen)
		}
	}
	b.WriteString(state.charsets())
	if state.flag("insertMode") {
		b.WriteString("\x1b[4h")
	}
	if !state.flag("autoWrap") {
		b.WriteString("\x1b[?7l")
	}
	b.Write(t.partial)
	return Screen{Data: b.String(), Cols: t.cols, Rows: t.rows}
}

// maxPartial is how much is kept of a sequence that has not ended. What follows in a longer one, such
// as an image, is still taken as a part of it, because its start is kept.
const maxPartial = 64 << 10

// trackPartial keeps the start of a sequence or character that the output p ends within.
func (t *terminal) trackPartial(p []byte) {
	if !stateOf(t.emu).inSequence() {
		t.partial = nil
		return
	}
	if t.partial == nil {
		t.sequence.Reset()
	}
	start := -1 // it started in earlier output
	for i, c := range p {
		if t.sequence.State() == parser.GroundState || c == ansi.ESC {
			start = i
		}
		t.sequence.Advance(c)
	}
	if start >= 0 {
		t.partial, p = nil, p[start:]
	}
	t.partial = append(t.partial, p[:min(len(p), maxPartial-len(t.partial))]...)
}

// trimLine drops uncolored spaces at the end of a line. If they were sent, a line as wide as
// the screen would wrap as soon as the UI narrows the terminal.
func trimLine(rendered string) string {
	return strings.TrimRight(rendered, " \r") + "\x1b[m"
}
