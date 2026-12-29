package host

import (
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/session"
	"foxterm/internal/fakecli"
)

// approvedGuest is guest for a member with any role. If the owner has to compare the code first, they do.
func (s *sharing) approvedGuest(org, member string) *device {
	s.t.Helper()
	d, _ := s.guest(org, member, nil)
	eventually(s.t, "the guest is in, or waits", func() bool {
		var a api.ApprovalState
		return d.last(api.Approval, &a) && (!a.Waiting || len(s.server.State().Requests) == 1)
	})
	if list := s.server.State().Requests; len(list) == 1 {
		if r := list[0]; !r.Full || r.Relayed || r.Code != d.tls.Code || r.Member != member {
			s.t.Fatalf("%+v", r)
		}
		if err := s.server.ApproveGuest(list[0].ID); err != nil {
			s.t.Fatal(err)
		}
	}
	return d
}

func (s *sharing) take(match func(access.Grant) bool) {
	s.t.Helper()
	if err := s.store.Take(match); err != nil {
		s.t.Fatal(err)
	}
}

func TestProposer(t *testing.T) {
	s := newShared(t, "acme", "other")
	s.useFakeShell()
	p, secret := s.named("opened"), s.named("secret")
	cli, hidden := s.terminal(p, session.Claude), s.terminal(secret, session.Claude)
	s.idle(cli.ID)
	s.shareAs("acme", "rani", p, access.Proposer)
	s.shareAs("other", "eve", p, access.Proposer)
	s.share("acme", "budi", p)
	var mu sync.Mutex
	var events []access.Event
	s.server.cfg.Sharing.OnEvent = func(e access.Event) { mu.Lock(); events = append(events, e); mu.Unlock() }
	var asked []api.News
	s.server.cfg.OnNews = func(n api.News) { mu.Lock(); asked = append(asked, n); mu.Unlock() }
	owner, _ := s.approved("Laptop")
	rani, budi, eve := s.approvedGuest("acme", "rani"), s.approvedGuest("acme", "budi"), s.approvedGuest("other", "eve")

	if err := budi.call(api.DraftOpen, api.DraftOpenArgs{Terminal: cli.ID}, nil); err == nil || err.Code != api.NoRight {
		t.Errorf("who may only watch opens a draft: %+v", err)
	}
	if err := rani.call(api.DraftOpen, api.DraftOpenArgs{Terminal: hidden.ID}, nil); err == nil || err.Code != api.NotFound {
		t.Errorf("a draft in another project: %+v", err)
	}
	x, y, z := owner.openDraft(cli.ID), rani.openDraft(cli.ID), eve.openDraft(cli.ID)
	y.must(0, `[[0,"fix the cart"]]`)
	x.shows("fix the cart")
	cursor := y.args(1)
	cursor.Cursor = &api.DraftSelection{Anchor: 3, Head: 3}
	rani.must(api.DraftPush, cursor, nil)
	eventually(t, "somebody of another organization has no name", func() bool {
		list := eve.states(cli.ID)
		return len(list) > 0 && len(list[len(list)-1].Cursors) == 1 && list[len(list)-1].Cursors[0].Person == api.Person{ID: "other", Name: "Somebody else"} && list[len(list)-1].Cursors[0].Who == "other"
	})
	z.shows("fix the cart")
	eventually(t, "the owner sees who it is", func() bool {
		list := owner.states(cli.ID)
		return len(list) > 0 && len(list[len(list)-1].Cursors) == 1 && list[len(list)-1].Cursors[0].Person.Name == "RANI"
	})

	// They ask, and only the owner sends.
	if err := rani.call(api.DraftSend, api.DraftSendArgs{Terminal: cli.ID, Draft: y.opened.Draft, Version: 1, Text: "fix the cart", Empty: true}, nil); err == nil || err.Code != api.NoRight {
		t.Errorf("a proposer sends: %+v", err)
	}
	rani.must(api.DraftAsk, api.DraftAskArgs{Terminal: cli.ID, Draft: y.opened.Draft}, nil)
	eventually(t, "the owner is asked", func() bool { mu.Lock(); defer mu.Unlock(); return len(asked) == 1 && asked[0].By.Name == "RANI" })
	if got := s.lastMessage(cli.ID); got != "" {
		t.Fatal("sent by asking:", got)
	}

	// Without the share, nothing more of the draft arrives, and nobody waits for it.
	s.take(func(g access.Grant) bool { return g.Member == "rani" })
	eventually(t, "the guest is out", func() bool { return rani.hasEnded(0) })
	eventually(t, "nobody waits", func() bool {
		s.server.drafts.mu.Lock()
		defer s.server.drafts.mu.Unlock()
		return len(s.server.drafts.drafts[cli.ID].asks) == 0 && len(s.server.drafts.drafts[cli.ID].subs) == 2
	})
	mu.Lock()
	defer mu.Unlock()
	i := slices.IndexFunc(events, func(e access.Event) bool { return e.Event == "draft-ask" })
	if i < 0 || events[i].Guest.Member != "rani" || events[i].ProjectID != p.ID || events[i].GuestDevice == "" || events[i].Time.IsZero() {
		t.Errorf("%+v", events)
	}
}

