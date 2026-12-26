package session

import (
	"slices"
	"testing"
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
		var typed Typing
		var got []bool
		for _, data := range c.input {
			got = append(got, typed.Enter(data, !c.plain))
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestTyped(t *testing.T) {
	for data, want := range map[string]bool{
		"": false, "\x1b[I": false, "\x1b[O": false, "\x1b[<35;4;7M": false, "\x1b[<64;4;7M\x1b[<64;4;7M": false,
		"a": true, "\r": true, "\x03": true, "\x1b": true, "\x1b[A": true, "\x1b\r": true, "\x1b[Ix": true,
		PasteStart + PasteEnd: true,
	} {
		if Typed(data) != want {
			t.Errorf("%q: got %v", data, !want)
		}
	}
}

func TestWhatLeavesText(t *testing.T) {
	for keys, want := range map[string][2]bool{ // at the prompt, and in a dialog
		"":                            {false, false},
		"\r":                          {false, false},
		"\x1b[I":                      {false, false},
		"\x1b[O\x1b[I":                {false, false},
		"\x1b[<64;10;20M\x1b[<0;1;2m": {false, false},
		"\x1b[M !!":                   {false, false},
		"\x1b[?1;2c\x1b[>0;276;0c":    {false, false},
		"\x1b[12;40R":                 {false, false},
		"\x1b]11;rgb:0/0/0\x1b\\":     {false, false},
		"y":                           {true, false},
		"\x1b[B\x1b[B\r":              {true, false},
		"\x1bOA":                      {true, false},
		"2\r":                         {true, false},
		"\x1b":                        {true, true},
		"\x03":                        {true, true},
		"\x1b[Ihello":                 {true, true},
		"no, do it another way":       {true, true},
		PasteStart + "1" + PasteEnd:   {true, true},
		PasteStart + "a\r" + PasteEnd: {true, true},
	} {
		rest := TypedKeys(keys)
		if got := [2]bool{leavesText(rest, false), leavesText(rest, true)}; got != want {
			t.Errorf("%q: got %v, want %v", keys, got, want)
		}
	}
}
