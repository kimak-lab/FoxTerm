package session

import (
	"fmt"
	"slices"
	"strings"
	"sync"

	"charm.land/cvt"
	"github.com/charmbracelet/x/ansi"
)

const scrollbackLines = 10_000

// restorableModes adalah mode DEC yang harus dipulihkan saat UI menyambung ulang:
// tombol panah aplikasi, mouse, fokus, dan bracketed paste.
var restorableModes = []int{1, 1000, 1002, 1003, 1004, 1005, 1006, 1015, 1016, 2004}

// terminal menyimpan layar di sisi Go, supaya sesi tetap terbaca oleh MCP tanpa UI dan
// UI bisa menyambung kapan saja. Emulator ini juga satu-satunya yang menjawab query
// terminal dari program; xterm.js di UI tidak ikut menjawab.
type terminal struct {
	mu         sync.Mutex
	emu        *cvt.Emulator
	modes      map[int]bool
	cols, rows int
	// out adalah keluaran yang belum dikirim ke UI. Hanya diisi saat ada UI yang menyambung.
	out      []byte
	attached bool
	seq      uint64
}

func newTerminal(cols, rows int) *terminal {
	t := &terminal{emu: cvt.NewEmulator(cols, rows), modes: map[int]bool{}, cols: cols, rows: rows}
	t.emu.SetScrollbackSize(scrollbackLines)
	track := func(on bool) cvt.CsiHandler {
		return func(params ansi.Params) bool {
			for i := range params {
				if mode, _, ok := params.Param(i, 0); ok && slices.Contains(restorableModes, mode) {
					t.modes[mode] = on
				}
			}
			return false // lanjut ke handler bawaan
		}
	}
	t.emu.RegisterCsiHandler(ansi.Command('?', 0, 'h'), track(true))
	t.emu.RegisterCsiHandler(ansi.Command('?', 0, 'l'), track(false))
	t.emu.RegisterEscHandler('c', func() bool { clear(t.modes); return false })
	// xterm.js mengirim tombol dalam format biasa, jadi protokol keyboard Kitty tidak diakui.
	t.emu.RegisterCsiHandler(ansi.Command('?', 0, 'u'), func(ansi.Params) bool { return true })
	return t
}

func (t *terminal) write(p []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	_, _ = t.emu.Write(p)
	if t.attached {
		t.out = append(t.out, p...)
	}
}

// take mengambil keluaran yang tertunda beserta nomor urutnya.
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

// Screen adalah isi terminal yang bisa ditulis ke emulator kosong berukuran sama.
type Screen struct {
	Data string `json:"data"`
	// Seq adalah nomor keluaran terakhir yang sudah termasuk di Data.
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

// trimLine membuang spasi tak berwarna di ujung baris. Bila ikut dikirim, baris selebar
// layar itu akan melipat begitu UI menyempitkan terminal.
func trimLine(rendered string) string {
	return strings.TrimRight(rendered, " \r") + "\x1b[m"
}

// text mengembalikan layar sebagai teks polos, didahului history baris scrollback.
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
