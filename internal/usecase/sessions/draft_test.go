package sessions

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"foxterm/internal/domain/session"
	"foxterm/internal/infra/agentcli"
	"foxterm/internal/infra/local"
	"foxterm/internal/infra/pty"
)

// newDelegated returns a session of an agent on another computer whose input goes nowhere, so that a
// test sees every byte.
func newDelegated(t *testing.T) (*Manager, *Delegated) {
	t.Helper()
	m, err := NewManager(Config{Ports: ports, Options: session.Options{SkipConfirm: true}})
	if err != nil {
		t.Fatal(err)
	}
	s := &record{
		id: "a", project: &project{name: "shop"}, state: *play(session.Event{Name: "SessionStart"}), pty: &pty.PTY{},
		spec: spec{Kind: session.Claude, Name: "a", Origin: &session.Origin{Device: "id", Name: "laptop"}},
		term: testTerminal(20, 5), input: newQueue(), changed: make(chan struct{}),
	}
	s.term.write([]byte("\x1b[?2004h"))
	m.sessions = append(m.sessions, s)
	d, err := m.DelegatedAt("id", "shop/a")
	if err != nil {
		t.Fatal(err)
	}
	return m, d
}

// typed returns what was typed since the last call.
func (d *Delegated) typed() string {
	d.s.input.mu.Lock()
	defer d.s.input.mu.Unlock()
	out := string(d.s.input.buf)
	d.s.input.buf = nil
	return out
}

func (d *Delegated) write(t *testing.T, text string) {
	t.Helper()
	if _, err := d.Write(text, false); err != nil {
		t.Fatal(err)
	}
}

func (d *Delegated) ask(t *testing.T) session.Info {
	t.Helper()
	i, err := d.Ask()
	if err != nil || i.Status != session.Confirm || i.Question == nil {
		t.Fatal(i, err)
	}
	return i
}

// settle waits until the text is delivered.
func (d *Delegated) settle(t *testing.T) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		d.m.mu.Lock()
		done := !d.s.delivering
		d.m.mu.Unlock()
		if done {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("not delivered")
		}
	}
}

// expect sends the open question and checks that exactly want arrives, and nothing before.
func (d *Delegated) expect(t *testing.T, a session.Answer, want string) {
	t.Helper()
	i := d.Info()
	if got := d.typed(); got != "" {
		t.Fatalf("typed before the user agreed: %q", got)
	}
	if i.Question == nil || i.Question.Text != want {
		t.Fatalf("the user is shown %+v, not %q", i.Question, want)
	}
	if err := d.m.Answer("a", i.ConfirmID, a); err != nil {
		t.Fatal(err)
	}
	d.settle(t)
	if got := d.typed(); got != pasted(want) {
		t.Fatalf("typed %q, want %q", got, want)
	}
	// The CLI takes the prompt, and finishes.
	for _, name := range []string{"UserPromptSubmit", "Stop"} {
		if err := d.m.Hook("a", session.Event{Name: name}); err != nil {
			t.Fatal(err)
		}
	}
}

var send = session.Answer{OK: true, Shown: true}

func TestDraftIsShownWhole(t *testing.T) {
	t.Parallel()
	_, d := newDelegated(t)
	d.write(t, " one\ntwo ")
	d.write(t, "three")
	if all, err := d.Write("four", false); err != nil || all != "one\ntwo\nthree\nfour" || d.Draft() != all {
		t.Fatalf("%q %v", all, err)
	}
	d.ask(t)
	d.expect(t, send, "one\ntwo\nthree\nfour")
	if d.Draft() != "" {
		t.Error("the draft is still there")
	}
	if _, err := d.Ask(); err == nil {
		t.Error("asked without text")
	}

	// As long as allowed, and not one character more.
	long := strings.Repeat("é", session.MaxDraft-2)
	d.write(t, long)
	if _, err := d.Write("ab", false); err == nil || d.Draft() != long {
		t.Error("a text that is too long was accepted, or changed the draft", err)
	}
	d.write(t, "a")
	d.ask(t)
	d.expect(t, send, long+"\na")

	d.write(t, "wrong")
	if all, err := d.Write("right", true); err != nil || all != "right" {
		t.Fatal(all, err)
	}
	d.ask(t)
	d.expect(t, send, "right")
}

func TestUnsentTextIsGone(t *testing.T) {
	t.Parallel()
	m, d := newDelegated(t)
	all := func(session.Info) bool { return true }
	for name, drop := range map[string]func(){
		"declined": func() {
			if err := m.Answer("a", d.ask(t).ConfirmID, session.Answer{}); err != nil || !d.Info().Declined {
				t.Error("not declined", err)
			}
		},
		"declined in an old window": func() {
			if err := m.Confirm("a", d.ask(t).ConfirmID, false); err != nil {
				t.Error(err)
			}
		},
		"withdrawn": func() {
			id := d.ask(t).ConfirmID
			m.Withdraw(all)
			if i := d.Info(); i.Status != session.Idle || i.Unsent != session.Withdrawn {
				t.Errorf("%+v", i)
			}
			if m.Answer("a", id, send) == nil {
				t.Error("a question was answered that is gone")
			}
		},
		"withdrawn before the question": func() { m.Withdraw(all) },
		"the user went on": func() {
			d.ask(t)
			_ = m.Hook("a", session.Event{Name: "UserPromptSubmit"})
			if i := d.Info(); i.Status != session.Working || i.Unsent != session.Withdrawn {
				t.Errorf("%+v", i)
			}
			_ = m.Hook("a", session.Event{Name: "Stop"})
		},
	} {
		d.write(t, "old")
		drop()
		if got := d.typed(); got != "" || d.Draft() != "" {
			t.Fatalf("%s: typed %q, draft %q", name, got, d.Draft())
		}
		d.write(t, "new")
		if i := d.Info(); i.Unsent != "" || i.Declined {
			t.Errorf("%s: %+v", name, i)
		}
		d.ask(t)
		d.expect(t, send, "new")
	}

	d.write(t, "keep")
	m.Withdraw(func(i session.Info) bool { return i.Origin.Device == "other" })
	if d.Draft() != "keep" {
		t.Error("the draft of another device was withdrawn")
	}
}

