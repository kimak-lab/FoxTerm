package emulator

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"foxterm/internal/domain/session"
)

// contents describes everything of a terminal that later output can depend on.
func contents(t *Emulator) string {
	// Reading the view would hide what synchronized output holds back.
	t.Write([]byte("\x1b[?2026l"))
	pos := t.emu.CursorPosition()
	return fmt.Sprintf("%q cursor %d,%d hidden %v alt %v", t.emu.Render(), pos.X, pos.Y, t.emu.CursorHidden(), t.emu.IsAltScreen())
}

var screenInputs = map[string]string{
	"color":          "a\x1b[1;38;2;10;20;30;44mbold\x1b[4:3mx\x1b[22mnormal\x1b[K\r\n\x1b[31mred\x1b[mplain",
	"title and link": "a\x1b]2;title ✳ é\x07b\x1b]8;;https://example.com\x1b\\link\r\nmore\x1b]8;;\x07c",
	"emoji":          "日本語 é e\u0301 🎉 👨\u200d👩\u200d👧 🇮🇩 ❤\ufe0f end\r\n🎉🎉🎉🎉🎉🎉🎉🎉🎉🎉🎉🎉",
	"wrapped lines":  strings.Repeat("0123456789", 5) + "\r\n" + strings.Repeat("x", 20) + "\r\nend" + strings.Repeat("x", 20) + "\by",
	"full screen": "main \x1b[32mgreen\r\nsecond\x1b[?1049h\x1b[2J\x1b[H\x1b[44mfull\x1b[3;4Hscreen\x1b[?25l\x1b[m" +
		"\x1b[2;4r\x1b[4;1Hone\r\ntwo\r\nthree\x1b[r\x1b[6;1Hlast\x1b[?25h\x1b[?1049lback\r\nend",
	"scroll margins": "1\r\n2\r\n3\r\n4\r\n5\x1b[2;4r\x1b[4;1Ha\r\nb\r\nc\x1b[2;1H\x1bMd\x1b[?6h\x1b[1;1Horigin\x1b[2;2Hx\x1b[?6l\x1b[ry",
	"saved cursor":   "one\x1b[31m\x1b7\x1b[5;5H\x1b[mtwo\x1b8three\r\n\x1b[sfour\x1b[1;1H\x1b[ufive",
	"synchronized":   "old\x1b[?2026h\x1b[2J\x1b[Hnew \x1b[33mframe\r\nsecond\x1b[?2026l line",
	"line drawing":   "\x1b(0lqqk\r\nx\x1b(B x\x1b)0\x0ex\x0fx",
	"other modes":    "\x1b[?7l" + strings.Repeat("0123456789", 3) + "\x1b[?7h\r\nabc\x1b[1G\x1b[4hins\x1b[4lover",
	"invalid bytes":  "a\xffb\xe6\x97c\x1b\x1b[31md\x1b[3\x18e\x1b]2;x\x1af",
}

// A viewer can get a new screen between any two bytes of the output. What follows must then have
// the same result as in the emulator that got everything.
func TestScreenAtEveryByte(t *testing.T) {
	t.Parallel()
	for name, input := range screenInputs {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for cut := range len(input) + 1 {
				host := New(20, 6)
				host.Write([]byte(input[:cut]))
				s := host.Screen(session.AllHistory)
				viewer := New(s.Cols, s.Rows)
				viewer.Write([]byte(s.Data))
				host.Write([]byte(input[cut:]))
				viewer.Write([]byte(input[cut:]))
				if got, want := contents(viewer), contents(host); got != want {
					t.Errorf("after %q\n got %s\nwant %s\nscreen %q", input[:cut], got, want, s.Data)
					return
				}
			}
		})
	}
}

