package session

import (
	"fmt"
	"strings"
	"testing"
)

// contents describes everything of a terminal that later output can depend on.
func contents(t *terminal) string {
	// Reading the view would hide what synchronized output holds back.
	t.write([]byte("\x1b[?2026l"))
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
				host := newTerminal(20, 6)
				host.write([]byte(input[:cut]))
				s := look(t, host)
				viewer := newTerminal(s.Cols, s.Rows)
				viewer.write([]byte(s.Data))
				host.write([]byte(input[cut:]))
				viewer.write([]byte(input[cut:]))
				if got, want := contents(viewer), contents(host); got != want {
					t.Errorf("after %q\n got %s\nwant %s\nscreen %q", input[:cut], got, want, s.Data)
					return
				}
			}
		})
	}
}
