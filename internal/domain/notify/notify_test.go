package notify_test

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"foxterm/internal/domain/locale"
	"foxterm/internal/domain/notify"
	"foxterm/internal/domain/session"
)

var allKinds = []notify.Kind{notify.NeedsPermission, notify.AsksQuestion, notify.WantsToSend, notify.HasFinished, notify.HasFailed}

// desktop is a fake receiver, a fake clock, and the state that the rules see.
type desktop struct {
	t     *testing.T
	rules *notify.Rules
	now   time.Time
	next  time.Time

	sessions []session.Info
	seen     map[string]bool
	off      map[notify.Kind]bool
	muted    map[string]bool
	remote   map[string]notify.Remote

	// shown has the notifications on the desktop by ID.
	shown map[string]notify.Notification
	// log has one line for every call of the receiver.
	log []string
}

func newDesktop(t *testing.T) *desktop {
	d := &desktop{
		t: t, now: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC),
		seen: map[string]bool{}, off: map[notify.Kind]bool{}, muted: map[string]bool{}, remote: map[string]notify.Remote{},
		shown: map[string]notify.Notification{},
	}
	d.rules = notify.NewRules(d)
	return d
}

func (d *desktop) Send(n notify.Notification) {
	verb := "send"
	if _, ok := d.shown[n.ID]; ok {
		verb = "replace"
	}
	if n.ID == "" || strings.Contains(n.ID, n.Session.ID) && n.Session.ID != "" {
		d.t.Errorf("the ID %q is not random", n.ID)
	}
	d.shown[n.ID] = n
	d.log = append(d.log, verb+" "+n.Title(locale.English))
}

func (d *desktop) Withdraw(id string) {
	n, ok := d.shown[id]
	if !ok {
		d.t.Errorf("withdraws %q, which is not shown", id)
	}
	delete(d.shown, id)
	d.log = append(d.log, "withdraw "+n.Title(locale.English))
}

func (d *desktop) update() {
	d.next = d.rules.Update(d.now, notify.State{
		Sessions: slices.Clone(d.sessions), Seen: func(id string) bool { return d.seen[id] }, Off: d.off, Muted: d.muted, Remote: d.remote,
	})
}

// pass lets time go by, and calls the rules when they ask for it, as the app does.
func (d *desktop) pass(by time.Duration) {
	end := d.now.Add(by)
	d.update()
	for !d.next.IsZero() && !d.next.After(end) {
		if !d.next.After(d.now) {
			d.t.Fatalf("asks to be called again at %v, which is now or past", d.next)
		}
		d.now = d.next
		d.update()
	}
	d.now = end
}

// set adds a session with this status, or changes the one with this ID.
func (d *desktop) set(id string, status session.Status) *session.Info {
	i := slices.IndexFunc(d.sessions, func(s session.Info) bool { return s.ID == id })
	if i < 0 {
		i = len(d.sessions)
		d.sessions = append(d.sessions, session.Info{ID: id, Project: "shop", Name: id, Kind: session.Claude})
	}
	d.sessions[i].Status = status
	return &d.sessions[i]
}

func (d *desktop) endTurn(id string, number int, end session.TurnEnd) {
	d.set(id, session.Idle).Turn = &session.Turn{Number: number, End: end}
}

// finishTurn ends a turn that took this long, and whose prompt an agent or the user sent.
func (d *desktop) finishTurn(id string, number int, took time.Duration, byAgent bool) {
	d.set(id, session.Idle).Turn = &session.Turn{
		Number: number, Started: d.now.Add(-took), Ended: d.now, End: session.TurnFinished, ByAgent: byAgent,
	}
}

func (d *desktop) remove(id string) {
	d.sessions = slices.DeleteFunc(d.sessions, func(s session.Info) bool { return s.ID == id })
}

// calls checks what the receiver was asked to do since the last check.
func (d *desktop) calls(want ...string) {
	d.t.Helper()
	if !slices.Equal(d.log, want) {
		d.t.Errorf("calls %q, want %q", d.log, want)
	}
	d.log = nil
}

