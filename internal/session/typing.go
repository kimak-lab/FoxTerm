package session

import "strings"

const (
	pasteStart = "\x1b[200~"
	pasteEnd   = "\x1b[201~"
)

// typing follows what is typed into a program, to tell when Enter is pressed.
type typing struct {
	pasting bool
	// tail has the last bytes, because the start or end of a paste can arrive in parts.
	tail string
}

// enter takes the next input and reports whether it presses Enter. Line breaks in a paste do not, if
// the program tells pasted text apart (bracketed is true), and neither does Alt+Enter, which starts
// a new line.
func (t *typing) enter(data string, bracketed bool) bool {
	pressed := false
	for i := range len(data) {
		t.tail += data[i : i+1]
		t.tail = t.tail[max(0, len(t.tail)-len(pasteStart)):]
		switch {
		case !bracketed:
			t.pasting = false
		case strings.HasSuffix(t.tail, pasteStart):
			t.pasting = true
		case strings.HasSuffix(t.tail, pasteEnd):
			t.pasting = false
		}
		// An Escape that was sent before is a key of its own.
		if data[i] == '\r' && !t.pasting && (i == 0 || data[i-1] != 0x1b) {
			pressed = true
		}
	}
	return pressed
}
