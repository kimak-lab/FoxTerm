package botcli

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"foxterm/internal/domain/bot"
	"foxterm/internal/domain/session"
	"foxterm/internal/fakecli"
)

func TestMain(m *testing.M) {
	if !fakecli.Run() {
		os.Exit(m.Run())
	}
}

var both = []session.Kind{session.Claude, session.Codex}

// started is a bot whose events the test waits for.
type started struct {
	*testing.T
	bot.Process
	events chan bot.Event
}

func start(t *testing.T, l bot.Launch) *started {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if l.Program == "" {
		l.Program = exe
	}
	if l.Mode == "" {
		l.Mode = bot.Strict
	}
	if l.Folder == "" {
		l.Folder = t.TempDir()
	}
	s := &started{T: t, events: make(chan bot.Event, 1000)}
	s.Process, err = System{Env: append(os.Environ(), fakecli.FastExit, "CLAUDECODE=1")}.Start(l, func(e bot.Event) { s.events <- e })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Kill)
	return s
}

// until returns the texts of a turn, and the event that matches.
func (s *started) until(match func(bot.Event) bool) (text string, last bot.Event) {
	s.Helper()
	timeout := time.After(10 * time.Second)
	var order []string
	texts := map[string]string{}
	for {
		select {
		case e := <-s.events:
			id := ""
			switch e := e.(type) {
			case bot.Wrote:
				id = e.ID
				texts[id] += e.Text
			case bot.Finished:
				id = e.ID
				texts[id] = e.Text
			}
			if id != "" && !slices.Contains(order, id) {
				order = append(order, id)
			}
			text = ""
			for _, id := range order {
				text += texts[id]
			}
			if match(e) {
				return text, e
			}
			if x, ok := e.(bot.Exited); ok {
				s.Fatalf("it has exited: %+v", x.Why)
			}
		case <-timeout:
			s.Fatal("timed out")
		}
	}
}

func is[E bot.Event](e bot.Event) bool { _, ok := e.(E); return ok }

func (s *started) turn(text string) (string, *bot.Failure) {
	s.Helper()
	s.Send(text)
	answer, e := s.until(is[bot.Ended])
	return answer, e.(bot.Ended).Why
}

func TestTurns(t *testing.T) {
	for _, kind := range both {
		t.Run(string(kind), func(t *testing.T) {
			t.Parallel()
			folder := t.TempDir()
			s := start(t, bot.Launch{Kind: kind, Folder: folder, Instructions: "Be brief."})
			s.Send("Hi")
			_, e := s.until(is[bot.Started])
			if e.(bot.Started).Conversation == "" {
				t.Error("no conversation")
			}
			if text, e := s.until(is[bot.Ended]); text != "echo: Hi" || e.(bot.Ended).Why != nil {
				t.Errorf("%q, %+v", text, e)
			}
			if text, _ := s.turn(fakecli.BotRole); text != "Be brief." {
				t.Errorf("instructions: %q", text)
			}
			text, _ := s.turn(fakecli.BotProcess)
			if want := fmt.Sprintf(`pid=%d child=1 nested="" folder=`, s.Pid()); !strings.HasPrefix(text, want) {
				t.Errorf("%q, not %q", text, want)
			}
			s.Close()
			if _, e := s.until(is[bot.Exited]); e.(bot.Exited).Why != nil {
				t.Errorf("closed: %+v", e)
			}
		})
	}
}

func TestPermissions(t *testing.T) {
	for _, kind := range both {
		t.Run(string(kind), func(t *testing.T) {
			t.Parallel()
			s := start(t, bot.Launch{Kind: kind})
			for _, c := range []struct {
				message, want string
				allow         bool
			}{
				{fakecli.BotCommand, "It is removed.", true}, {fakecli.BotCommand, "Then I leave it.", false},
				{fakecli.BotEdit, "It says world now.", true}, {fakecli.BotEdit, "Then it stays.", false},
			} {
				s.Send(c.message)
				_, e := s.until(is[bot.Wants])
				w := e.(bot.Wants)
				if !w.Request.Complete || w.Tool == "" || (w.Request.Text == "rm x") == (len(w.Request.Changes) == 1) {
					t.Errorf("%+v", w)
				}
				s.Answer(w.ID, c.allow)
				s.Answer(w.ID, !c.allow)
				if text, _ := s.until(is[bot.Ended]); text != c.want {
					t.Errorf("%s, %t: %q", c.message, c.allow, text)
				}
			}
			s.Send(fakecli.BotStrange)
			s.until(is[bot.Declined])
			s.until(is[bot.Ended])
		})
	}
}