// visible checks the titles of the notifications on the desktop.
func (d *desktop) visible(want ...string) {
	d.t.Helper()
	var got []string
	for _, n := range d.shown {
		got = append(got, n.Title(locale.English))
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		d.t.Errorf("shows %q, want %q", got, want)
	}
	d.log = nil
}

// happen lets an event of the kind happen in the session.
func (d *desktop) happen(id string, kind notify.Kind) {
	switch kind {
	case notify.NeedsPermission:
		d.set(id, session.Permission)
	case notify.AsksQuestion:
		d.set(id, session.Question)
	case notify.WantsToSend:
		d.set(id, session.Confirm).ConfirmID = "one"
	case notify.HasFinished:
		d.finishTurn(id, 1, 11*time.Second, false)
	case notify.HasFailed:
		d.endTurn(id, 1, session.TurnFailed)
	}
}

func TestEveryKind(t *testing.T) {
	titles := map[notify.Kind]string{
		notify.NeedsPermission: "shop/api needs your permission",
		notify.AsksQuestion:    "shop/api asks a question",
		notify.WantsToSend:     "shop/api wants to send",
		notify.HasFinished:     "shop/api has finished",
		notify.HasFailed:       "shop/api has failed",
	}
	for _, kind := range allKinds {
		t.Run(string(kind), func(t *testing.T) {
			d := newDesktop(t)
			d.happen("api", kind)
			d.pass(999 * time.Millisecond)
			d.calls()
			d.pass(time.Millisecond)
			d.calls("send " + titles[kind])
			for _, n := range d.shown {
				if n.Kind != kind || n.Count != 1 || n.Session.ID != "api" || n.Body(locale.English) != "Claude Code" {
					t.Errorf("%+v", n)
				}
			}
			d.pass(time.Minute)
			d.calls()

			off := newDesktop(t)
			off.off[kind] = true
			off.happen("api", kind)
			off.pass(time.Minute)
			off.calls()

			// The other kinds stay on.
			others := newDesktop(t)
			for _, k := range allKinds {
				others.off[k] = k != kind
			}
			others.happen("api", kind)
			others.pass(time.Minute)
			others.calls("send " + titles[kind])
		})
	}
}

func TestTurnedOff(t *testing.T) {
	d := newDesktop(t)
	d.set("api", session.Permission)
	d.pass(time.Minute)
	d.log = nil
	d.off[notify.NeedsPermission] = true
	d.pass(time.Second)
	d.calls("withdraw shop/api needs your permission")
	// What happened while it was off stays quiet.
	d.off[notify.NeedsPermission] = false
	d.pass(time.Minute)
	d.calls()
}

func TestMutedProject(t *testing.T) {
	// No kind of event of a muted project is told, and the other projects stay as they were.
	for _, kind := range allKinds {
		d := newDesktop(t)
		d.muted["busy"] = true
		d.happen("api", kind)
		d.happen("web", kind)
		d.sessions[0].ProjectID = "busy"
		d.pass(time.Minute)
		if len(d.shown) != 1 {
			t.Fatalf("%s: %q", kind, d.log)
		}
		for _, n := range d.shown {
			if n.Session.ID != "web" {
				t.Errorf("%s: told about %s", kind, n.Session.ID)
			}
		}
	}

	d := newDesktop(t)
	d.set("api", session.Permission).ProjectID = "busy"
	d.set("web", session.Question).ProjectID = "quiet"
	d.pass(time.Minute)
	d.log = nil
	d.muted["busy"] = true
	d.pass(time.Second)
	d.calls("withdraw shop/api needs your permission")
	// What happened while it was muted stays quiet, and what comes next does not.
	d.endTurn("api", 1, session.TurnFailed)
	d.pass(time.Minute)
	delete(d.muted, "busy")
	d.pass(time.Minute)
	d.calls()
	d.set("api", session.Permission)
	d.pass(time.Second)
	d.calls("send shop/api needs your permission")

	// A muted terminal does not count towards a shared notification.
	d = newDesktop(t)
	d.muted["busy"] = true
	d.set("loud", session.Permission).ProjectID = "busy"
	for _, id := range []string{"a", "b", "c"} {
		d.set(id, session.Permission)
	}
	d.pass(time.Second)
	d.visible("shop/a needs your permission", "shop/b needs your permission", "shop/c needs your permission")
}

