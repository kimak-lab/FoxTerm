package sessions

import (
	"testing"

	"foxterm/internal/domain/session"
)

var boss = session.BotSender{Chat: "one", Address: "bot:boss/one"}

func (c *chat) fromBot(to, text string, allowed bool, want session.MessageState) {
	c.t.Helper()
	if got, err := c.SendFromBot(c.t.Context(), boss, to, text, allowed); err != nil || got != want {
		c.t.Fatalf("to %s: %q %v, not %q", to, got, err, want)
	}
}

func TestBotWritesToEveryProject(t *testing.T) {
	t.Parallel()
	c := newChat(t, true)
	for id, to := range map[string]string{"a": "shop/a", "c": "blog/c"} {
		if _, err := c.Answering(id, boss); err == nil {
			t.Error("it has not written yet")
		}
		c.fromBot(to, "work", false, session.MessageDelivered)
		c.delivered(id, boss.Address, "work")
		if i, err := c.Answering(id, boss); err != nil || i.Address() != to {
			t.Errorf("%+v %v", i, err)
		}
		if p, err := c.BotsOf(id); err != nil || len(p) != 1 || p[0].Name != boss.Address {
			t.Errorf("%+v %v", p, err)
		}
	}
	if _, err := c.Answering("a", session.BotSender{Chat: "two"}); err == nil {
		t.Error("another chat has not written")
	}
	for _, to := range []string{"shop/sh", "shop/far", "shop/none", "bot:boss/one"} {
		if _, err := c.SendFromBot(t.Context(), boss, to, "x", true); err == nil || err.Error() != session.ErrNoSession(to).Error() {
			t.Errorf("%s: %v", to, err)
		}
	}
	p, err := c.BotPeers(boss)
	if err != nil || len(p) != 3 || p[0].Name != "shop/a" || p[0].Last != session.MessageDelivered || p[1].Last != "" {
		t.Errorf("%+v %v", p, err)
	}
}

// What the user has allowed in the chat is not asked again in the terminal, also if a project wants that.
func TestBotMessageAllowedInTheChat(t *testing.T) {
	t.Parallel()
	c := newChat(t, false)
	c.cfg.MustConfirm = func(string) bool { return true }
	c.fromBot("shop/a", "allowed", true, session.MessageDelivered)
	c.delivered("a", boss.Address, "allowed")
	c.fromBot("shop/b", "not allowed", false, session.MessageAsking)
	if got := c.typed("b"); got != "" {
		t.Errorf("typed %q", got)
	}
	// Other text in the terminal would be sent as well, and the card did not show that.
	if err := c.Input("c", "my own", ""); err != nil {
		t.Fatal(err)
	}
	c.fromBot("blog/c", "allowed", true, session.MessageAsking)
}

func TestBotMessagesHaveNoLimitInARow(t *testing.T) {
	t.Parallel()
	c := newChat(t, true)
	for range session.MaxMessageChain * 2 {
		c.fromBot("shop/a", "go on", false, session.MessageDelivered)
		c.turn("a", session.Working)
		c.turn("a", session.Idle)
	}
}