// The screen sent to the UI must look the same when written to an empty terminal.
func TestAttachRestoresScreen(t *testing.T) {
	for name, input := range map[string]string{
		"empty":           "",
		"color":           "\x1b[31mred\x1b[m plain\r\n\x1b[1mbold",
		"full line":       strings.Repeat("x", 45) + "\r\nend",
		"scrollback":      strings.Repeat("line\r\n", 30) + "end",
		"cursor":          "one\r\ntwo\x1b[1;2H",
		"full screen":     "main\r\n\x1b[?1049h\x1b[2J\x1b[3;4Hfull",
		"wide characters": "日本語 é 🎉\r\ndone",
	} {
		t.Run(name, func(t *testing.T) {
			src := New(20, 6)
			src.Write([]byte(input + "\x1b[?2004h\x1b[?1h\x1b[?1l"))
			s := src.Screen(session.AllHistory)
			dst := New(s.Cols, s.Rows)
			dst.Write([]byte(s.Data))

			if got, want := dst.emu.Render(), src.emu.Render(); got != want {
				t.Errorf("screen %q, want %q", got, want)
			}
			if got, want := dst.emu.CursorPosition(), src.emu.CursorPosition(); got != want {
				t.Errorf("cursor %v, want %v", got, want)
			}
			if got, want := dst.emu.Scrollback().Len(), src.emu.Scrollback().Len(); got != want {
				t.Errorf("scrollback %d, want %d", got, want)
			}
			if !dst.modes[2004] || dst.modes[1] || dst.emu.IsAltScreen() != src.emu.IsAltScreen() {
				t.Errorf("modes not restored: %v", dst.modes)
			}
		})
	}
}

// A program that sends queries must not make the emulator hang.
func TestQueriesAreAnsweredOnce(t *testing.T) {
	term := New(20, 5)
	replies := make(chan string, 8)
	go func() {
		buf := make([]byte, 256)
		for {
			n, err := term.emu.Read(buf)
			if err != nil {
				return
			}
			replies <- string(buf[:n])
		}
	}()
	term.Write([]byte("\x1b[?u\x1b[6n"))
	select {
	case r := <-replies:
		if r != "\x1b[1;1R" {
			t.Errorf("reply %q", r)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no reply")
	}
}

// xterm.js wraps lines padded with spaces to the edge as soon as the UI narrows the terminal,
// so only colored spaces may be sent at the end of a line.
func TestAttachTrimsBlankCells(t *testing.T) {
	term := New(20, 3)
	term.Write([]byte("one\r\n\x1b[44m  \x1b[m\r\n"))
	want := "one\x1b[m\r\n\x1b[44m  \x1b[m\x1b[m\r\n\x1b[m\x1b[3;1H"
	if got := term.Screen(session.AllHistory).Data; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// configure must reach a program that asks for the background color.
func TestConfigureTerminal(t *testing.T) {
	term := New(20, 5)
	replies := make(chan string, 8)
	go func() {
		buf := make([]byte, 256)
		for {
			n, err := term.emu.Read(buf)
			if err != nil {
				return
			}
			replies <- string(buf[:n])
		}
	}()
	defer term.emu.Close()
	want := func(part string) {
		t.Helper()
		select {
		case r := <-replies:
			if !strings.Contains(r, part) {
				t.Errorf("reply %q, want %q", r, part)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("no reply")
		}
	}
	term.Write([]byte(strings.Repeat("line\r\n", 3000) + "\x1b]11;?\a"))
	want("rgb:0a0a/0a0a/0a0a")
	if n := term.emu.Scrollback().Len(); n < 2900 {
		t.Fatalf("scrollback %d", n)
	}

	// Mode 2031 asks to be told when the background turns light or dark.
	term.Write([]byte("\x1b[?2031h"))
	term.Configure(session.Options{Light: true, Scrollback: 1000})
	want("\x1b[?997;2n")
	term.Write([]byte("\x1b]11;?\a"))
	want("rgb:ffff/ffff/ffff")
	if n := term.emu.Scrollback().Len(); n != 1000 {
		t.Errorf("scrollback %d", n)
	}
}