func TestAnsweredInTime(t *testing.T) {
	d := newDesktop(t)
	d.set("api", session.Working)
	d.pass(time.Second)
	d.set("api", session.Permission)
	d.pass(500 * time.Millisecond)
	d.set("api", session.Working)
	d.pass(time.Minute)
	d.calls()
	if !d.next.IsZero() {
		t.Errorf("waits until %v without an event", d.next)
	}

	// The wait starts again for the next one.
	d.set("api", session.Permission)
	d.pass(900 * time.Millisecond)
	d.calls()
	d.pass(100 * time.Millisecond)
	d.calls("send shop/api needs your permission")
	d.set("api", session.Working)
	d.pass(0)
	d.calls("withdraw shop/api needs your permission")
}

func TestSeen(t *testing.T) {
	d := newDesktop(t)
	d.seen["api"] = true
	d.set("api", session.Permission)
	d.pass(time.Minute)
	d.calls()

	// The user looks away while the permission is still open.
	d.seen["api"] = false
	d.pass(999 * time.Millisecond)
	d.calls()
	d.pass(time.Minute)
	d.calls("send shop/api needs your permission")

	// They look, and then away again: they were told once, and have seen it.
	d.seen["api"] = true
	d.pass(0)
	d.calls("withdraw shop/api needs your permission")
	d.seen["api"] = false
	d.pass(time.Minute)
	d.calls()

	// A look within the wait is as good.
	d.set("api", session.Question)
	d.pass(500 * time.Millisecond)
	d.seen["api"] = true
	d.pass(time.Minute)
	d.calls()
}

func TestSeenFailure(t *testing.T) {
	d := newDesktop(t)
	d.seen["api"] = true
	d.endTurn("api", 1, session.TurnFailed)
	d.pass(time.Second)
	d.seen["api"] = false
	d.pass(time.Minute)
	d.calls()

	d.endTurn("api", 2, session.TurnFailed)
	d.pass(time.Second)
	d.seen["api"] = true
	d.pass(0)
	d.calls("send shop/api has failed", "withdraw shop/api has failed")
}

func TestFourTerminalsAtOnce(t *testing.T) {
	d := newDesktop(t)
	for _, id := range []string{"a", "b", "c", "d"} {
		d.set(id, session.Permission)
	}
	d.pass(time.Second)
	d.calls("send 4 sessions need you")
	for _, n := range d.shown {
		if n.Count != 4 || n.Kind != "" || n.Session.ID != "" || n.Body(locale.English) != "" {
			t.Errorf("%+v", n)
		}
	}
	d.pass(time.Minute)
	d.calls()

	// It stays until the last of them is answered, and is not sent again for fewer.
	d.set("a", session.Working)
	d.seen["b"] = true
	d.pass(0)
	d.remove("c")
	d.pass(0)
	d.calls()
	d.set("d", session.Working)
	d.pass(0)
	d.calls("withdraw 4 sessions need you")
}

func TestFourTerminalsWithinFiveSeconds(t *testing.T) {
	d := newDesktop(t)
	for _, id := range []string{"a", "b", "c"} {
		d.set(id, session.Permission)
		d.pass(1400 * time.Millisecond)
	}
	d.calls("send shop/a needs your permission", "send shop/b needs your permission", "send shop/c needs your permission")
	d.set("d", session.Question)
	d.pass(time.Second)
	// It takes the place of the oldest one.
	if len(d.log) != 3 || d.log[2] != "replace 4 sessions need you" {
		t.Errorf("calls %q", d.log)
	}
	d.visible("4 sessions need you")

	d.set("e", session.Permission)
	d.pass(time.Second)
	d.calls("replace 5 sessions need you")

	// Long after, one more has its own notification.
	d.pass(time.Minute)
	d.set("f", session.Permission)
	d.pass(time.Second)
	d.visible("5 sessions need you", "shop/f needs your permission")

	// A later burst joins the shared one.
	for _, id := range []string{"g", "h", "i"} {
		d.set(id, session.Permission)
	}
	d.pass(time.Second)
	d.visible("9 sessions need you")

	for i := range d.sessions {
		d.sessions[i].Status = session.Working
	}
	d.pass(0)
	d.visible()
}

