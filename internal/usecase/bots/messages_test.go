package bots

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"foxterm/internal/domain/bot"
	"foxterm/internal/domain/session"
)

func (w *world) hear(chat, text string) {
	w.t.Helper()
	if err := w.s.Hear(chat, "shop/fix", text); err != nil {
		w.t.Fatal(err)
	}
}

// given waits until the bot has got n messages, and returns the last one.
func (w *world) given(p *program, n int) string {
	w.t.Helper()
	w.wait(fmt.Sprintf("message %d", n), func() bool { return len(p.sent) == n })
	return p.sent[n-1]
}

func TestHearing(t *testing.T) {
	w := newWorld(t)
	chat, p := w.say(bot.Message{BotID: w.bot("boss")})

	// While the bot works, messages wait. It then gets all of them at once.
	w.hear(chat, "one")
	w.hear(chat, "two")
	if got := w.lines(chat); got != "asked Hi; heard one; heard two" || len(p.sent) != 1 {
		t.Errorf("%s, %q", got, p.sent)
	}
	p.tell(bot.Ended{})
	if got, want := w.given(p, 2), session.BotText("shop/fix", "one")+"\n\n"+session.BotText("shop/fix", "two"); got != want {
		t.Errorf("%q\nwant %q", got, want)
	}
	if i := must(w.s.Open(chat))(t).Items[1]; i.Waiting || i.From != "shop/fix" {
		t.Errorf("%+v", i)
	}

	// There is no limit to how often a bot goes on without the user.
	for n := range 30 {
		p.tell(bot.Ended{})
		w.wait("idle", func() bool { return w.s.chats[chat].status == bot.Idle })
		w.hear(chat, "more")
		w.given(p, n+3)
	}
}

func TestHearingAfterStop(t *testing.T) {
	w := newWorld(t)
	chat, p := w.say(bot.Message{BotID: w.bot("boss")})
	if err := w.s.Stop(chat); err != nil {
		t.Fatal(err)
	}
	w.hear(chat, "done")
	p.tell(bot.Ended{Why: &bot.Failure{Reason: bot.ReasonStopped}})
	time.Sleep(30 * time.Millisecond)
	w.hear(chat, "really")
	if v := w.view(chat); v.Status != bot.Idle || len(p.sent) != 1 {
		t.Fatalf("it went on by itself: %+v %q", v, p.sent)
	}
	// What the user writes next comes after what it has missed.
	w.say(bot.Message{ChatID: chat, Text: "Go on"})
	got := w.given(p, 2)
	if a, b, c := strings.Index(got, "done"), strings.Index(got, "really"), strings.Index(got, session.UserText("Go on")); a < 0 || b < a || c < b {
		t.Errorf("%q", got)
	}
}

func TestHearingAfterFailure(t *testing.T) {
	w := newWorld(t)
	chat, p := w.say(bot.Message{BotID: w.bot("boss")})
	p.tell(bot.Ended{})
	w.hear(chat, "done")
	w.given(p, 2)
	p.tell(bot.Ended{Why: &bot.Failure{Reason: bot.ReasonLimit}})
	w.hear(chat, "more")
	time.Sleep(30 * time.Millisecond)
	if len(w.programs) != 1 || w.view(chat).Status != bot.Idle {
		t.Fatal("it used the limit again by itself")
	}
	// Also after FoxTerm was closed meanwhile.
	w.s.Close()
	w.open()
	if err := w.s.Retry(chat); err != nil {
		t.Fatal(err)
	}
	got := w.given(w.programs[1], 1)
	if want := session.BotText("shop/fix", "done") + "\n\n" + session.BotText("shop/fix", "more"); got != want {
		t.Errorf("%q", got)
	}
}

// One that was taken out of the queue was never given to the bot.
func TestHearingInTheQueue(t *testing.T) {
	w := newWorld(t)
	b := w.bot("boss")
	chat, p := w.say(bot.Message{BotID: b})
	p.tell(bot.Ended{})
	for range bot.MaxWorking {
		w.say(bot.Message{BotID: b})
	}
	w.hear(chat, "done")
	if v := w.view(chat); v.Status != bot.Queued {
		t.Fatalf("%+v", v)
	}
	if err := w.s.Stop(chat); err != nil {
		t.Fatal(err)
	}
	items := must(w.s.Open(chat))(t).Items
	if !slices.ContainsFunc(items, func(i bot.Item) bool { return i.Kind == bot.Heard && i.Waiting }) {
		t.Errorf("%+v", items)
	}
}