func TestDraftIsRefused(t *testing.T) {
	t.Parallel()
	m, d := newDelegated(t)
	d.write(t, "keep")
	for _, text := range []string{
		"", " \n", "/", "!ls", "/permissions", "a\x1b[201~b", "a\u202eb", "a\u200bb", "a\U000e0041b", "a\xffb",
	} {
		if _, err := d.Write(text, true); err == nil {
			t.Errorf("%q was accepted", text)
		}
	}
	if _, err := d.Write(" ", false); err == nil {
		t.Error("nothing was added")
	}
	if d.Draft() != "keep" {
		t.Errorf("the draft is %q", d.Draft())
	}

	// The text cannot change while the user reads it.
	d.ask(t)
	if _, err := d.Write("more", false); err == nil || d.Info().Question.Text != "keep" {
		t.Error("the question has changed", err)
	}
	if _, err := d.Ask(); err == nil {
		t.Error("asked twice")
	}
	m.Withdraw(func(session.Info) bool { return true })

	_ = m.Hook("a", session.Event{Name: "UserPromptSubmit"})
	_ = m.Hook("a", session.Event{Name: "PermissionRequest", Tool: "Bash", Key: "k"})
	if _, err := d.Write("yes", false); err == nil {
		t.Error("wrote during a permission dialog")
	}
	if _, err := d.Ask(); err == nil {
		t.Error("asked during a permission dialog")
	}
	if got := d.typed(); got != "" {
		t.Errorf("typed %q", got)
	}
}

func TestOtherTextInTheTerminal(t *testing.T) {
	t.Parallel()
	m, d := newDelegated(t)
	for name, typeRest := range map[string]func() error{
		"the user":                    func() error { return m.Input("a", "rest", "") },
		"an agent on this computer":   func() error { _, err := m.Type("shop/a", "rest"); return err },
		"a key of an agent over here": func() error { _, err := m.Key("shop/a", []string{"Up"}); return err },
	} {
		if err := typeRest(); err != nil {
			t.Fatal(name, err)
		}
		d.typed()
		d.write(t, "draft")
		i := d.ask(t)
		if !i.Question.Leftover || m.Answer("a", i.ConfirmID, send) == nil || d.typed() != "" {
			t.Fatalf("%s: sent with other text: %+v", name, i.Question)
		}
		// The user clears the input, which changes the question, and says so.
		if err := m.Input("a", "\x15", i.ConfirmID); err != nil {
			t.Fatal(err)
		}
		d.typed()
		if m.Answer("a", i.ConfirmID, session.Answer{OK: true, Shown: true, Empty: true}) == nil {
			t.Fatalf("%s: an answer from before the last key was accepted", name)
		}
		d.expect(t, session.Answer{OK: true, Shown: true, Empty: true}, "draft")
		if d.write(t, "x"); d.ask(t).Question.Leftover {
			t.Errorf("%s: still there after the CLI took the prompt", name)
		}
		m.Withdraw(func(session.Info) bool { return true })
	}
}

// Only what the CLI has reported to have taken is gone.
func TestLeftoverEnds(t *testing.T) {
	m, d := newDelegated(t)
	left := func(want bool, what string) {
		t.Helper()
		m.mu.Lock()
		defer m.mu.Unlock()
		if d.s.leftover != want {
			t.Errorf("%s: got %v", what, d.s.leftover)
		}
	}
	input := func(data string) {
		t.Helper()
		if err := m.Input("a", data, ""); err != nil {
			t.Fatal(err)
		}
	}
	hook := func(name string) { _ = m.Hook("a", session.Event{Name: name, Tool: "Bash", Key: "k"}) }

	input("\x1b[I")
	left(false, "focus")
	input("hello")
	left(true, "text")
	hook("UserPromptSubmit") // of a prompt that the CLI starts by itself
	hook("Stop")
	left(true, "another prompt")
	input("\r")
	left(true, "Enter that was not taken yet")
	hook("UserPromptSubmit")
	left(false, "taken")
	hook("PermissionRequest")
	input("y\r")
	left(false, "a dialog")
	hook("PostToolUse")
	input("next")
	left(true, "text while it works")
	hook("Stop")
	input("\rmore")
	hook("UserPromptSubmit")
	left(true, "text after Enter")
	hook("Stop")
	input("\r")
	hook("UserPromptSubmit")
	left(false, "taken")
	input("\x1b")
	left(true, "Escape can bring the prompt back")
	hook("Interrupt")

	input("\r")
	m.mu.Lock()
	d.s.entered = time.Now().Add(-2 * enterTimeout)
	m.mu.Unlock()
	hook("UserPromptSubmit")
	left(true, "taken much later")
}

