package session

import (
	"regexp"
	"strings"
)

const (
	// A terminal puts these around pasted text for a program that asks for it.
	PasteStart = "\x1b[200~"
	PasteEnd   = "\x1b[201~"
	// sendNow is Ctrl+X Ctrl+S, which the window sends for Ctrl+Enter in Claude Code. It submits the
	// input and the queued messages right away.
	sendNow = "\x18\x13"
)

// Typing follows what is typed into a program, to tell when Enter is pressed.
type Typing struct {
	pasting bool
	// tail has the last bytes, because the start or end of a paste can arrive in parts.
	tail string
}

// Pasting reports whether a paste has started that has not ended.
func (t *Typing) Pasting() bool { return t.pasting }

// Enter takes the next input and reports whether it presses Enter. Line breaks in a paste do not, if
// the program tells pasted text apart (bracketed is true), and neither does Alt+Enter, which starts
// a new line.
func (t *Typing) Enter(data string, bracketed bool) bool {
	pressed := false
	for i := range len(data) {
		t.tail += data[i : i+1]
		t.tail = t.tail[max(0, len(t.tail)-len(PasteStart)):]
		switch {
		case !bracketed:
			t.pasting = false
		case strings.HasSuffix(t.tail, PasteStart):
			t.pasting = true
		case strings.HasSuffix(t.tail, PasteEnd):
			t.pasting = false
		}
		// An Escape that was sent before is a key of its own.
		if data[i] == '\r' && !t.pasting && (i == 0 || data[i-1] != 0x1b) {
			pressed = true
		}
	}
	return pressed
}

// AsEnter returns the input with Enter in place of sendNow, to follow what is typed into an AI CLI. A dialog
// ignores sendNow, so there it is left out.
func (t *Typing) AsEnter(kind Kind, dialog bool, data string) string {
	if kind != Claude {
		return data
	}
	enter := "\r"
	if dialog {
		enter = ""
	}
	// The user can also press the two keys one after the other.
	if strings.HasSuffix(t.tail, sendNow[:1]) && strings.HasPrefix(data, sendNow[1:]) {
		data = enter + data[1:]
	}
	return strings.ReplaceAll(data, sendNow, enter)
}

var (
	// reports are what a terminal sends by itself: focus, mouse, and answers to queries.
	reports = regexp.MustCompile(`\x1b\[[IO]|\x1b\[<\d+;\d+;\d+[Mm]|\x1b\[\d+;\d+;\d+M|(?s:\x1b\[M...)|` +
		`\x1b\[[?>=][\d;]*(?:c|u|n|R|\$y)|\x1b\[\d+;\d+R|\x1b\[0n|\x1b[\]P][^\x07\x1b]*(?:\x07|\x1b\\)`)
	// dialogKeys are the keys for a dialog, and dialogKey is the first of them.
	dialogKeys = regexp.MustCompile(`^(?:\x1b[\[O][A-DZ]|[ \t\r0-9yYnN])+$`)
	dialogKey  = regexp.MustCompile(`^(?:\x1b[\[O][A-DZ]|[ \t\r0-9yYnN])`)
	// answerKey answers a dialog. Shift+Tab allows all edits.
	answerKey = regexp.MustCompile(`^(?:[\r0-9yYnN]|\x1b[\[O]Z)$`)
)

// Typed reports whether input has anything that the user typed. Only that gives control of the typing, and the size back to the app window: a
// terminal also reports by itself that it got or lost the focus, or what the mouse does over it.
func Typed(data string) bool { return TypedKeys(data) != "" }

// TypedKeys returns the input without what the terminal sends by itself.
func TypedKeys(data string) string { return reports.ReplaceAllString(data, "") }

// leavesText reports whether keys can leave something in the input of a CLI, where it would be
// submitted with the next prompt. In a dialog, the keys that answer it do not. Escape and Ctrl+C do
// everywhere, because a CLI can put an interrupted prompt back.
func leavesText(keys string, dialog bool) bool {
	return strings.Trim(keys, "\r") != "" && !(dialog && dialogKeys.MatchString(keys))
}