// Another role than before counts at once, also on a connection that is open.
func TestRoleGoesDown(t *testing.T) {
	s := newShared(t, "acme")
	s.useFakeShell()
	p := s.named("opened")
	cli := s.terminal(p, session.Claude)
	s.shareAs("acme", "rani", p, access.Proposer)
	rani := s.approvedGuest("acme", "rani")
	rani.openDraft(cli.ID)
	s.share("acme", "rani", p)
	if err := rani.call(api.DraftOpen, api.DraftOpenArgs{Terminal: cli.ID}, nil); err == nil || err.Code != api.NoRight {
		t.Errorf("%+v", err)
	}
	s.shareAs("acme", "rani", p, access.Proposer)
	rani.openDraft(cli.ID)
	if err := s.store.Tell("work", "acme", access.Policy{MaxRole: access.Viewer}, nil); err != nil {
		t.Fatal(err)
	}
	if err := rani.call(api.DraftOpen, api.DraftOpenArgs{Terminal: cli.ID}, nil); err == nil || err.Code != api.NoRight {
		t.Errorf("the policy does not count: %+v", err)
	}
	if rani.hasEnded(100 * time.Millisecond) {
		t.Error("who may still watch is disconnected")
	}
}

func TestFullAccess(t *testing.T) {
	s := newShared(t, "acme")
	s.useFakeShell()
	var mu sync.Mutex
	var told []string // the organization
	s.server.cfg.Sharing.OnEvent = func(e access.Event) {
		if mu.Lock(); e.Guest != nil && strings.HasPrefix(e.Event, "control-") {
			told = append(told, e.Event+" "+e.Guest.Member)
		}
		mu.Unlock()
	}
	p := s.named("opened")
	shell := s.shell(p, "a")
	s.share("acme", "rani", p)
	before := s.approvedGuest("acme", "rani")
	if len(s.server.State().Requests) != 0 {
		t.Fatal("who may only watch waits in the same network")
	}
	s.shareAs("acme", "rani", p, access.Full)
	eventually(t, "the device that was not compared is out", func() bool { return before.hasEnded(0) })

	rani := s.approvedGuest("acme", "rani")
	rani.must("projects", struct{}{}, nil)
	rani.must("watch", api.WatchArgs{Watch: 1, Terminal: shell.ID}, nil)
	eventually(t, "the guest sees the shell", func() bool { return rani.shows(1, fakecli.Prompt) })
	rani.must("input", api.InputArgs{Watch: 1, Data: "echo from''rani\r"}, nil)
	eventually(t, "it was typed", func() bool { return rani.shows(1, "fromrani") })

	// The owner takes control, and then nothing of the guest arrives or waits.
	controls := s.server.Controls()
	if len(controls) != 1 || controls[0].Holder.Name != "RANI" || !controls[0].MayTake {
		t.Fatalf("%+v", controls)
	}
	owner, _ := s.approved("Laptop")
	owner.must("watch", api.WatchArgs{Watch: 1, Terminal: shell.ID}, nil)
	owner.must("take-control", api.OfWatch{Watch: 1}, nil)
	if err := rani.call("input", api.InputArgs{Watch: 1, Data: "echo late''typing\r"}, nil); err == nil {
		t.Error("the guest types while the owner has control")
	}
	eventually(t, "the guest is told", func() bool {
		var n api.News
		var c api.Controls
		return rani.last(api.ControlNews, &n) && n.Kind == api.NewsTaken && rani.last(api.ControlChanged, &c) && len(c.Terminals) == 1 && !c.Terminals[0].MayTake
	})
	rani.must(api.ControlAsk, api.OfWatch{Watch: 1}, nil)
	eventually(t, "the owner is asked", func() bool {
		c := s.server.Controls()
		return len(c) == 1 && c[0].Request != "" && c[0].Asker.Name == "RANI"
	})
	owner.must(api.ControlAnswer, api.ControlAnswerArgs{Watch: 1, Request: s.server.Controls()[0].Request, Give: true}, nil)
	rani.must("input", api.InputArgs{Watch: 1, Data: "echo again''rani\r"}, nil)
	eventually(t, "the guest types again", func() bool { return rani.shows(1, "againrani") })

	var started api.SharedTerminal
	rani.must("start", api.StartArgs{ProjectID: p.ID, Kind: session.Shell, Name: "new"}, &started)
	if started.ID == "" || started.ProjectID != p.ID {
		t.Errorf("%+v", started)
	}
	rani.must("remove", api.OfTerminal{Terminal: started.ID}, nil)

	// Without full access, the terminal is free at once for the others.
	s.share("acme", "rani", p)
	eventually(t, "nobody has control", func() bool { return len(s.server.Controls()) == 0 })
	if err := rani.call("input", api.InputArgs{Watch: 1, Data: "echo more''typing\r"}, nil); err == nil || err.Code != api.NoRight {
		t.Errorf("%+v", err)
	}
	owner.must("input", api.InputArgs{Watch: 1, Data: "echo own''er\r"}, nil)
	eventually(t, "the owner types", func() bool { return owner.shows(1, "owner") })
	if owner.shows(1, "latetyping") || owner.shows(1, "moretyping") {
		t.Error("something that was refused was typed later")
	}
	log := strings.Join(s.log(), "\n")
	for _, want := range []string{"control-take-over=ok", "control-give=ok", "start=ok", "remove=ok", "guest-approve=ok"} {
		if !strings.Contains(log, want) {
			t.Errorf("%s is not in the log:\n%s", want, log)
		}
	}

	// That the owner took control is not something that rani did.
	mu.Lock()
	if want := []string{"control-take rani", "control-ask rani", "control-give rani"}; !slices.Equal(told, want) {
		t.Errorf("%q", told)
	}
	mu.Unlock()

	// Another device of the same member is not approved with the first one.
	s.shareAs("acme", "rani", p, access.Full)
	other, _ := s.guest("acme", "rani", nil)
	eventually(t, "it waits", func() bool { return len(s.server.State().Requests) == 1 })
	if err := s.server.RefuseGuest(s.server.State().Requests[0].ID); err != nil {
		t.Fatal(err)
	}
	if !other.hasEnded(5 * time.Second) {
		t.Error("a device that was refused stays")
	}
}