// Enter in the terminal does not send a text that is not in the terminal, and neither does a window
// that cannot show it.
func TestOnlyTheWindowSendsADraft(t *testing.T) {
	m, d := newDelegated(t)
	d.write(t, "draft")
	i := d.ask(t)
	if m.Confirm("a", i.ConfirmID, true) == nil || m.Answer("a", i.ConfirmID, session.Answer{OK: true, Empty: true}) == nil {
		t.Error("sent without showing the text")
	}
	if err := m.Input("a", "\r", i.ConfirmID); err != nil {
		t.Fatal(err)
	}
	if got := d.typed(); got != "\r" || d.Info().Status != session.Confirm {
		t.Errorf("typed %q, status %s", got, d.Info().Status)
	}
	d.expect(t, send, "draft")

	// For an agent on this computer, Enter still answers.
	m.Configure(session.Options{})
	go m.Submit(t.Context(), "shop/a")
	id := ""
	for deadline := time.Now().Add(5 * time.Second); id == "" && time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		id = d.Info().ConfirmID
	}
	if err := m.Input("a", "\r", id); err != nil || id == "" || d.Info().Status != session.Working {
		t.Error(id, err, d.Info().Status)
	}
}

func TestTypingWhileDelivering(t *testing.T) {
	t.Parallel()
	m, d := newDelegated(t)
	d.write(t, "draft")
	if err := m.Answer("a", d.ask(t).ConfirmID, send); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"a", "b"} {
		if err := m.Input("a", key, ""); err != nil {
			t.Fatal(err)
		}
	}
	if i := d.Info(); i.Status != session.Working {
		t.Error(i.Status)
	}
	if _, err := m.Type("shop/a", "x"); err == nil {
		t.Error("an agent on this computer typed in between")
	}
	d.settle(t)
	if got := d.typed(); got != pasted("draft")+"ab" {
		t.Errorf("typed %q", got)
	}
	_ = m.Hook("a", session.Event{Name: "UserPromptSubmit"})
	_ = m.Hook("a", session.Event{Name: "Stop"})
	if d.write(t, "x"); !d.ask(t).Question.Leftover {
		t.Error("what the user typed was forgotten")
	}
}

func TestSessionChangesWhileDelivering(t *testing.T) {
	t.Parallel()
	m, d := newDelegated(t)
	d.write(t, "draft")
	if err := m.Answer("a", d.ask(t).ConfirmID, send); err != nil {
		t.Fatal(err)
	}
	time.Sleep(pasteDelay / 3)
	_ = m.Hook("a", session.Event{Name: "PermissionRequest", Tool: "Bash", Key: "k"})
	d.settle(t)
	if got := d.typed(); got != strings.TrimSuffix(pasted("draft"), "\r") {
		t.Errorf("typed %q", got)
	}
	if i := d.Info(); i.Unsent != session.Incomplete || i.Status != session.Permission {
		t.Errorf("%+v", i)
	}
	_ = m.Hook("a", session.Event{Name: "PostToolUse", Tool: "Bash", Key: "k"})
	if d.write(t, "x"); !d.ask(t).Question.Leftover {
		t.Error("the text that is still there was forgotten")
	}
}

func TestLinesNeedPaste(t *testing.T) {
	m, d := newDelegated(t)
	d.s.term.write([]byte("\x1b[?2004l"))
	d.write(t, "one\ntwo")
	if m.Answer("a", d.ask(t).ConfirmID, send) == nil || d.typed() != "" || d.Info().Status != session.Confirm {
		t.Error("each line would be submitted")
	}
}

// The question of an agent on this computer is not about the draft.
func TestDraftOutlivesOtherQuestion(t *testing.T) {
	m, d := newDelegated(t)
	m.Configure(session.Options{})
	d.write(t, "draft")
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	i, err := m.Submit(ctx, "shop/a")
	if err != nil || i.Status != session.Confirm || i.Question != nil {
		t.Fatal(i, err)
	}
	if err := m.Confirm("a", i.ConfirmID, false); err != nil || d.Draft() != "draft" {
		t.Errorf("%v, the draft is %q", err, d.Draft())
	}
	d.ask(t)
	d.expect(t, send, "draft")
}

// The title of Claude Code can show that a dialog may be open again, or was answered. It says nothing
// about the input.
func TestTitlesAndDrafts(t *testing.T) {
	t.Parallel()
	m, d := newDelegated(t)
	hook := func(name, agent string) {
		_ = m.Hook("a", session.Event{Name: name, Tool: "Bash", Key: "k", Agent: agent})
	}
	status := func(want session.Status) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); d.Info().Status != want; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("%s, not %s", d.Info().Status, want)
			}
		}
	}
	// answered is a dialog of a background agent that stays after the turn, and was answered.
	hook("UserPromptSubmit", "")
	hook("PermissionRequest", "x")
	hook("Stop", "")
	answered := func() {
		t.Helper()
		m.claudeTitle(d.s, "✳ task")
		status(session.Permission)
		m.claudeTitle(d.s, "◐ task")
		status(session.Idle)
	}

	// Work in the title does not mean that the CLI took what is typed.
	answered()
	if err := m.Input("a", "rest", ""); err != nil {
		t.Fatal(err)
	}
	if err := m.Input("a", "\r", ""); err != nil {
		t.Fatal(err)
	}
	m.claudeTitle(d.s, "◑ task")
	d.write(t, "draft")
	if !d.ask(t).Question.Leftover {
		t.Error("the title ended the leftover")
	}

	// The question cannot stay open over a dialog, and the text does not come back.
	d.typed()
	m.claudeTitle(d.s, "✳ task")
	if i := d.Info(); i.Status != session.Permission || i.Unsent != session.Withdrawn || i.Question != nil || d.Draft() != "" {
		t.Errorf("%+v, draft %q", i, d.Draft())
	}
	answered()
	if i := d.Info(); i.Status != session.Idle || i.Question != nil {
		t.Errorf("%+v", i)
	}

	// Enter is not pressed if a dialog may be open by then.
	d.write(t, "new")
	i := d.ask(t)
	if err := m.Answer("a", i.ConfirmID, session.Answer{OK: true, Shown: true, Empty: true}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(pasteDelay / 3)
	m.claudeTitle(d.s, "✳ task")
	d.settle(t)
	if got := d.typed(); got != strings.TrimSuffix(pasted("new"), "\r") || d.Info().Unsent != session.Incomplete {
		t.Errorf("typed %q, %+v", got, d.Info())
	}

	// After the turn, that dialog may not be there: a key that would answer it can be in the input.
	m.mu.Lock()
	d.s.leftover = false
	m.mu.Unlock()
	if err := m.Input("a", "y", ""); err != nil {
		t.Fatal(err)
	}
	answered()
	d.write(t, "x")
	if !d.ask(t).Question.Leftover {
		t.Error("a key that may be in the input was forgotten")
	}
}

