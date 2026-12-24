package session

import (
	"slices"
	"testing"

	"foxterm/internal/pty"
)

func TestTypingEnter(t *testing.T) {
	const paste = "\x1b[200~one\rtwo\r\x1b[201~"
	for _, c := range []struct {
		name  string
		input []string
		plain bool // the program does not tell pasted text apart
		want  []bool
	}{
		{name: "enter", input: []string{"\r"}, want: []bool{true}},
		{name: "enter with other keys", input: []string{"y\r", "\rx", "a\rb"}, want: []bool{true, true, true}},
		{name: "no enter", input: []string{"yes", "\n", "\x1b[A", ""}, want: []bool{false, false, false, false}},
		{name: "a new line", input: []string{"\x1b\r"}, want: []bool{false}},
		{name: "escape before", input: []string{"\x1b", "\r"}, want: []bool{false, true}},
		{name: "paste", input: []string{paste, "\r"}, want: []bool{false, true}},
		{name: "enter after paste", input: []string{paste + "\r"}, want: []bool{true}},
		{name: "enter before paste", input: []string{"\r" + paste}, want: []bool{true}},
		{name: "paste in parts", input: []string{"\x1b[20", "0~a\r", "b\r\x1b[2", "01~", "\r"}, want: []bool{false, false, false, false, true}},
		{name: "paste without brackets", input: []string{"one\rtwo"}, want: []bool{true}},
		{name: "brackets that mean nothing", input: []string{paste, "\r"}, plain: true, want: []bool{true, true}},
	} {
		var typed typing
		var got []bool
		for _, data := range c.input {
			got = append(got, typed.enter(data, !c.plain))
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

// Pasted lines are text for the program, so they must not answer the question of an agent.
func TestPasteDoesNotConfirm(t *testing.T) {
	m, err := NewManager(Config{})
	if err != nil {
		t.Fatal(err)
	}
	s := &session{
		id: "a", project: &project{}, state: *play(Event{Name: "SessionStart"}), pty: &pty.PTY{},
		term: newTerminal(20, 5), input: newQueue(), changed: make(chan struct{}), submission: asking, confirmID: "question",
	}
	m.sessions = append(m.sessions, s)
	s.term.write([]byte("\x1b[?2004h"))

	const paste = "\x1b[200~one\rtwo\x1b[201~"
	if err := m.Input("a", paste, ""); err != nil {
		t.Fatal(err)
	}
	if i := m.info(s); i.Status != Confirm || i.ConfirmID != "question" {
		t.Fatalf("%+v", i)
	}
	if m.Input("a", "x\r", "") == nil {
		t.Error("Enter was accepted without the question")
	}
	if got := string(s.input.buf); got != paste {
		t.Errorf("typed %q", got)
	}
	if err := m.Input("a", "y\r", "question"); err != nil {
		t.Fatal(err)
	}
	if i := m.info(s); i.Status != Working || i.ConfirmID != "" {
		t.Errorf("%+v", i)
	}
}