func TestNotGrouped(t *testing.T) {
	d := newDesktop(t)
	for _, id := range []string{"a", "b", "c"} {
		d.set(id, session.Permission)
	}
	d.pass(time.Second)
	d.pass(4100 * time.Millisecond)
	d.set("d", session.Permission) // more than five seconds after the others
	d.pass(time.Second)
	d.visible("shop/a needs your permission", "shop/b needs your permission", "shop/c needs your permission", "shop/d needs your permission")

	// Events that are answered do not count.
	d = newDesktop(t)
	for _, id := range []string{"a", "b", "c"} {
		d.set(id, session.Permission)
	}
	d.pass(time.Second)
	d.set("a", session.Working)
	d.set("d", session.Permission)
	d.pass(time.Second)
	d.visible("shop/b needs your permission", "shop/c needs your permission", "shop/d needs your permission")
}

func TestShellsAndUnknownStatuses(t *testing.T) {
	d := newDesktop(t)
	for i, status := range []session.Status{session.Permission, session.Question, session.Confirm, session.Ended, session.Running} {
		shell := d.set(fmt.Sprint("shell", i), status)
		shell.Kind, shell.Turn = session.Shell, &session.Turn{Number: 1, End: session.TurnFailed}
	}
	for i, status := range []session.Status{"", "compacting", session.Saved, session.Running} {
		d.set(fmt.Sprint("claude", i), status).Turn = &session.Turn{Number: 1, End: session.TurnFailed}
	}
	d.pass(time.Minute)
	d.calls()

	// A status that becomes unknown takes the notification back.
	d.set("api", session.Permission)
	d.pass(time.Second)
	d.set("api", "compacting")
	d.pass(0)
	d.calls("send shop/api needs your permission", "withdraw shop/api needs your permission")
}

func TestAlreadyWaitingAtFirst(t *testing.T) {
	d := newDesktop(t)
	d.set("api", session.Permission)
	d.endTurn("web", 3, session.TurnFailed)
	d.pass(time.Second)
	d.visible("shop/api needs your permission", "shop/web has failed")
	for range 5 {
		d.pass(time.Minute)
	}
	d.calls()
}

func TestOnePerTerminal(t *testing.T) {
	d := newDesktop(t)
	d.set("api", session.Permission)
	d.pass(time.Second)
	d.set("api", session.Question)
	d.pass(time.Second)
	d.calls("send shop/api needs your permission", "replace shop/api asks a question")
	d.set("api", session.Confirm).ConfirmID = "one"
	d.pass(time.Second)
	d.set("api", session.Confirm).ConfirmID = "two"
	d.pass(time.Second)
	d.calls("replace shop/api wants to send", "replace shop/api wants to send")
	// The one that is shown goes if the next event does not last.
	d.set("api", session.Permission)
	d.pass(500 * time.Millisecond)
	d.set("api", session.Idle)
	d.pass(time.Minute)
	d.calls("withdraw shop/api wants to send")
}