// leftover asks about a draft, and reports whether the window warns about other text.
func (d *Delegated) leftover(t *testing.T) bool {
	t.Helper()
	d.write(t, "draft")
	return d.ask(t).Question.Leftover
}

func TestTextThatDoesNotShow(t *testing.T) {
	_, d := newDelegated(t)
	for _, r := range []rune{0xad, 0x34f, 0x115f, 0x1160, 0x180e, 0x200c, 0x200d, 0x206a, 0x206f, 0x3164, 0xfe00, 0xfe0e, 0xfe0f, 0xffa0, 0xfff9, 0x1d173, 0x1bca0, 0xe0100} {
		for _, text := range []string{"fix" + string(r) + " it", "fix " + string(r) + "it", "👩" + string([]rune{r, r}) + "💻", "می" + string([]rune{r, r}) + "خواهم", "─" + string(r) + "─", "👩" + string(r) + " x"} {
			if r == 0xfe0e || r == 0xfe0f {
				text = strings.ReplaceAll(text, "👩"+string(r)+" x", "a"+string(r))
			}
			if _, err := d.Write(text, true); err == nil {
				t.Errorf("%+q was accepted", text)
			}
		}
	}
	// What languages and emoji need is there.
	for _, text := range []string{"👩‍💻 ❤️‍🔥 👍🏽 🏳️‍🌈 👩‍⚕️ 1️⃣ ℹ️ ☎︎ ↔️ 〰️ ©️", "می‌خواهم کتابِ‌من", "क्‍ष र्‌क", "ᠰᠠᠢᠨ\u180b", "── … • →", "é ñ 工作 한국어", "a\tb\nc"} {
		if _, err := d.Write(text, true); err != nil || d.Draft() != text {
			t.Errorf("%+q: %v", text, err)
		}
	}
}

// Claude Code takes Enter after a backslash for a new line, so the text would stay in the terminal.
func TestDraftEndsWithBackslash(t *testing.T) {
	_, d := newDelegated(t)
	if _, err := d.Write("text \\ ", false); err == nil || d.Draft() != "" {
		t.Error("accepted")
	}
	d.write(t, `C:\work`)
}

// Codex can show again that it starts, with its prompt on the screen.
func TestKeysWhileCodexStartsServers(t *testing.T) {
	m, d := newDelegated(t)
	d.s.spec.Kind, d.s.state = session.Codex, session.NewState(session.Codex, "")
	idle := func() {
		t.Helper()
		m.title(d.s, session.Idle)
		for deadline := time.Now().Add(5 * time.Second); d.Info().Status != session.Idle; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal(d.Info().Status)
			}
		}
	}
	input := func(keys string) {
		t.Helper()
		if err := m.Input("a", keys, ""); err != nil || d.Info().Status != session.Starting {
			t.Fatal(err, d.Info().Status)
		}
	}
	input("1\x1b[A\r") // can only be the dialog about the folder
	idle()
	if d.leftover(t) {
		t.Error("the answer of the first dialog counts as text")
	}
	for name, start := range map[string]func(){
		"again": func() { m.title(d.s, session.Starting) },
		"for the first time": func() { // Codex shows Ready for a moment before it starts them
			d.s.state, d.s.shown = session.NewState(session.Codex, ""), session.Starting
			m.title(d.s, session.Idle)
			m.title(d.s, session.Starting)
		},
	} {
		m.Withdraw(func(session.Info) bool { return true })
		m.mu.Lock()
		d.s.leftover = false
		m.mu.Unlock()
		start()
		input("\x1b[A") // brings an earlier prompt back
		idle()
		if !d.leftover(t) {
			t.Errorf("%s: %q was typed at the prompt, but the window does not say so", name, d.typed())
		}
	}
}

