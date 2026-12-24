package session

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func play(events ...Event) *state {
	s := newState(spec{Kind: Claude})
	for _, e := range events {
		s.apply(e)
	}
	return &s
}

func TestStatus(t *testing.T) {
	started := Event{Name: "SessionStart", Source: "startup"}
	prompt := Event{Name: "UserPromptSubmit"}
	stop := Event{Name: "Stop"}
	ask := func(key string) Event { return Event{Name: "PermissionRequest", Tool: "Bash", Key: key} }
	askAgent := Event{Name: "PermissionRequest", Tool: "Bash", Key: "a", Agent: "x"}
	done := func(key string) Event { return Event{Name: "PostToolUse", Tool: "Bash", Key: key} }
	notice := Event{Name: "Notification", Notification: "permission_prompt", Message: "jaringan"}
	question := Event{Name: "PermissionRequest", Tool: toolQuestion, Key: "a"}

	for name, c := range map[string]struct {
		events []Event
		want   Status
	}{
		"awal":                         {nil, Starting},
		"siap":                         {[]Event{started}, Idle},
		"bekerja":                      {[]Event{started, prompt}, Working},
		"selesai":                      {[]Event{started, prompt, stop}, Idle},
		"satu dari dua izin":           {[]Event{started, prompt, ask("a"), ask("b"), done("a")}, Permission},
		"semua izin":                   {[]Event{started, prompt, ask("a"), ask("b"), done("a"), done("b")}, Working},
		"tool lain selesai":            {[]Event{started, prompt, ask("a"), done("lain")}, Permission},
		"izin subagent bertahan":       {[]Event{started, prompt, askAgent, stop}, Permission},
		"subagent selesai":             {[]Event{started, prompt, askAgent, stop, {Name: "SubagentStop", Agent: "x"}}, Idle},
		"notifikasi izin":              {[]Event{started, prompt, notice, done("lain")}, Permission},
		"notifikasi berakhir":          {[]Event{started, prompt, notice, stop}, Idle},
		"notifikasi lain":              {[]Event{started, prompt, {Name: "Notification", Notification: "idle_prompt"}}, Working},
		"pertanyaan":                   {[]Event{started, prompt, question}, Question},
		"pertanyaan dijawab":           {[]Event{started, prompt, question, {Name: "PostToolUse", Tool: toolQuestion, Key: "b"}}, Working},
		"pertanyaan bersama izin":      {[]Event{started, prompt, question, ask("b")}, Permission},
		"rencana":                      {[]Event{started, prompt, {Name: "PermissionRequest", Tool: toolPlan}}, Permission},
		"compact di tengah giliran":    {[]Event{started, prompt, {Name: "SessionStart", Source: "compact"}}, Working},
		"berakhir":                     {[]Event{started, {Name: "SessionEnd"}}, Ended},
		"clear membuka sesi baru":      {[]Event{started, {Name: "SessionEnd"}, {Name: "SessionStart", Source: "clear"}}, Idle},
		"interupsi membatalkan dialog": {[]Event{started, prompt, ask("a"), {Name: "Interrupt"}}, Idle},
	} {
		if got := play(c.events...).status(); got != c.want {
			t.Errorf("%s: %s, seharusnya %s", name, got, c.want)
		}
	}
	if got := play(started, prompt, Event{Name: "StopFailure", Error: "rate_limit"}).err; got != "rate_limit" {
		t.Errorf("error = %q", got)
	}
}

// Hanya percakapan yang sudah berisi prompt yang bisa dilanjutkan.
func TestResumableConversation(t *testing.T) {
	start := func(source, id string) Event { return Event{Name: "SessionStart", Source: source, SessionID: id} }
	prompt := func(id string) Event { return Event{Name: "UserPromptSubmit", SessionID: id} }
	for name, c := range map[string]struct {
		events []Event
		want   string
	}{
		"tanpa prompt":             {[]Event{start("startup", "a")}, ""},
		"setelah prompt":           {[]Event{start("startup", "a"), prompt("a")}, "a"},
		"clear":                    {[]Event{start("startup", "a"), prompt("a"), start("clear", "b")}, ""},
		"clear lalu prompt":        {[]Event{start("startup", "a"), prompt("a"), start("clear", "b"), prompt("b")}, "b"},
		"resume tanpa prompt":      {[]Event{start("resume", "c")}, "c"},
		"compact":                  {[]Event{start("startup", "a"), prompt("a"), start("compact", "d")}, "d"},
		"compact tanpa prompt":     {[]Event{start("startup", "a"), start("compact", "a")}, ""},
		"berakhir tetap tersimpan": {[]Event{start("startup", "a"), prompt("a"), {Name: "SessionEnd"}}, "a"},
	} {
		if got := play(c.events...).conversation; got != c.want {
			t.Errorf("%s: %q, seharusnya %q", name, got, c.want)
		}
	}
}

func TestGuard(t *testing.T) {
	for _, text := range []string{"halo\ndunia;", "/compact", "a ! b"} {
		if err := checkSend(Idle, text); err != nil {
			t.Errorf("%q ditolak: %v", text, err)
		}
	}
	for _, text := range []string{"", " ", "!ls", "  !ls", "/permissions", "/PERMIS", "/", "/config x", "a\x1b[201~b", "a\u009bb"} {
		if checkSend(Idle, text) == nil {
			t.Errorf("%q seharusnya ditolak", text)
		}
	}
	for _, s := range []Status{Starting, Working, Question, Permission, Ended, Saved} {
		if checkSend(s, "halo") == nil {
			t.Errorf("send saat %s seharusnya ditolak", s)
		}
	}
	for _, s := range []Status{Starting, Permission, Ended, Saved} {
		if checkKey(s, "Enter") == nil || checkKey(s, "Escape") == nil {
			t.Errorf("key saat %s seharusnya ditolak", s)
		}
	}
	if checkKey(Working, "Enter") == nil || checkKey(Working, "Escape") != nil || checkKey(Question, "Enter") != nil {
		t.Error("aturan key salah")
	}
}