func TestFailures(t *testing.T) {
	d := newDesktop(t)
	d.endTurn("api", 1, session.TurnFinished)
	d.pass(time.Minute)
	d.endTurn("api", 2, session.TurnInterrupted)
	d.pass(time.Minute)
	d.endTurn("api", 3, "")
	d.pass(time.Minute)
	d.calls()

	// Another failure is another event, even if the status was never seen to change.
	d.endTurn("api", 4, session.TurnFailed)
	d.pass(time.Second)
	d.endTurn("api", 5, session.TurnFailed)
	d.pass(time.Second)
	d.calls("send shop/api has failed", "replace shop/api has failed")

	// A new turn takes it back, and it does not return after that turn.
	d.set("api", session.Working)
	d.pass(0)
	d.calls("withdraw shop/api has failed")
	d.set("api", session.Idle)
	d.pass(time.Minute)
	d.calls()

	// Neither after an agent has asked to send.
	d.endTurn("api", 6, session.TurnFailed)
	d.pass(time.Second)
	d.set("api", session.Confirm)
	d.pass(time.Second)
	d.set("api", session.Idle)
	d.pass(time.Minute)
	d.calls("send shop/api has failed", "replace shop/api wants to send", "withdraw shop/api wants to send")

	// A program that ends with an error.
	d.set("api", session.Ended).Turn = &session.Turn{Number: 7, End: session.TurnFailed}
	d.pass(time.Second)
	d.calls("send shop/api has failed")

	// A failure during a permission of a subagent is told after that.
	d = newDesktop(t)
	d.endTurn("web", 1, session.TurnFailed)
	d.set("web", session.Permission)
	d.pass(time.Second)
	d.set("web", session.Idle)
	d.pass(time.Second)
	d.calls("send shop/web needs your permission", "replace shop/web has failed")
}

func TestFinished(t *testing.T) {
	for _, c := range []struct {
		name    string
		took    time.Duration
		byAgent bool
		told    bool
	}{
		{name: "11 seconds", took: 11 * time.Second, told: true},
		{name: "just over 10 seconds", took: 10*time.Second + time.Millisecond, told: true},
		{name: "10 seconds", took: 10 * time.Second},
		{name: "5 seconds", took: 5 * time.Second},
		{name: "sent by an agent", took: time.Hour, byAgent: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := newDesktop(t)
			d.set("api", session.Working)
			d.pass(c.took)
			d.finishTurn("api", 1, c.took, c.byAgent)
			d.pass(time.Minute)
			if c.told {
				d.calls("send shop/api has finished")
			} else {
				d.calls()
			}
		})
	}

	d := newDesktop(t)
	// A long turn that the user stopped, one whose end the CLI does not tell, and one without a start.
	for number, end := range []session.TurnEnd{session.TurnInterrupted, ""} {
		d.finishTurn("api", number+1, time.Minute, false)
		d.sessions[0].Turn.End = end
		d.pass(time.Minute)
	}
	d.endTurn("api", 3, session.TurnFinished)
	d.sessions[0].Turn.Ended = d.now
	d.pass(time.Minute)
	d.calls()

	// A new turn takes it back, and so does a look at the terminal.
	d.finishTurn("api", 4, time.Minute, false)
	d.pass(time.Second)
	d.set("api", session.Working)
	d.pass(0)
	d.calls("send shop/api has finished", "withdraw shop/api has finished")
	d.finishTurn("api", 5, time.Minute, false)
	d.pass(time.Second)
	d.seen["api"] = true
	d.pass(0)
	d.calls("send shop/api has finished", "withdraw shop/api has finished")

	// So does a short turn that was never seen to run.
	d.seen["api"] = false
	d.finishTurn("api", 6, time.Minute, false)
	d.pass(time.Second)
	d.finishTurn("api", 7, 5*time.Second, false)
	d.pass(time.Minute)
	d.calls("send shop/api has finished", "withdraw shop/api has finished")

	// A turn that ends in front of the user is not told about later.
	d.seen["api"] = true
	d.finishTurn("api", 8, time.Minute, false)
	d.pass(time.Second)
	d.seen["api"] = false
	d.pass(time.Minute)
	d.calls()
}