// Without the marks in the title, a dialog counts as open until the tool is done.
func TestKeysAfterTheAnswer(t *testing.T) {
	const up, down = "\x1b[A", "\x1b[B"
	for name, c := range map[string]struct {
		dialogs int
		tool    string
		keys    []string
		want    bool
	}{
		"a number":              {1, "Bash", []string{"1"}, false},
		"a number and Enter":    {1, "Bash", []string{"1", "\r"}, false},
		"arrows and Enter":      {1, "Bash", []string{down, down, up, "\r"}, false},
		"at once":               {1, "Bash", []string{down + "\r"}, false},
		"two dialogs":           {2, "Bash", []string{"1", "\r"}, false},
		"2 can close both":      {2, "Bash", []string{"2", up}, true},
		"Down can close both":   {2, "Bash", []string{down, "\r", up}, true},
		"Shift+Tab answers":     {1, "Edit", []string{"\x1b[Z", up}, true},
		"several questions":     {1, "AskUserQuestion", []string{down, "\r", down, "\r", "\t", "1"}, false},
		"Up after it":           {1, "Bash", []string{"1", up}, true},
		"Up after it, at once":  {1, "Bash", []string{"1" + up}, true},
		"Up after Enter":        {1, "Bash", []string{down, "\r", up}, true},
		"Up after both dialogs": {2, "Bash", []string{"1", "1", up}, true},
	} {
		m, d := newDelegated(t)
		hook := func(event, tool string) { _ = m.Hook("a", session.Event{Name: event, Tool: tool, Key: "k"}) }
		hook("UserPromptSubmit", "")
		// An earlier dialog that was closed without a key changes nothing.
		hook("PermissionRequest", "Bash")
		hook("PostToolUse", "Bash")
		for range c.dialogs {
			hook("PermissionRequest", c.tool)
		}
		for _, keys := range c.keys {
			if err := m.Input("a", keys, ""); err != nil {
				t.Fatal(err)
			}
		}
		hook("PostToolBatch", "")
		hook("Stop", "")
		if got := d.leftover(t); got != c.want {
			t.Errorf("%s: the window warns: %v", name, got)
		}
	}
}

func TestEnterThatMakesALine(t *testing.T) {
	for name, keys := range map[string][]string{
		"one by one": {"rest ", "\\", "\r"}, "at once": {"rest \\\r"}, "after Backspace": {"rest \\x", "\x7f", "\r"}, "after Left": {"rest \\", "xy", "\x1b[D\x1b[D", "\r"}, "pasted": {session.PasteStart + "rest \\" + session.PasteEnd, "\r"},
	} {
		m, d := newDelegated(t)
		input := func(keys string) {
			t.Helper()
			if err := m.Input("a", keys, ""); err != nil {
				t.Fatal(err)
			}
		}
		for _, k := range keys {
			input(k)
		}
		_ = m.Hook("a", session.Event{Name: "UserPromptSubmit"}) // of a prompt that the CLI starts by itself
		_ = m.Hook("a", session.Event{Name: "Stop"})
		if !d.leftover(t) {
			t.Errorf("%s: the text is still in the input, but the window does not say so", name)
		}
		m.Withdraw(func(session.Info) bool { return true })
		input("\r") // now it is sent
		_ = m.Hook("a", session.Event{Name: "UserPromptSubmit"})
		_ = m.Hook("a", session.Event{Name: "Stop"})
		if d.leftover(t) {
			t.Errorf("%s: the text was sent, but the window still warns", name)
		}
	}
}

// Only the last character before Enter counts, and only since the last prompt.
func TestBackslashInsideOfText(t *testing.T) {
	m, d := newDelegated(t)
	for _, keys := range []string{`C:\work`, "\r", "ab\x7f\r"} {
		if err := m.Input("a", keys, ""); err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(keys, "\r") {
			_ = m.Hook("a", session.Event{Name: "UserPromptSubmit"})
			_ = m.Hook("a", session.Event{Name: "Stop"})
			if d.leftover(t) {
				t.Errorf("%q: the text was sent, but the window still warns", keys)
			}
			m.Withdraw(func(session.Info) bool { return true })
		}
	}
}

// A CLI can save the conversation when it gets a hangup. A second one could end it before it is done.
func TestOneHangup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("there are no signals")
	}
	dir := t.TempDir()
	out, bin := filepath.Join(dir, "out"), filepath.Join(dir, "claude")
	script := "#!/bin/bash\ntrap 'printf H >> " + out + "; end=1' HUP\nprintf R > " + out + "\n" +
		"for i in {1..200}; do sleep 0.05; [ -n \"$end\" ] && sleep 0.3 && break; done\n"
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	m, err := NewManager(Config{Ports: local.Ports(agentcli.Config{Hook: []string{"true"}, Env: os.Environ()}), Options: session.Options{Claude: bin}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Shutdown)
	p, err := m.CreateProject("shop", dir)
	if err != nil {
		t.Fatal(err)
	}
	read := func() string { b, _ := os.ReadFile(out); return string(b) }
	if _, err := m.StartDelegated(session.Origin{Device: "id"}, session.StartOptions{ProjectID: p.ID, Name: "a"}); err != nil {
		t.Fatal(err)
	}
	d, err := m.DelegatedAt("id", "shop/a")
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); read() != "R"; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("not started")
		}
	}
	if err := d.HangUp(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond) // two signals at once can arrive as one
	d.Stop()
	if got := read(); got != "RH" {
		t.Errorf("got %q", got)
	}
}

