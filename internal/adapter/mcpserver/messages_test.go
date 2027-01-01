package mcpserver

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"foxterm/internal/adapter/control"
	"foxterm/internal/domain/agenttools"
	"foxterm/internal/domain/bot"
	"foxterm/internal/domain/session"
	"foxterm/internal/fakecli"
	"foxterm/internal/infra/socket"
)

// TestMessages has a fake Claude and a fake Codex that send each other messages through the socket.
func TestMessages(t *testing.T) {
	t.Parallel()
	h, user, address := newSwitched(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	h.manager.Configure(session.Options{Claude: exe, Codex: exe, SkipConfirm: true})
	dir := folder(t, "shop-"+fakecli.Pastes)
	pids := map[session.Kind]int{}
	for _, kind := range session.AgentKinds {
		kind := session.Kind(kind)
		i, err := h.manager.Start(session.StartOptions{Kind: kind, Cwd: dir, Name: string(kind)})
		if err == nil {
			i, err = h.manager.WaitReady(t.Context(), i.Address())
		}
		if err != nil {
			t.Fatal(err)
		}
		screen, err := h.manager.Screen(i.Address(), 0)
		found := regexp.MustCompile(`pid=(\d+)`).FindStringSubmatch(screen)
		if err != nil || found == nil {
			t.Fatal(err, screen)
		}
		pids[kind], _ = strconv.Atoi(found[1])
	}
	as := func(kind session.Kind) {
		h.client = control.NewClient(address).As(func() control.Caller { return control.Caller{Child: true, Pids: []int{1 << 30, pids[kind]}} })
		h.mcp = connectWith(t, h.client, true, false, everyTool)
	}
	project := h.manager.List()[0].Project
	as(session.Claude)
	send := args{"to": project + "/codex", "message": "look at a.go"}
	// The settings of an earlier version could turn them off.
	user.set(agenttools.Choices{"list_peers": false, "send_message": false})
	h.want(`^`+project+`/codex\tcodex\tidle$`, "list_peers", args{})
	h.want(`^Delivered\.`, "send_message", send)
	h.want(`your last message: delivered`, "list_peers", args{})
	screen, err := h.manager.Screen(project+"/codex", 100)
	if err != nil || !regexp.MustCompile(`(?s)Message from the agent in `+project+`/claude, not from.*look at a\.go`).MatchString(strings.ReplaceAll(screen, "\n", " ")) {
		t.Fatalf("%v %s", err, screen)
	}
	as(session.Codex)
	h.want(`^Delivered\.`, "send_message", args{"to": project + "/claude", "message": "done"})

	// One that is not in a session.
	h.mcp = connectWith(t, control.NewClient(address).As(func() control.Caller { return control.Caller{Pids: []int{1 << 30}} }), true, false, everyTool)
	if text, isErr := h.call("send_message", send); !isErr || !strings.Contains(text, "Only an agent in a session") {
		t.Fatal(text)
	}
}

// fakeBots has the bot of each process. They hear nothing.
type fakeBots map[int]bot.Agent

func (b fakeBots) AgentOf(pids []int) (bot.Agent, bool) {
	for _, pid := range pids {
		if a, ok := b[pid]; ok {
			return a, true
		}
	}
	return bot.Agent{}, false
}

func (fakeBots) Allowed(_, _, _ string) bool { return false }
func (fakeBots) ChatAt(string) string        { return "" }
func (fakeBots) Hear(_, _, _ string) error   { return nil }

// chattingBots has one bot, whose user has allowed every message, and notes what it hears.
type chattingBots struct {
	fakeBots
	heard chan string
}

func (chattingBots) Allowed(_, _, _ string) bool { return true }
func (chattingBots) ChatAt(address string) string {
	for _, chat := range []string{"one", "two"} {
		if address == bot.Address("boss", chat) {
			return chat
		}
	}
	return ""
}
func (b chattingBots) Hear(chat, from, text string) error {
	b.heard <- chat + " " + from + " " + text
	return nil
}

// A bot gives work to a session and gets its answer, although the user has not turned on messages and wants to confirm.
func TestMessagesWithABot(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	dir, err := os.MkdirTemp("", "aci")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	address := filepath.Join(dir, "s")
	l, ok, err := socket.Listen(address)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	t.Cleanup(func() { l.Close() })
	bots := chattingBots{fakeBots{1 << 30: {Chat: "one", Name: "boss", Kind: session.Claude}}, make(chan string, 1)}
	go control.Serve(l, h.manager, bots, nil, nil, nil, agenttools.Choices(nil).On, func() {})

	i, err := h.manager.Start(session.StartOptions{Kind: session.Claude, Cwd: folder(t, "shop-"+fakecli.Pastes), Name: "fix"})
	if err == nil {
		i, err = h.manager.WaitReady(t.Context(), i.Address())
	}
	if err != nil {
		t.Fatal(err)
	}
	screen, err := h.manager.Screen(i.Address(), 0)
	found := regexp.MustCompile(`pid=(\d+)`).FindStringSubmatch(screen)
	if err != nil || found == nil {
		t.Fatal(err, screen)
	}
	pid, _ := strconv.Atoi(found[1])
	as := func(pid int) {
		h.client = control.NewClient(address).As(func() control.Caller { return control.Caller{Child: true, Pids: []int{pid}} })
		h.mcp = connectWith(t, h.client, true, false, everyTool)
	}
	to := args{"to": bot.Address("boss", "one"), "message": "done"}

	as(pid)
	if text, isErr := h.call("send_message", to); !isErr || !strings.Contains(text, "that has written to you") {
		t.Fatal("it writes to a bot by itself:", text)
	}
	as(1 << 30)
	h.want(`^`+i.Address()+`\tclaude\tidle$`, "list_peers", args{})
	h.want(`^Delivered\.`, "send_message", args{"to": i.Address(), "message": "fix the test"})
	h.want(`your last message: delivered`, "list_peers", args{})

	as(pid)
	h.want(`^bot:boss/one\tbot$`, "list_peers", args{})
	h.want(`^Delivered\.`, "send_message", to)
	if got := <-bots.heard; got != "one "+i.Address()+" done" {
		t.Error(got)
	}
	for _, other := range []string{"bot:boss/two", "bot:boss/none"} {
		if text, isErr := h.call("send_message", args{"to": other, "message": "x"}); !isErr || !strings.Contains(text, "that has written to you") {
			t.Error(other, text)
		}
	}
	if text, isErr := h.call("send_message", args{"to": "shop/other", "message": "x"}); !isErr || !strings.Contains(text, `There is no open session "shop/other"`) {
		t.Error(text)
	}
}