func TestInterrupt(t *testing.T) {
	for _, kind := range both {
		t.Run(string(kind), func(t *testing.T) {
			t.Parallel()
			s := start(t, bot.Launch{Kind: kind})
			for _, wait := range []func(bot.Event) bool{is[bot.Wrote], is[bot.Wants]} {
				message := fakecli.BotSilent
				if wait(bot.Wants{}) {
					message = fakecli.BotCommand
				}
				s.Send(message)
				s.until(wait)
				s.Interrupt()
				if _, e := s.until(is[bot.Ended]); e.(bot.Ended).Why == nil || e.(bot.Ended).Why.Reason != bot.ReasonStopped {
					t.Errorf("%s: %+v", message, e)
				}
			}
			// The next one is not stopped with it.
			if text, why := s.turn("Hi"); text != "echo: Hi" || why != nil {
				t.Errorf("%q, %+v", text, why)
			}
			s.Send(fakecli.BotDeaf)
			s.until(is[bot.Wrote])
			s.Interrupt()
			s.Kill()
			if _, e := s.until(is[bot.Exited]); e.(bot.Exited).Why != nil {
				t.Errorf("killed: %+v", e)
			}
		})
	}
}

func TestFailuresOfPrograms(t *testing.T) {
	for _, kind := range both {
		t.Run(string(kind), func(t *testing.T) {
			t.Parallel()
			s := start(t, bot.Launch{Kind: kind})
			for message, want := range map[string]bot.Reason{fakecli.BotSignIn: bot.ReasonSignIn, fakecli.BotLimit: bot.ReasonLimit} {
				if _, why := s.turn(message); why == nil || why.Reason != want {
					t.Errorf("%s: %+v", message, why)
				}
			}
			s.Send(fakecli.BotCrash)
			if _, e := s.until(is[bot.Exited]); e.(bot.Exited).Why == nil || e.(bot.Exited).Why.Text != "it broke" {
				t.Errorf("%+v", e)
			}

			s = start(t, bot.Launch{Kind: kind, Conversation: fakecli.BotGone})
			s.Send("Hi")
			_, e := s.until(func(e bot.Event) bool { return is[bot.Ended](e) || is[bot.Exited](e) })
			why := (*bot.Failure)(nil)
			switch e := e.(type) {
			case bot.Ended:
				why = e.Why
			case bot.Exited:
				why = e.Why
			}
			if why == nil || why.Reason != bot.ReasonLost {
				t.Errorf("gone: %+v", why)
			}

			_, err := System{}.Start(bot.Launch{Kind: kind, Program: "foxterm-does-not-exist", Folder: t.TempDir()}, func(bot.Event) {})
			if f := (*bot.Failure)(nil); !errors.As(err, &f) || f.Reason != bot.ReasonMissing {
				t.Errorf("missing: %v", err)
			}
		})
	}
	if _, err := (System{}).Start(bot.Launch{Kind: session.Shell}, func(bot.Event) {}); err == nil {
		t.Error("started a shell")
	}
}

func TestRoleOfAnOldConversation(t *testing.T) {
	for _, kind := range both {
		t.Run(string(kind), func(t *testing.T) {
			t.Parallel()
			s := start(t, bot.Launch{Kind: kind, Conversation: "before", Told: "old instructions", Instructions: "new ones"})
			if text, _ := s.turn(fakecli.BotRole); !strings.Contains(text, "new ones") {
				t.Errorf("%q", text)
			}
		})
	}
}

func TestLines(t *testing.T) {
	var got []string
	stopped := false
	l := &lines{take: func(b []byte) { got = append(got, string(b)) }, stop: func() { stopped = true }}
	for _, part := range []string{"a", "b\n\nc", "d\ne\nf"} {
		if n, err := l.Write([]byte(part)); n != len(part) || err != nil {
			t.Error(n, err)
		}
	}
	if fmt.Sprintf("%q", got) != `["ab" "" "cd" "e"]` {
		t.Errorf("%q", got)
	}
	if _, err := l.Write(make([]byte, maxLine+1)); err == nil || !stopped {
		t.Error("a line without an end was taken")
	}
}