// The user can choose not to be asked. Then exactly the draft is typed, and nothing else changes.
func TestSendWithoutAsking(t *testing.T) {
	t.Parallel()
	m, d := newDelegated(t)
	m.cfg.OnAnswer = func(session.Info, bool) { t.Error("the user has answered nothing") }
	if _, _, err := d.Send(); err == nil {
		t.Error("sent without text")
	}
	for _, text := range []string{"one\ntwo", "three"} {
		d.write(t, text)
		if i, asked, err := d.Send(); err != nil || asked || i.Question != nil || i.Status != session.Working || i.Unsent != "" || d.Draft() != "" {
			t.Fatalf("%+v %v %v", i, asked, err)
		}
		if got := d.typed(); got != pasted(text) {
			t.Fatalf("typed %q", got)
		}
		if _, err := d.Write("more", false); err == nil {
			t.Error("wrote while it works")
		}
		_ = m.Hook("a", session.Event{Name: "UserPromptSubmit"})
		_ = m.Hook("a", session.Event{Name: "Stop"})
	}

	// Each line would be submitted. The draft stays.
	d.write(t, "one\ntwo")
	d.s.term.write([]byte("\x1b[?2004l"))
	if _, _, err := d.Send(); err == nil || d.typed() != "" || d.Draft() == "" || d.Info().Status != session.Idle {
		t.Errorf("%v %+v", err, d.Info())
	}
	d.s.term.write([]byte("\x1b[?2004h"))

	// Dialogs are still only for the user.
	_ = m.Hook("a", session.Event{Name: "PermissionRequest", Tool: "Bash", Key: "k"})
	if _, _, err := d.Send(); err == nil || d.typed() != "" {
		t.Error("sent during a permission dialog", err)
	}
	_ = m.Hook("a", session.Event{Name: "PostToolUse", Tool: "Bash", Key: "k"})

	d.s.spec.Origin.Moved = true
	if _, _, err := d.Send(); err != session.ErrMoved || d.typed() != "" {
		t.Error("sent in another folder", err)
	}
}

// Other text in the terminal would be sent as well, so the user is asked although they chose not to be.
func TestSendAsksAboutOtherText(t *testing.T) {
	t.Parallel()
	m, d := newDelegated(t)
	for name, typeRest := range map[string]func() error{
		"the user":                  func() error { return m.Input("a", "rest", "") },
		"an agent on this computer": func() error { _, err := m.Type("shop/a", "rest"); return err },
		"an interrupted prompt":     func() error { return m.Input("a", "\x1b", "") },
	} {
		if err := typeRest(); err != nil {
			t.Fatal(name, err)
		}
		d.typed()
		d.write(t, "draft")
		i, asked, err := d.Send()
		if err != nil || !asked || i.Status != session.Confirm || i.Question == nil || !i.Question.Leftover || i.Question.Text != "draft" {
			t.Fatalf("%s: %+v %v %v", name, i, asked, err)
		}
		if _, _, err := d.Send(); err == nil {
			t.Errorf("%s: sent while the user is asked", name)
		}
		if m.Answer("a", i.ConfirmID, send) == nil {
			t.Errorf("%s: sent before the input was checked", name)
		}
		d.expect(t, session.Answer{OK: true, Shown: true, Empty: true}, "draft")
	}

	// A command that the CLI does not report may have left a menu open.
	d.write(t, "/clear")
	if _, asked, err := d.Send(); asked || err != nil {
		t.Fatal(asked, err)
	}
	if i := d.Wait(t.Context(), session.ForDone, 2*sendTimeout); i.Status != session.Idle {
		t.Fatalf("%+v", i)
	}
	d.typed()
	d.write(t, "next")
	if _, asked, err := d.Send(); !asked || err != nil || d.typed() != "" {
		t.Error(asked, err)
	}
}