func TestFinishedOnce(t *testing.T) {
	d := newDesktop(t)
	d.set("api", session.Working)
	d.pass(time.Minute)
	d.set("api", session.Permission)
	d.pass(time.Minute)
	d.set("api", session.Working)
	d.pass(time.Minute)
	d.finishTurn("api", 1, 3*time.Minute, false)
	d.pass(time.Second)
	d.calls("send shop/api needs your permission", "withdraw shop/api needs your permission", "send shop/api has finished")

	// Neither a permission of a subagent nor a question to send brings the same turn back.
	d.set("api", session.Permission)
	d.pass(time.Second)
	d.set("api", session.Idle)
	d.pass(time.Minute)
	d.set("api", session.Confirm)
	d.pass(time.Second)
	d.set("api", session.Idle)
	d.pass(time.Minute)
	d.set("api", session.Ended)
	d.pass(time.Minute)
	d.calls("replace shop/api needs your permission", "withdraw shop/api needs your permission",
		"send shop/api wants to send", "withdraw shop/api wants to send")
}

func TestClosedTerminal(t *testing.T) {
	d := newDesktop(t)
	d.set("api", session.Permission)
	d.set("web", session.Question)
	d.pass(500 * time.Millisecond)
	d.remove("web")
	d.pass(time.Minute)
	d.calls("send shop/api needs your permission")
	d.remove("api")
	d.pass(0)
	d.calls("withdraw shop/api needs your permission")
}

func TestContent(t *testing.T) {
	n := notify.Notification{Count: 1, Kind: notify.NeedsPermission, Session: session.Info{
		Project: "shop", Name: "api", Kind: session.Codex, ID: "secret1", Cwd: "secret2", LastMessage: "secret3",
		Error: "secret4", Waiting: []string{"secret5"},
	}}
	if got := n.Title(locale.English) + "\n" + n.Body(locale.English); got != "shop/api needs your permission\nCodex" {
		t.Errorf("%q", got)
	}
}

// far puts the session on the computer "desk".
func (d *desktop) far(id string) { d.remote[id] = notify.Remote{Computer: "desk"} }

// away ends the connection to the computer of the session, or makes it again.
func (d *desktop) away(id string, away bool) {
	r := d.remote[id]
	r.Away = away
	d.remote[id] = r
}

func (d *desktop) reconnect(id string) {
	d.away(id, true)
	d.pass(time.Minute)
	d.away(id, false)
	d.pass(time.Minute)
}

func TestOtherComputerIsNamed(t *testing.T) {
	d := newDesktop(t)
	d.far("api")
	d.set("api", session.Permission)
	d.set("web", session.Permission)
	d.pass(2 * time.Second)
	bodies := map[string]string{}
	for _, n := range d.shown {
		bodies[n.Title(locale.English)] = n.Body(locale.English)
	}
	want := map[string]string{
		"shop/api needs your permission": "Claude Code on desk",
		"shop/web needs your permission": "Claude Code",
	}
	if !maps.Equal(bodies, want) {
		t.Errorf("%q", bodies)
	}
}

// What waits is told once, however often the connection is made again, and is taken back meanwhile.
func TestReconnect(t *testing.T) {
	d := newDesktop(t)
	d.far("api")
	d.set("api", session.Permission)
	d.pass(2 * time.Second)
	d.calls("send shop/api needs your permission")
	d.reconnect("api")
	d.calls("withdraw shop/api needs your permission")
	for range 4 {
		d.reconnect("api")
		d.calls()
	}
}

func TestAway(t *testing.T) {
	d := newDesktop(t)
	d.far("api")
	d.far("web")

	// Nothing is told of what is not from a current connection, also if it was never seen.
	d.away("api", true)
	d.set("api", session.Permission)
	d.pass(time.Minute)
	d.calls()
	// Once it is, what waits is told.
	d.away("api", false)
	d.pass(time.Second - time.Millisecond)
	d.calls()
	d.pass(time.Second)
	d.calls("send shop/api needs your permission")

	// A connection that is lost during the wait only delays it.
	d.set("web", session.Question)
	d.pass(time.Second / 2)
	d.away("web", true)
	d.pass(time.Minute)
	d.calls()
	d.away("web", false)
	d.pass(time.Second - time.Millisecond)
	d.calls()
	d.pass(time.Second)
	d.calls("send shop/web asks a question")

	// Answered meanwhile: nothing more.
	d.away("web", true)
	d.pass(time.Minute)
	d.set("web", session.Working)
	d.away("web", false)
	d.pass(time.Minute)
	d.calls("withdraw shop/web asks a question")

	// A turn that has ended in between has answered the old permission, so this one is new.
	d.away("api", true)
	d.pass(time.Minute)
	d.set("api", session.Permission).Turn = &session.Turn{Number: 1, End: session.TurnFinished}
	d.away("api", false)
	d.pass(time.Minute)
	d.calls("withdraw shop/api needs your permission", "send shop/api needs your permission")

	// A terminal that is gone when the connection is back, or whose computer was removed, is forgotten.
	d.away("api", true)
	d.pass(time.Minute)
	d.remove("api")
	d.pass(time.Minute)
	d.calls("withdraw shop/api needs your permission")
	d.visible()
}