// What was asked, typed, or decided does not outlive the access that it came with.
func TestNothingStays(t *testing.T) {
	s := newShared(t, "acme", "other")
	s.useFakeShell()
	a, b := s.named("aaa"), s.named("bbb")
	cli, shell := s.terminal(a, session.Claude), s.shell(b, "b")
	s.idle(cli.ID)
	s.shareAs("acme", "rani", a, access.Full)
	s.shareAs("acme", "rani", b, access.Full)
	s.shareAs("other", "eve", b, access.Full)
	rani, eve := s.approvedGuest("acme", "rani"), s.approvedGuest("other", "eve")
	owner, _ := s.approved("Laptop")
	for _, d := range []*device{owner, rani, eve} {
		d.must("watch", api.WatchArgs{Watch: 1, Terminal: shell.ID}, nil)
	}

	// Another organization does not learn who types.
	rani.must("take-control", api.OfWatch{Watch: 1}, nil)
	rani.must("resize", api.SizeArgs{Watch: 1, Cols: 20, Rows: 5}, nil)
	for op, args := range map[string]any{"input": api.InputArgs{Watch: 1, Data: "x"}, "take-control": api.OfWatch{Watch: 1}} {
		if err := eve.call(op, args, nil); err == nil || strings.Contains(err.Message, "RANI") || !strings.Contains(err.Message, "Somebody else has control") {
			t.Errorf("%s: %+v", op, err)
		}
	}

	// Only in this project, rani may just watch from now on. The size is free again, and what they waited for is over.
	s.share("acme", "rani", b)
	eventually(t, "the size is free", func() bool { _, i := s.status(shell.ID); return i.Controller == "" && len(s.server.Controls()) == 0 })
	s.shareAs("acme", "rani", b, access.Full)
	owner.must("take-control", api.OfWatch{Watch: 1}, nil)
	rani.must(api.ControlAsk, api.OfWatch{Watch: 1}, nil)
	if c := s.server.Controls(); len(c) != 1 || c[0].Request == "" {
		t.Fatalf("%+v", c)
	}
	s.share("acme", "rani", b)
	eventually(t, "nobody waits for control", func() bool { c := s.server.Controls(); return len(c) == 0 || c[0].Request == "" })
	if rani.hasEnded(0) {
		t.Fatal("rani still has the other project")
	}

	// A draft: what was there meanwhile stays unknown.
	mine, theirs := owner.openDraft(cli.ID), rani.openDraft(cli.ID)
	s.share("acme", "rani", a)
	mine.must(0, `[[0,"a secret"]]`)
	mine.must(1, `[[8]]`)
	s.shareAs("acme", "rani", a, access.Proposer)
	var back api.DraftState
	rani.must(api.DraftOpen, api.DraftOpenArgs{Terminal: cli.ID, Draft: theirs.opened.Draft, Client: theirs.opened.Client, Version: theirs.opened.Version}, &back)
	if len(back.Updates) != 0 || back.Text == nil || *back.Text != "" {
		t.Errorf("%+v", back)
	}

	// Also of somebody who has left before.
	again := rani.openDraft(cli.ID)
	again.must(again.opened.Version, `[[0,"do it"]]`)
	rani.must(api.DraftAsk, api.DraftAskArgs{Terminal: cli.ID, Draft: again.opened.Draft}, nil)
	rani.raw.Close()
	asks := func() int {
		s.server.drafts.mu.Lock()
		defer s.server.drafts.mu.Unlock()
		return len(s.server.drafts.drafts[cli.ID].asks)
	}
	eventually(t, "rani is gone", func() bool { return len(s.server.State().Guests) == 1 })
	if asks() != 1 {
		t.Error("the question of somebody who has just left is gone")
	}
	s.take(func(g access.Grant) bool { return g.Member == "rani" })
	eventually(t, "nobody asks", func() bool { return asks() == 0 })
}

// Answers that fail do not fill the log.
func TestFailedAnswers(t *testing.T) {
	s := newShared(t, "acme")
	s.useFakeShell()
	p := s.named("opened")
	shell := s.shell(p, "a")
	s.shareAs("acme", "rani", p, access.Full)
	rani := s.approvedGuest("acme", "rani")
	for range 200 {
		_ = rani.call("confirm", api.ConfirmArgs{Terminal: shell.ID, ConfirmID: "none"}, nil)
	}
	n := 0
	for _, line := range s.log() {
		if strings.Contains(line, "confirm=failed") {
			n++
		}
	}
	if n == 0 || n > 80 {
		t.Error(n, "in the log")
	}
}