// The agent does not look at the screen before Prompt submits, so the user has to if there may be more on it.
func TestPromptAsksAboutOtherText(t *testing.T) {
	t.Parallel()
	m, d := newDelegated(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if i, err := m.Prompt(ctx, "shop/a", "one"); err != nil || i.Status != session.Working || d.typed() != pasted("one") {
		t.Fatal(i.Status, err)
	}
	for _, name := range []string{"UserPromptSubmit", "Stop"} {
		if err := m.Hook("a", session.Event{Name: name}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := m.Prompt(ctx, "shop/a", " / "); err == nil || d.typed() != "" {
		t.Error("opened the list of commands", err)
	}

	if err := m.Input("a", "rest", ""); err != nil {
		t.Fatal(err)
	}
	d.typed()
	short, stop := context.WithTimeout(ctx, 2*pasteDelay)
	defer stop()
	i, err := m.Prompt(short, "shop/a", "two")
	if got := d.typed(); err != nil || i.Status != session.Confirm || got != strings.TrimSuffix(pasted("two"), "\r") {
		t.Fatalf("%s %v, typed %q", i.Status, err, got)
	}
	if _, err := m.Prompt(ctx, "shop/a", "three"); err == nil || d.typed() != "" {
		t.Error("typed while the user is asked", err)
	}
}

func TestPromptThatIsNotSubmitted(t *testing.T) {
	t.Parallel()
	m, d := newDelegated(t)
	time.AfterFunc(pasteDelay/3, func() {
		_ = m.Hook("a", session.Event{Name: "PermissionRequest", Tool: "Bash", Key: "k"})
	})
	_, err := m.Prompt(t.Context(), "shop/a", "one")
	if err == nil || !strings.Contains(err.Error(), "typed, but not submitted") {
		t.Error(err)
	}
	if got := d.typed(); got != strings.TrimSuffix(pasted("one"), "\r") {
		t.Errorf("typed %q", got)
	}
}

func TestSessionChangesWhileSending(t *testing.T) {
	t.Parallel()
	m, d := newDelegated(t)
	d.write(t, "draft")
	time.AfterFunc(pasteDelay/3, func() {
		_ = m.Input("a", "x", "")
		_ = m.Hook("a", session.Event{Name: "PermissionRequest", Tool: "Bash", Key: "k"})
	})
	i, asked, err := d.Send()
	if err != nil || asked || i.Unsent != session.Incomplete || i.Status != session.Permission {
		t.Errorf("%+v %v %v", i, asked, err)
	}
	if got := d.typed(); got != strings.TrimSuffix(pasted("draft"), "\r")+"x" {
		t.Errorf("typed %q", got)
	}
}

// Ctrl+Enter in Claude Code sends what is in the input, so it answers a question like Enter does.
func TestSendNow(t *testing.T) {
	ask := func(t *testing.T, m *Manager, d *Delegated) string {
		t.Helper()
		m.Configure(session.Options{})
		go m.Submit(t.Context(), "shop/a")
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
			if id := d.Info().ConfirmID; id != "" {
				return id
			}
		}
		t.Fatal("no question")
		return ""
	}

	t.Run("answers the question", func(t *testing.T) {
		m, d := newDelegated(t)
		id := ask(t, m, d)
		if m.Input("a", sendNow, "") == nil || d.typed() != "" {
			t.Error("sent without the question")
		}
		if err := m.Input("a", sendNow, id); err != nil || d.typed() != sendNow || d.Info().Status != session.Working {
			t.Error(err, d.Info().Status)
		}
	})
	t.Run("in two parts", func(t *testing.T) {
		m, d := newDelegated(t)
		id := ask(t, m, d)
		if err := m.Input("a", sendNow[:1], id); err != nil || d.Info().Status != session.Confirm {
			t.Error(err, d.Info().Status)
		}
		if err := m.Input("a", sendNow[1:], id); err != nil || d.typed() != sendNow || d.Info().Status != session.Working {
			t.Error(err, d.Info().Status)
		}
	})
	t.Run("not in Codex", func(t *testing.T) {
		m, d := newDelegated(t)
		d.s.spec.Kind = session.Codex
		id := ask(t, m, d)
		if err := m.Input("a", sendNow, id); err != nil || d.typed() != sendNow || d.Info().Status != session.Confirm {
			t.Error(err, d.Info().Status)
		}
	})
	t.Run("empties the input", func(t *testing.T) {
		m, d := newDelegated(t)
		for _, data := range []string{"hello", sendNow} {
			if err := m.Input("a", data, ""); err != nil {
				t.Fatal(err)
			}
		}
		_ = m.Hook("a", session.Event{Name: "UserPromptSubmit"})
		if d.s.leftover {
			t.Error("the prompt that was sent still counts as typed")
		}
	})
	t.Run("does nothing in a dialog", func(t *testing.T) {
		m, d := newDelegated(t)
		_ = m.Hook("a", session.Event{Name: "PermissionRequest", Tool: "Bash", Key: "k"})
		waiting := d.s.state.Unanswered()
		if err := m.Input("a", sendNow, ""); err != nil || d.typed() != sendNow {
			t.Error(err)
		}
		if d.s.leftover || waiting == 0 || d.s.state.Unanswered() != waiting {
			t.Errorf("leftover %v, %d of %d not answered", d.s.leftover, d.s.state.Unanswered(), waiting)
		}
	})
	t.Run("while a text is typed", func(t *testing.T) {
		m, d := newDelegated(t)
		d.write(t, "draft")
		if err := m.Answer("a", d.ask(t).ConfirmID, send); err != nil {
			t.Fatal(err)
		}
		if err := m.Input("a", sendNow, ""); err != nil {
			t.Fatal(err)
		}
		d.settle(t)
		if got := d.typed(); got != pasted("draft")+sendNow {
			t.Errorf("typed %q", got)
		}
		_ = m.Hook("a", session.Event{Name: "UserPromptSubmit"})
		if d.s.leftover {
			t.Error("the prompt that was sent still counts as typed")
		}
	})
}

// taken is a shared draft that SendShared can take. It counts how often it did.
type taken int

func (n *taken) take() error { *n++; return nil }

// share sends a text like a shared draft, and returns the error. Nothing may be typed or taken then.
func (d *Delegated) share(t *testing.T, text string, empty bool) error {
	t.Helper()
	var n taken
	deliver, err := d.m.SendShared("a", session.Seat{}, text, empty, n.take)
	if err != nil {
		if got := d.typed(); got != "" || n != 0 {
			t.Fatalf("typed %q and took %d times, with %v", got, n, err)
		}
		return err
	}
	if unsent := deliver(); unsent != "" || n != 1 {
		t.Fatal(unsent, n)
	}
	return nil
}

// A shared draft is held to what the draft of an agent is held to.
func TestSharedDraftIsCheckedLikeADraft(t *testing.T) {
	t.Parallel()
	for _, text := range []string{
		"", "  \n ", "!rm -rf .", "  !ls", "/permissions", "/config x", "/perm", "/", "hidden\u200btext", "back\u202eward",
		"a\u2028b", "bell\a", "end\x1b[201~\r", "carriage\rreturn", "one\x9btwo", "bad\xffbytes", `ends with \`, strings.Repeat("é", session.MaxDraft+1),
	} {
		m, d := newDelegated(t)
		if _, err := d.Write(text, false); err == nil && strings.TrimSpace(text) != "" {
			t.Errorf("an agent can write %q", text)
		}
		if d.share(t, text, true) == nil {
			t.Errorf("a shared draft can send %q", text)
		}
		if d.typed() != "" || m.info(d.s).Status != session.Idle {
			t.Errorf("%q changed the session", text)
		}
	}

	_, d := newDelegated(t)
	// Exactly the text, without the space around it, like the draft of an agent.
	if err := d.share(t, " fix 😀\n\ttwo \n", false); err != nil {
		t.Fatal(err)
	}
	if got := d.typed(); got != pasted("fix 😀\n\ttwo") {
		t.Fatalf("typed %q", got)
	}
	if i := d.Info(); i.Status != session.Working || d.s.state.SentByAgent() {
		t.Fatal(i.Status, d.s.state.SentByAgent())
	}
	if err := d.share(t, "again", false); err == nil {
		t.Fatal("sent while the session works")
	}
}

func TestSharedDraftIsSentOnlyWhileTheSessionWaits(t *testing.T) {
	t.Parallel()
	for name, prepare := range map[string]func(*Manager, *Delegated){
		"permission": func(m *Manager, _ *Delegated) {
			_ = m.Hook("a", session.Event{Name: "PermissionRequest", Tool: "Bash"})
		},
		"question": func(m *Manager, _ *Delegated) {
			_ = m.Hook("a", session.Event{Name: "PermissionRequest", Tool: "AskUserQuestion"})
		},
		"working": func(m *Manager, _ *Delegated) { _ = m.Hook("a", session.Event{Name: "UserPromptSubmit"}) },
		"starting": func(_ *Manager, d *Delegated) {
			d.s.state = session.NewState(d.s.spec.Kind, "")
		},
		"ended": func(_ *Manager, d *Delegated) { d.s.dead = true },
		"the text of an agent is waiting": func(_ *Manager, d *Delegated) {
			d.write(t, "from the agent")
			d.ask(t)
		},
		"another person has control": func(m *Manager, _ *Delegated) {
			if err := m.InputFrom("a", session.Seat{Person: session.Person{ID: "rani", Name: "Rani"}}, "", "x", ""); err != nil {
				t.Fatal(err)
			}
		},
		"an agent is typing": func(_ *Manager, d *Delegated) { d.s.sending.Lock() },
	} {
		m, d := newDelegated(t)
		prepare(m, d)
		d.typed()
		if err := d.share(t, "go on", true); err == nil {
			t.Error("sent:", name)
		} else if name == "another person has control" && !strings.Contains(err.Error(), "Rani has control") {
			t.Error(err)
		}
	}

	// A dialog that opens after the text was typed gets no Enter.
	m, d := newDelegated(t)
	var n taken
	deliver, err := m.SendShared("a", session.Seat{}, "go on", false, n.take)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan session.Unsent)
	go func() { done <- deliver() }()
	time.Sleep(pasteDelay / 3)
	_ = m.Hook("a", session.Event{Name: "PermissionRequest", Tool: "Bash"})
	if unsent := <-done; unsent != session.Incomplete {
		t.Fatal(unsent)
	}
	if got := d.typed(); got != session.PasteStart+"go on"+session.PasteEnd {
		t.Fatalf("typed %q", got)
	}
	// The user was not told anything on behalf of an agent.
	if i := d.Info(); i.Unsent != "" {
		t.Error(i.Unsent)
	}

	// Neither does a session that another person has taken control of meanwhile.
	m, d = newDelegated(t)
	rani := session.Seat{Person: session.Person{ID: "rani", Name: "Rani"}}
	if deliver, err = m.SendShared("a", rani, "go on", false, n.take); err != nil {
		t.Fatal(err)
	}
	go func() { done <- deliver() }()
	time.Sleep(pasteDelay / 3)
	m.mu.Lock()
	m.claimLocked(d.s, session.Seat{})
	m.mu.Unlock()
	if unsent := <-done; unsent != session.Incomplete || strings.Contains(d.typed(), "\r") {
		t.Fatal(unsent)
	}
}

// Text that was typed before would be sent with the draft, so the sender has to say that there is none. A
// draft of an agent that was not asked about yet stays, and waits while a shared one does.
func TestSharedDraftAndOtherText(t *testing.T) {
	t.Parallel()
	m, d := newDelegated(t)
	d.write(t, "from the agent")
	if err := m.Input("a", "typed before", ""); err != nil {
		t.Fatal(err)
	}
	d.typed()
	if err := d.share(t, "go on", false); !errors.Is(err, session.ErrLeftover) {
		t.Fatal(err)
	}
	if err := d.share(t, "go on", true); err != nil {
		t.Fatal(err)
	}
	if got := d.typed(); got != pasted("go on") {
		t.Fatalf("typed %q", got)
	}
	if d.Draft() != "from the agent" {
		t.Fatalf("the draft of the agent is %q", d.Draft())
	}
	_ = m.Hook("a", session.Event{Name: "UserPromptSubmit"})
	_ = m.Hook("a", session.Event{Name: "Stop"})

	// The take can fail, and nothing happens then.
	if _, err := m.SendShared("a", session.Seat{}, "go on", true, func() error { return errors.New("changed") }); err == nil || d.typed() != "" || d.Info().Status != session.Idle {
		t.Fatal(err)
	}

	m.SharedAsked("a", true)
	if _, err := d.Ask(); err == nil || d.typed() != "" {
		t.Fatal("the agent asked while a shared draft waits")
	}
	if _, _, err := d.Send(); err == nil || d.typed() != "" {
		t.Fatal("the agent sent while a shared draft waits")
	}
	m.SharedAsked("a", false)
	d.ask(t)
	d.expect(t, session.Answer{OK: true, Shown: true, Empty: true}, "from the agent")
}