func TestOldTurnsOfOtherComputers(t *testing.T) {
	d := newDesktop(t)
	for _, id := range []string{"done", "broken", "asks", "here"} {
		d.far(id)
	}
	delete(d.remote, "here")
	// What ended before the terminals were first seen is old.
	d.finishTurn("done", 3, time.Minute, false)
	d.endTurn("broken", 2, session.TurnFailed)
	d.set("asks", session.Permission).Turn = &session.Turn{Number: 1, End: session.TurnFinished}
	// On this computer, it is not: the app has seen the whole turn.
	d.endTurn("here", 1, session.TurnFailed)
	d.pass(time.Minute)
	d.visible("shop/asks needs your permission", "shop/here has failed")
	d.reconnect("done")
	d.reconnect("broken")
	d.visible("shop/asks needs your permission", "shop/here has failed")

	// The turns after that are told, also one that ended while there was no connection.
	d.finishTurn("done", 4, time.Minute, false)
	d.pass(2 * time.Second)
	d.calls("send shop/done has finished")
	d.away("broken", true)
	d.pass(time.Minute)
	d.endTurn("broken", 3, session.TurnFailed)
	d.away("broken", false)
	d.pass(time.Minute)
	d.calls("send shop/broken has failed")
	// And only once.
	d.reconnect("broken")
	d.calls("withdraw shop/broken has failed")
}

// A computer with an earlier version never says how a turn ended.
func TestOtherComputerWithoutTurns(t *testing.T) {
	d := newDesktop(t)
	d.far("api")
	d.set("api", session.Working)
	d.pass(time.Minute)
	d.set("api", session.Idle)
	d.pass(time.Minute)
	d.set("api", session.Ended).Error = "it broke"
	d.pass(time.Minute)
	d.reconnect("api")
	d.calls()
}

func TestOtherComputerTurnedOff(t *testing.T) {
	d := newDesktop(t)
	d.remote["api"] = notify.Remote{Computer: "desk", Off: true}
	d.set("api", session.Permission)
	d.pass(time.Minute)
	d.calls()
	// As with a muted project, what happened meanwhile stays untold.
	d.far("api")
	d.pass(time.Minute)
	d.calls()
	d.set("api", session.Working)
	d.pass(time.Second)
	d.set("api", session.Question)
	d.pass(2 * time.Second)
	d.calls("send shop/api asks a question")
	d.remote["api"] = notify.Remote{Computer: "desk", Off: true}
	d.pass(time.Second)
	d.calls("withdraw shop/api asks a question")
}

// A shell of the user never needs them, but in one that an agent has opened, they are asked about a command.
func TestShellOfAgent(t *testing.T) {
	d := newDesktop(t)
	own := session.Info{ID: "own-id", Project: "shop", Name: "own", Kind: session.Shell, Status: session.Confirm, ConfirmID: "a"}
	agents := session.Info{ID: "dev-id", Project: "shop", Name: "dev", Kind: session.Shell, Status: session.Confirm, ConfirmID: "b", ByAgent: true}
	d.sessions = []session.Info{own, agents}
	d.update()
	d.pass(2 * time.Second)
	d.calls("send shop/dev: an agent wants to run a command")
	d.sessions[1].Status = session.Running
	d.update()
	d.calls("withdraw shop/dev: an agent wants to run a command")
}