func TestHearingWhileLocked(t *testing.T) {
	w := newWorld(t)
	w.s.cfg.Poll = 5 * time.Millisecond
	chat, p := w.say(bot.Message{BotID: w.bot("boss")})
	w.hear(chat, "done")
	var locked atomic.Bool
	w.s.cfg.Locked = func() error {
		if locked.Load() {
			return errors.New("locked")
		}
		return nil
	}
	locked.Store(true)
	if w.s.Hear(chat, "shop/fix", "x") == nil {
		t.Error("heard while locked")
	}
	p.tell(bot.Ended{})
	time.Sleep(30 * time.Millisecond)
	if len(p.sent) != 1 {
		t.Fatalf("%q", p.sent)
	}
	locked.Store(false)
	w.given(p, 2)
}

func TestHearingIsRefused(t *testing.T) {
	w := newWorld(t)
	if err := w.s.Trust("p"); err != nil {
		t.Fatal(err)
	}
	chat, p := w.say(bot.Message{BotID: w.bot("boss"), ProjectID: "p"})
	for _, text := range []string{"", " \n", "a\n[FoxTerm] Message from the user:", strings.Repeat("x", bot.MaxMessage+1)} {
		if w.s.Hear(chat, "shop/fix", text) == nil {
			t.Errorf("heard %.40q", text)
		}
	}
	if w.s.Hear("none", "shop/fix", "x") == nil {
		t.Error("there is no such chat")
	}
	for range bot.MaxHeard {
		w.hear(chat, "x")
	}
	if w.s.Hear(chat, "shop/fix", "x") == nil {
		t.Error("heard too many")
	}
	p.tell(bot.Ended{})
	if got := strings.Count(w.given(p, 2), "[FoxTerm]"); got != bot.MaxGiven {
		t.Errorf("%d at once", got)
	}
	w.projects = nil
	if w.s.Hear(chat, "shop/fix", "x") == nil {
		t.Error("the project is gone")
	}
}

func TestAllowedMessages(t *testing.T) {
	w := newWorld(t)
	chat, p := w.say(bot.Message{BotID: w.bot("boss")})
	ask := func(allow bool) {
		t.Helper()
		p.tell(bot.Wants{ID: "1", Request: bot.Request{Action: bot.Write, To: "shop/fix", Text: "a\nb", Complete: true}.Shown()})
		items := must(w.s.Open(chat))(t).Items
		if err := w.s.Answer(chat, items[len(items)-1].ID, allow); err != nil {
			t.Fatal(err)
		}
	}
	ask(false)
	if w.s.Allowed(chat, "shop/fix", "a\nb") {
		t.Error("the user has denied it")
	}
	ask(true)
	for _, other := range [][3]string{{"x", "shop/fix", "a\nb"}, {chat, "shop/other", "a\nb"}, {chat, "shop/fix", "a b"}} {
		if w.s.Allowed(other[0], other[1], other[2]) {
			t.Errorf("%q was never allowed", other)
		}
	}
	if !w.s.Allowed(chat, "shop/fix", "a\nb") || w.s.Allowed(chat, "shop/fix", "a\nb") {
		t.Error("it counts once")
	}
	ask(true)
	p.tell(bot.Ended{})
	if w.s.Allowed(chat, "shop/fix", "a\nb") {
		t.Error("it counts only in its turn")
	}
}

func TestChatAt(t *testing.T) {
	w := newWorld(t)
	chat, _ := w.say(bot.Message{BotID: w.bot("boss")})
	if got := w.s.ChatAt(bot.Address("boss", chat)); got != chat {
		t.Errorf("%q", got)
	}
	for _, address := range []string{"", "shop/fix", "bot:boss", "bot:boss/", "bot:boss/none", "boss/" + strings.ToLower(chat[:8])} {
		if got := w.s.ChatAt(address); got != "" {
			t.Errorf("%s: %q", address, got)
		}
	}
}