func TestChildEnv(t *testing.T) {
	got := ChildEnv([]string{"CLAUDECODE=1", "CLAUDE_CODE_MESSAGING_TOKEN=x", "TMUX=y", "TERM=dumb", "CLAUDE_CONFIG_DIR=/c", "PATH=/bin"})
	want := []string{"CLAUDE_CONFIG_DIR=/c", "PATH=/bin", "TERM=xterm-256color", "COLORTERM=truecolor", ChildMarker + "=1"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
}

// claude yang dijalankan pengguna di shell bukan sesi anak.
func TestShellEnvHasNoChildMarker(t *testing.T) {
	got := ShellEnv([]string{"CLAUDECODE=1", ChildMarker + "=1", "PATH=/bin"})
	if want := []string{"PATH=/bin", "TERM=xterm-256color", "COLORTERM=truecolor"}; !slices.Equal(got, want) {
		t.Errorf("got %q", got)
	}
}

func TestParseHook(t *testing.T) {
	parse := func(s string) Event {
		e, err := ParseHook(strings.NewReader(s))
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	a := parse(`{"hook_event_name":"PermissionRequest","tool_name":"Bash","tool_input":{"command":"rm x","z":1}}`)
	b := parse(`{"hook_event_name":"PostToolUse","tool_name":"Bash","tool_input":{"z":1,"command":"rm x"}}`)
	if a.Key == "" || a.Key != b.Key || a.Detail != "rm x" || b.Detail != "" {
		t.Errorf("a=%+v b=%+v", a, b)
	}
}

// Layar yang dikirim ke UI harus menghasilkan tampilan yang sama di terminal kosong.
func TestAttachRestoresScreen(t *testing.T) {
	for name, input := range map[string]string{
		"kosong":         "",
		"warna":          "\x1b[31mmerah\x1b[m biasa\r\n\x1b[1mtebal",
		"baris penuh":    strings.Repeat("x", 45) + "\r\nakhir",
		"scrollback":     strings.Repeat("baris\r\n", 30) + "akhir",
		"kursor":         "satu\r\ndua\x1b[1;2H",
		"layar penuh":    "utama\r\n\x1b[?1049h\x1b[2J\x1b[3;4Hpenuh",
		"karakter lebar": "日本語 é 🎉\r\nselesai",
	} {
		t.Run(name, func(t *testing.T) {
			src := newTerminal(20, 6)
			src.write([]byte(input + "\x1b[?2004h\x1b[?1h\x1b[?1l"))
			s := src.attach()
			dst := newTerminal(s.Cols, s.Rows)
			dst.write([]byte(s.Data))

			if got, want := dst.emu.Render(), src.emu.Render(); got != want {
				t.Errorf("layar %q, seharusnya %q", got, want)
			}
			if got, want := dst.emu.CursorPosition(), src.emu.CursorPosition(); got != want {
				t.Errorf("kursor %v, seharusnya %v", got, want)
			}
			if got, want := dst.emu.Scrollback().Len(), src.emu.Scrollback().Len(); got != want {
				t.Errorf("scrollback %d, seharusnya %d", got, want)
			}
			if !dst.modes[2004] || dst.modes[1] || dst.emu.IsAltScreen() != src.emu.IsAltScreen() {
				t.Errorf("mode tidak pulih: %v", dst.modes)
			}
		})
	}
}

func TestOutputSequence(t *testing.T) {
	term := newTerminal(20, 5)
	term.write([]byte("sebelum"))
	if p, _ := term.take(); p != nil {
		t.Fatal("keluaran dikirim padahal UI belum menyambung")
	}
	first := term.attach()
	term.write([]byte("a"))
	term.write([]byte("b"))
	if p, seq := term.take(); string(p) != "ab" || seq != first.Seq+1 {
		t.Fatalf("%q %d", p, seq)
	}
	term.write([]byte("c"))
	if again := term.attach(); again.Seq != first.Seq+1 || !strings.Contains(again.Data, "sebelumabc") {
		t.Fatalf("%+v", again)
	}
	if p, _ := term.take(); p != nil {
		t.Fatal("keluaran yang sudah ada di layar dikirim dua kali")
	}
}

// Program yang mengirim query tidak boleh membuat emulator macet.
func TestQueriesAreAnsweredOnce(t *testing.T) {
	term := newTerminal(20, 5)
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
	term.write([]byte("\x1b[?u\x1b[6n"))
	select {
	case r := <-replies:
		if r != "\x1b[1;1R" {
			t.Errorf("balasan %q", r)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("tidak ada balasan")
	}
}

// xterm.js melipat baris yang berisi spasi sampai tepi begitu UI menyempitkan terminal,
// jadi hanya spasi berwarna yang boleh dikirim di ujung baris.
func TestAttachTrimsBlankCells(t *testing.T) {
	term := newTerminal(20, 3)
	term.write([]byte("satu\r\n\x1b[44m  \x1b[m\r\n"))
	want := "satu\x1b[m\r\n\x1b[44m  \x1b[m\x1b[m\r\n\x1b[m\x1b[3;1H"
	if got := term.attach().Data; got != want {
		t.Errorf("%q, seharusnya %q", got, want)
	}
}
