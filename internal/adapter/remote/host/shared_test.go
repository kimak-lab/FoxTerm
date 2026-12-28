package host

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/delegate"
	"foxterm/internal/domain/session"
	"foxterm/internal/domain/shared"
	localfiles "foxterm/internal/infra/files"
	"foxterm/internal/infra/hostkeys"
	"foxterm/internal/infra/local"
)

// copyOfDraft is what an editor without changes of its own has: the answer to opening, and what came
// after it.
type copyOfDraft struct {
	t       testing.TB
	text    []uint16
	version int
	cursors []api.DraftCursor
}

func (c *copyOfDraft) take(s api.DraftState) {
	c.t.Helper()
	c.cursors = s.Cursors
	if s.Text != nil {
		c.text, c.version = utf16.Encode([]rune(*s.Text)), s.Version
		return
	}
	if s.From > c.version {
		c.t.Fatalf("a gap: version %d, and then updates from %d", c.version, s.From)
	}
	for _, u := range s.Updates[min(c.version-s.From, len(s.Updates)):] {
		var parts []any
		if err := json.Unmarshal(u.Changes, &parts); err != nil {
			c.t.Fatal(err)
		}
		var out []uint16
		at := 0
		for _, part := range parts {
			if n, ok := part.(float64); ok {
				out = append(out, c.text[at:at+int(n)]...)
				at += int(n)
				continue
			}
			list := part.([]any)
			var lines []string
			for _, line := range list[1:] {
				lines = append(lines, line.(string))
			}
			out = append(out, utf16.Encode([]rune(strings.Join(lines, "\n")))...)
			at += int(list[0].(float64))
		}
		c.text = append(out, c.text[at:]...)
	}
	c.version = s.Version
}

func (c *copyOfDraft) String() string { return string(utf16.Decode(c.text)) }

// states returns what the device was told about the draft of a terminal.
func (d *device) states(terminal string) (out []api.DraftState) {
	d.t.Helper()
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, m := range d.events {
		if m.Event != api.DraftChanged {
			continue
		}
		var s api.DraftState
		if err := json.Unmarshal(m.Data, &s); err != nil {
			d.t.Fatal(err)
		}
		if s.Terminal == terminal {
			out = append(out, s)
		}
	}
	return out
}

// editing is a draft that a device has open.
type editing struct {
	d      *device
	opened api.DraftState
	before int // events that came before it was opened
}

func (d *device) openDraft(terminal string) *editing {
	d.t.Helper()
	e := &editing{d: d, before: len(d.states(terminal))}
	d.must(api.DraftOpen, api.DraftOpenArgs{Terminal: terminal}, &e.opened)
	return e
}

// now returns what the editor has.
func (e *editing) now() *copyOfDraft {
	e.d.t.Helper()
	c := &copyOfDraft{t: e.d.t}
	c.take(e.opened)
	for _, s := range e.d.states(e.opened.Terminal)[e.before:] {
		c.take(s)
	}
	return c
}

func (e *editing) args(version int, changes ...string) api.DraftPushArgs {
	a := api.DraftPushArgs{Terminal: e.opened.Terminal, Draft: e.opened.Draft, Client: e.opened.Client, Version: version, Changes: []json.RawMessage{}}
	for _, c := range changes {
		a.Changes = append(a.Changes, json.RawMessage(c))
	}
	return a
}

func (e *editing) push(version int, changes ...string) *api.Error {
	e.d.t.Helper()
	return e.d.call(api.DraftPush, e.args(version, changes...), nil)
}

func (e *editing) must(version int, changes ...string) {
	e.d.t.Helper()
	if err := e.push(version, changes...); err != nil {
		e.d.t.Fatalf("%+v", err)
	}
}

func (e *editing) shows(text string) {
	e.d.t.Helper()
	eventually(e.d.t, "the draft has "+text, func() bool { return e.now().String() == text })
}

// drafted is a host with two sessions of AI CLIs in two projects, and a shell.
func drafted(t *testing.T) (a *app, first, second session.Project, one, two, shell session.Info) {
	a = newApp(t)
	a.useFakeShell()
	first, second = a.projectAt("first", t.TempDir()), a.projectAt("second", t.TempDir())
	return a, first, second, a.terminal(first, session.Claude), a.terminal(second, session.Codex), a.terminal(first, session.Shell)
}

func TestSharedDraft(t *testing.T) {
	a, _, _, one, _, shell := drafted(t)
	laptop, _ := a.approved("Laptop")
	tablet, _ := a.approved("Tablet")
	idle, _ := a.approved("Idle") // it never opens a draft
	x, y := laptop.openDraft(one.ID), tablet.openDraft(one.ID)
	if x.opened.Draft == "" || y.opened.Draft != x.opened.Draft || x.opened.Client == y.opened.Client ||
		x.opened.Version != 0 || x.opened.Text == nil || *x.opened.Text != "" {
		t.Fatalf("%+v %+v", x.opened, y.opened)
	}
	x.must(0, `[[0,"fix the 😀","test"]]`)
	// Based on the old version, so the host moves it behind what it has.
	y.must(0, `[[0,"please "]]`)
	x.shows("fix the 😀\ntestplease ")
	y.shows("fix the 😀\ntestplease ")
	// The confirmation of what one has sent is the own update in the event.
	var mine []string
	for _, s := range laptop.states(one.ID) {
		for _, u := range s.Updates {
			mine = append(mine, u.Client)
		}
	}
	if want := []string{x.opened.Client, y.opened.Client}; !slices.Equal(mine, want) {
		t.Fatal(mine, want)
	}

	// A cursor goes with the draft, with who it is, and moves with what others type.
	a.guests()
	rani, raniDevice := a.approved("Rani")
	r := rani.openDraft(one.ID)
	move := r.args(2)
	move.Cursor = &api.DraftSelection{Anchor: 4, Head: 7}
	rani.must(api.DraftPush, move, nil)
	eventually(t, "the cursor", func() bool { return len(x.now().cursors) == 1 })
	got := x.now().cursors[0]
	if got.Client != r.opened.Client || got.Who != raniDevice.ID || got.Person != (api.Person{ID: "rani", Name: "Rani"}) || got.Anchor != 4 || got.Head != 7 {
		t.Fatalf("%+v", got)
	}
	x.must(2, `[[0,">> "],22]`)
	eventually(t, "the cursor has moved", func() bool { c := y.now().cursors; return len(c) == 1 && c[0].Anchor == 7 && c[0].Head == 10 })
	for _, s := range rani.states(one.ID) {
		if len(s.Cursors) != 0 {
			t.Fatal("told about the own cursor", s.Cursors)
		}
	}
	// Closing removes the cursor, and nothing more is said.
	rani.must(api.DraftClose, api.OfTerminal{Terminal: one.ID}, nil)
	eventually(t, "the cursor is gone", func() bool { return len(x.now().cursors) == 0 })
	n := len(rani.states(one.ID))
	x.must(3, `[25,[0,"!"]]`)
	y.shows(">> fix the 😀\ntestplease !")
	if len(rani.states(one.ID)) != n {
		t.Fatal("told after closing")
	}
	if err := r.push(4, `[23]`); err == nil || err.Code != api.Behind {
		t.Fatalf("%+v", err)
	}

	// Who opens later gets the text, and who never opens gets nothing.
	late := rani.openDraft(one.ID)
	if late.opened.Text == nil || *late.opened.Text != ">> fix the 😀\ntestplease !" || late.opened.Version != 4 {
		t.Fatalf("%+v", late.opened)
	}
	idle.must("projects", struct{}{}, nil)
	if len(idle.states(one.ID)) != 0 {
		t.Fatal("told without asking")
	}
	// Nothing of a draft is typed into the terminal.
	rani.must("watch", api.WatchArgs{Watch: 1, Terminal: one.ID}, nil)
	eventually(t, "the screen", func() bool { return rani.received(1) > 0 })
	time.Sleep(200 * time.Millisecond)
	if rani.shows(1, "please") {
		t.Fatal("the draft is on the screen")
	}

	// Only sessions of AI CLIs have one.
	if err := laptop.call(api.DraftOpen, api.DraftOpenArgs{Terminal: shell.ID}, nil); err == nil || err.Code != api.Failed {
		t.Fatalf("%+v", err)
	}
	if err := laptop.call(api.DraftOpen, api.DraftOpenArgs{Terminal: "nothing"}, nil); err == nil || err.Code != api.NotFound {
		t.Fatalf("%+v", err)
	}

	// The log says that it was created, and never what is in it.
	logged := a.log()
	if n := len(slices.DeleteFunc(slices.Clone(logged), func(line string) bool {
		return line != "draft-create=ok Laptop first/"+one.Name
	})); n != 1 {
		t.Fatal(n, logged)
	}
	body, err := os.ReadFile(filepath.Join(a.folder, "access.log"))
	if err != nil || strings.Contains(string(body), "please") || strings.Contains(string(body), "fix the") {
		t.Fatal(err, string(body))
	}
}

func TestSharedDraftComesBack(t *testing.T) {
	a, _, _, one, _, _ := drafted(t)
	key := newKey(t)
	if _, err := a.access.Add(key.Public().(ed25519.PublicKey), "Laptop"); err != nil {
		t.Fatal(err)
	}
	first := a.connect(key)
	x := first.openDraft(one.ID)
	x.must(0, `[[0,"a"]]`)
	x.shows("a")
	other, _ := a.approved("Tablet")
	y := other.openDraft(one.ID)
	y.must(1, `[1,[0,"b"]]`)
	x.shows("ab")

	// The same editor on a new connection, while the old one has not ended: it gets what it missed, and
	// keeps its ID, so that it can tell which changes are its own.
	second := a.connect(key)
	again := &editing{d: second}
	second.must(api.DraftOpen, api.DraftOpenArgs{Terminal: one.ID, Draft: x.opened.Draft, Version: 1, Client: x.opened.Client}, &again.opened)
	if s := again.opened; s.Client != x.opened.Client || s.Text != nil || s.From != 1 || s.Version != 2 || len(s.Updates) != 1 || s.Updates[0].Client != y.opened.Client {
		t.Fatalf("%+v", s)
	}
	// The old connection has lost it.
	if err := x.push(2, `[2]`); err == nil || err.Code != api.Behind {
		t.Fatalf("%+v", err)
	}
	n := len(first.states(one.ID))
	y.must(2, `[2,[0,"c"]]`)
	eventually(t, "the new one is told", func() bool { return len(second.states(one.ID)) > 0 })
	if len(first.states(one.ID)) != n {
		t.Fatal("the old connection is still told")
	}
	// The ID of another draft, or a version that is not there, gets the whole text.
	for _, args := range []api.DraftOpenArgs{
		{Terminal: one.ID, Draft: "other", Version: 1, Client: x.opened.Client},
		{Terminal: one.ID, Draft: x.opened.Draft, Version: 99, Client: x.opened.Client},
		{Terminal: one.ID, Draft: x.opened.Draft, Version: -1, Client: x.opened.Client},
		// The ID of the editor of another device is not given.
		{Terminal: one.ID, Draft: x.opened.Draft, Version: 1, Client: y.opened.Client},
	} {
		var s api.DraftState
		second.must(api.DraftOpen, args, &s)
		if s.Text == nil || *s.Text != "abc" || s.Version != 3 || s.Client == y.opened.Client {
			t.Fatalf("%+v", s)
		}
	}
}

// What a client that follows the protocol never sends ends its connection, and nothing else.
func TestSharedDraftCutsOff(t *testing.T) {
	a, _, _, one, _, _ := drafted(t)
	good, _ := a.approved("Laptop")
	x := good.openDraft(one.ID)
	x.must(0, `[[0,"ab😀"]]`)
	x.shows("ab😀")
	// A rough client, which sends what it likes. The JSON of the message is written by hand, because Go
	// would not leave half of a pair in it.
	cut := func(name string, send func(e *editing)) {
		t.Helper()
		bad, _ := a.approved("Bad " + name)
		e := bad.openDraft(one.ID)
		send(e)
		if !bad.hasEnded(10 * time.Second) {
			t.Error("not cut off:", name)
		}
	}
	push := func(change string) func(*editing) {
		return func(e *editing) { _, _ = e.d.send(time.Now(), api.DraftPush, e.args(1, change)) }
	}
	// json.Marshal of a RawMessage only removes spaces, so this goes out as it is.
	cut("half a pair", push(`[4,[0,"\ud83d"]]`))
	cut("the other half", push(`[4,[0,"\ude00"]]`))
	cut("inside an emoji", push(`[3,[1],0]`))
	cut("wrong length", push(`[7]`))
	cut("not a change", push(`{"a":1}`))
	cut("too many updates", func(e *editing) {
		_, _ = e.d.send(time.Now(), api.DraftPush, e.args(1, slices.Repeat([]string{`[4]`}, shared.MaxPush+1)...))
	})
	cut("too many bytes", push(`[4,[0,"`+strings.Repeat("a", shared.MaxPushBytes)+`"]]`))
	cut("unknown field", func(e *editing) {
		_, _ = e.d.send(time.Now(), api.DraftPush, map[string]any{"terminal": one.ID, "text": "x"})
	})
	cut("changes that are not a list", func(e *editing) {
		_, _ = e.d.send(time.Now(), api.DraftPush, map[string]any{"terminal": one.ID, "changes": "x"})
	})
	cut("the editor of another device", func(e *editing) {
		args := e.args(1, `[4]`)
		args.Client = x.opened.Client
		_, _ = e.d.send(time.Now(), api.DraftPush, args)
	})
	cut("nothing that was sent after it is done", func(e *editing) {
		_, _ = e.d.send(time.Now(), api.DraftPush, e.args(1, `[9]`))
		_, _ = e.d.send(time.Now(), api.DraftPush, e.args(1, `[4,[0,"after"]]`))
	})
	// Too fast.
	cut("many pushes", func(e *editing) {
		for range 3 * draftBurst {
			if _, err := e.d.send(time.Now(), api.DraftPush, e.args(1)); err != nil {
				return
			}
		}
	})
	cut("opening again and again", func(e *editing) {
		for range 3 * draftBurst {
			if _, err := e.d.send(time.Now(), api.DraftOpen, api.DraftOpenArgs{Terminal: one.ID}); err != nil {
				return
			}
		}
	})

	// The other one notices nothing, and the draft is as before.
	x.must(1, `[4,[0,"!"]]`)
	x.shows("ab😀!")
	if x.now().version != 2 {
		t.Fatal(x.now().version)
	}
	logged := strings.Join(a.log(), "\n")
	for _, want := range []string{"request draft-push=disconnected: invalid change Bad half a pair", "request draft-push=disconnected: too many Bad many pushes",
		"request draft-open=disconnected: too many Bad opening again and again"} {
		if !strings.Contains(logged, want) {
			t.Error("not in the log:", want)
		}
	}

	// A push that is too old for the draft, or would make it too long, is only refused.
	if err := x.push(0, `[[0,"x"]]`); err == nil || err.Code != api.Behind {
		t.Errorf("%+v", err)
	}
	if err := x.push(2, `[5,[0,"`+strings.Repeat("a", shared.MaxRunes)+`"]]`); err == nil || err.Code != api.DraftLong {
		t.Errorf("%+v", err)
	}
	args := x.args(2, `[5]`)
	args.Draft = "other"
	if err := good.call(api.DraftPush, args, nil); err == nil || err.Code != api.Behind {
		t.Errorf("%+v", err)
	}
	x.must(2, `[5]`)
}

// Someone who may not see a project learns nothing about its drafts. Which projects a device may see is
// decided by Server.sight, which guests will use.
func TestSharedDraftOfProjectsThatMayNotBeSeen(t *testing.T) {
	a, first, _, one, two, _ := drafted(t)
	a.guests()
	var mu sync.Mutex
	hidden := map[string]bool{}
	var guest string
	a.server.sight = func(device, project string) bool {
		mu.Lock()
		defer mu.Unlock()
		return device != guest || project != first.ID || !hidden[project]
	}
	hide := func(on bool) {
		mu.Lock()
		defer mu.Unlock()
		hidden[first.ID] = on
	}
	owner, _ := a.approved("Laptop")
	rani, raniDevice := a.approved("Rani")
	mu.Lock()
	guest = raniDevice.ID
	mu.Unlock()
	mine := owner.openDraft(one.ID)
	hers := rani.openDraft(one.ID)
	other := rani.openDraft(two.ID)
	mine.must(0, `[[0,"seen"]]`)
	hers.shows("seen")

	// From now on the project is not one of those that are shared with this person.
	hide(true)
	before := len(rani.states(one.ID))
	move := mine.args(1, `[4,[0," secret"]]`)
	move.Cursor = &api.DraftSelection{Anchor: 11, Head: 11}
	owner.must(api.DraftPush, move, nil)
	mine.shows("seen secret")
	// The same answer as for a session that does not exist.
	for name, err := range map[string]*api.Error{
		"open":  rani.call(api.DraftOpen, api.DraftOpenArgs{Terminal: one.ID, Draft: hers.opened.Draft, Version: 1, Client: hers.opened.Client}, nil),
		"push":  hers.push(1, `[4,[0,"x"]]`),
		"other": rani.call(api.DraftOpen, api.DraftOpenArgs{Terminal: "nothing"}, nil),
	} {
		if err == nil || *err != *errNoDraftSession {
			t.Error(name, err)
		}
	}
	// Another draft goes on, so that what was sent before it has arrived.
	other.must(0, `[[0,"more"]]`)
	other.shows("more")
	time.Sleep(3 * draftEvery)
	if len(rani.states(one.ID)) != before {
		t.Fatal("told about a project that is not shared")
	}
	rani.mu.Lock()
	defer rani.mu.Unlock()
	for _, m := range rani.events {
		if strings.Contains(string(m.Data), "secret") {
			t.Fatal(m.Event, string(m.Data))
		}
	}
}

func TestSharedDraftEndsWithItsSession(t *testing.T) {
	a, _, _, one, two, _ := drafted(t)
	laptop, _ := a.approved("Laptop")
	x, y := laptop.openDraft(one.ID), laptop.openDraft(two.ID)

	// Typing and deleting again and again does not fill the log.
	for i := range 6 {
		x.must(2*i, `[[0,"a"]]`)
		x.must(2*i+1, `[[1]]`)
		x.shows("")
		eventually(t, "confirmed", func() bool { return x.now().version == 2*i+2 })
	}
	y.must(0, `[[0,"kept"]]`)
	if got := len(a.log()); strings.Count(strings.Join(a.log(), "\n"), "draft-") != 3 {
		t.Fatal(got, a.log())
	}

	drafts := a.server.drafts
	left := func() int {
		drafts.mu.Lock()
		defer drafts.mu.Unlock()
		return len(drafts.drafts)
	}
	if left() != 2 {
		t.Fatal(left())
	}
	if err := a.manager.Remove(two.ID); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the draft is gone", func() bool { return left() == 1 })
	if err := y.push(1, `[4]`); err == nil || err.Code != api.NotFound {
		t.Fatalf("%+v", err)
	}
	if !slices.Contains(a.log(), "draft-delete=ok: session closed  second/"+two.Name) {
		t.Fatal(a.log())
	}

	// There is a limit to how many there are. One with text, or that is open, stays.
	three := a.terminal(a.manager.Projects()[0], session.Claude)
	drafts.mu.Lock()
	drafts.max = 1
	drafts.mu.Unlock()
	if err := laptop.call(api.DraftOpen, api.DraftOpenArgs{Terminal: three.ID}, nil); err == nil || err.Message != errTooManyDrafts.Error() {
		t.Fatalf("%+v", err)
	}
	laptop.must(api.DraftClose, api.OfTerminal{Terminal: one.ID}, nil)
	laptop.must(api.DraftOpen, api.DraftOpenArgs{Terminal: three.ID}, nil)
	if left() != 1 {
		t.Fatal(left())
	}
}

// Agents have no operation for the shared draft, and theirs do not show or change it.
func TestAgentsDoNotHaveSharedDrafts(t *testing.T) {
	a := newApp(t)
	p := a.project()
	laptop, d := a.approved("Laptop")
	a.allow(d, access.AgentsAll)
	laptop.open(p.Name, "api")
	terminal := a.info(d.ID, named(p.Name, "api")).ID
	x := laptop.openDraft(terminal)
	x.must(0, `[[0,"only for people"]]`)
	x.shows("only for people")

	var got []string
	var view delegate.View
	laptop.must("agent-wait", api.AgentWaitArgs{AgentArgs: named(p.Name, "api"), Until: session.ForReady, Seconds: 1}, &view)
	draft := laptop.draft(named(p.Name, "api"), "from the agent")
	var projects api.AgentProjects
	laptop.must("agent-list", struct{}{}, &projects)
	var screen json.RawMessage
	laptop.must("agent-read", api.AgentReadArgs{AgentArgs: named(p.Name, "api"), History: 100}, &screen)
	for _, v := range []any{view, draft, projects, screen} {
		body, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, string(body))
	}
	if all := strings.Join(got, "\n"); strings.Contains(all, "only for people") {
		t.Fatal(all)
	}
	time.Sleep(3 * draftEvery)
	if text := x.now().String(); text != "only for people" || x.now().version != 1 {
		t.Fatal(text)
	}
	for _, op := range []string{"agent-draft-open", "agent-draft-push", "agent-shared-draft"} {
		if err := laptop.call(op, api.DraftOpenArgs{Terminal: terminal}, nil); err == nil || err.Code != api.NoRight {
			t.Errorf("%s: %+v", op, err)
		}
	}
}

// The app window of the host writes in the same drafts, also while remote access is off.
func TestSharedDraftInTheWindow(t *testing.T) {
	a, _, _, one, _, _ := drafted(t)
	var mu sync.Mutex
	var states []api.DraftState
	dir := t.TempDir()
	w := NewSwitch(SwitchConfig{Vault: hostkeys.Vault(filepath.Join(dir, "remote")), Files: localfiles.System{}, Addrs: local.Addrs, Listen: listenFor(filepath.Join(dir, "r")), Manager: a.manager, OnChange: func() {},
		OnDraft: func(s api.DraftState) {
			mu.Lock()
			defer mu.Unlock()
			states = append(states, s)
		}})
	t.Cleanup(w.Close)
	opened, err := w.OpenDraft(api.DraftOpenArgs{Terminal: one.ID})
	if err != nil {
		t.Fatal(err)
	}
	now := func() string {
		mu.Lock()
		defer mu.Unlock()
		c := &copyOfDraft{t: t}
		c.take(opened)
		for _, s := range states {
			c.take(s)
		}
		return c.String()
	}
	push := api.DraftPushArgs{Terminal: one.ID, Draft: opened.Draft, Client: opened.Client, Changes: []json.RawMessage{[]byte(`[[0,"from here"]]`)}}
	if err := w.PushDraft(push); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the window is told", func() bool { return now() == "from here" })
	// The same errors as for a device, without cutting anything off.
	for _, bad := range []struct {
		change string
		code   api.Code
	}{{`[2]`, ""}, {`[9,[0,"` + strings.Repeat("a", shared.MaxRunes) + `"]]`, api.DraftLong}} {
		push.Version, push.Changes = 1, []json.RawMessage{[]byte(bad.change)}
		err := w.PushDraft(push)
		if e, ok := err.(*api.Error); err == nil || bad.code != "" && (!ok || e.Code != bad.code) {
			t.Error(bad.code, err)
		}
	}
	push.Version, push.Changes = 0, nil
	if err, ok := w.PushDraft(push).(*api.Error); !ok || err.Code != api.Behind {
		t.Error(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "remote")); !os.IsNotExist(err) {
		t.Error("something was created", err)
	}
	w.CloseDraft(one.ID)
	if err := w.PushDraft(push); err == nil {
		t.Error("pushed after closing")
	}

	// It stays while remote access is turned on and off.
	if err := w.Set(true, 1); err != nil {
		t.Fatal(err)
	}
	if err := w.Set(false, 1); err != nil {
		t.Fatal(err)
	}
	if opened, err = w.OpenDraft(api.DraftOpenArgs{Terminal: one.ID}); err != nil || opened.Text == nil || *opened.Text != "from here" {
		t.Fatal(opened, err)
	}
	if err := a.manager.Remove(one.ID); err != nil {
		t.Fatal(err)
	}
	w.Changed()
	eventually(t, "the draft is gone", func() bool {
		w.drafts.mu.Lock()
		defer w.drafts.mu.Unlock()
		return len(w.drafts.drafts) == 0
	})
}

// A device and the window see each other, and many changes reach a device in few messages.
func TestSharedDraftIsGathered(t *testing.T) {
	a, _, _, one, _, _ := drafted(t)
	laptop, _ := a.approved("Laptop")
	x := laptop.openDraft(one.ID)
	opened, err := a.server.drafts.openWindow(api.DraftOpenArgs{Terminal: one.ID})
	if err != nil {
		t.Fatal(err)
	}
	const pushes = 100
	start := time.Now()
	for i := range pushes {
		args := api.DraftPushArgs{Terminal: one.ID, Draft: opened.Draft, Client: opened.Client, Version: i,
			Changes: []json.RawMessage{[]byte(fmt.Sprintf(`[%d,[0,"a"]]`, i))}, Cursor: &api.DraftSelection{Anchor: i + 1, Head: i + 1}}
		if i == 0 {
			args.Changes = []json.RawMessage{[]byte(`[[0,"a"]]`)}
		}
		if err := a.server.drafts.pushWindow(args); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Millisecond)
	}
	x.shows(strings.Repeat("a", pushes))
	took, messages := time.Since(start), len(laptop.states(one.ID))
	if most := int(took/draftEvery) + 2; messages > most {
		t.Errorf("%d messages in %v", messages, took)
	}
	if c := x.now().cursors; len(c) != 1 || c[0].Who != api.HostWindow || c[0].Person.ID != api.OwnerID || c[0].Head != pushes {
		t.Fatalf("%+v", c)
	}
	// And one who is further behind than the log gets the text.
	laptop.gate.Lock()
	for i := pushes; i < pushes+2200; i++ {
		args := api.DraftPushArgs{Terminal: one.ID, Draft: opened.Draft, Client: opened.Client, Version: i,
			Changes: []json.RawMessage{[]byte(fmt.Sprintf(`[%d]`, pushes))}}
		if err := a.server.drafts.pushWindow(args); err != nil {
			laptop.gate.Unlock()
			t.Fatal(err)
		}
	}
	time.Sleep(3 * draftEvery)
	laptop.gate.Unlock()
	eventually(t, "it has caught up", func() bool { return x.now().version == pushes+2200 })
}

// send is what an editor asks for to send what it shows now.
func (e *editing) send(text string, version int) *api.Error {
	e.d.t.Helper()
	return e.d.call(api.DraftSend, api.DraftSendArgs{Terminal: e.opened.Terminal, Draft: e.opened.Draft, Version: version, Text: text}, nil)
}

func (d *device) sendRequests() (out []api.News) {
	d.t.Helper()
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, m := range d.events {
		if m.Event != api.ControlNews {
			continue
		}
		var n api.News
		if err := json.Unmarshal(m.Data, &n); err != nil {
			d.t.Fatal(err)
		}
		if n.Kind == api.NewsSendAsked {
			out = append(out, n)
		}
	}
	return out
}

func (a *app) lastMessage(id string) string {
	_, i := a.status(id)
	return i.LastMessage
}

func (a *app) idle(id string) {
	a.t.Helper()
	eventually(a.t, "the CLI waits for a prompt", func() bool { s, _ := a.status(id); return s == session.Idle })
}

func TestSendSharedDraft(t *testing.T) {
	a := newApp(t)
	// The fake CLI tells pasted text apart in such a folder.
	folder := filepath.Join(t.TempDir(), "with-pastes")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	p := a.projectAt("work", folder)
	terminal := a.terminal(p, session.Claude)
	a.idle(terminal.ID)
	a.guests()
	var mu sync.Mutex
	var here []api.News
	a.server.cfg.OnNews = func(n api.News) {
		mu.Lock()
		defer mu.Unlock()
		here = append(here, n)
	}
	laptop, _ := a.approved("Laptop")
	rani, _ := a.approved("Rani")
	x, y := laptop.openDraft(terminal.ID), rani.openDraft(terminal.ID)
	x.must(0, `[[0,"fix the cart"]]`)
	y.must(1, `[12,[0,"","and test it 😀"]]`)
	const text = "fix the cart\nand test it 😀"
	x.shows(text)

	// Asking to send sends nothing. The others are told once, also if they have no draft open.
	ask := api.DraftAskArgs{Terminal: terminal.ID, Draft: y.opened.Draft}
	rani.must(api.DraftAsk, ask, nil)
	rani.must(api.DraftAsk, ask, nil)
	want := api.News{Terminal: terminal.ID, Kind: api.NewsSendAsked, By: api.Person{ID: "rani", Name: "Rani"}}
	eventually(t, "the laptop is asked", func() bool { return len(laptop.sendRequests()) == 1 })
	eventually(t, "it is in the draft", func() bool {
		s := laptop.states(terminal.ID)
		return len(s) > 0 && len(s[len(s)-1].Asks) == 1 && !s[len(s)-1].Asks[0].You && s[len(s)-1].Asks[0].Person == want.By
	})
	mu.Lock()
	if len(here) != 1 || here[0] != want || laptop.sendRequests()[0] != want || len(rani.sendRequests()) != 0 {
		t.Fatal(here, laptop.sendRequests(), rani.sendRequests())
	}
	mu.Unlock()

	// What the sender does not see is never sent: an older version, another text, or a draft that the sender
	// does not have open.
	for name, err := range map[string]*api.Error{
		"old version": x.send("fix the cart", 1),
		"old text":    x.send("fix the cart", 2),
		"other draft": laptop.call(api.DraftSend, api.DraftSendArgs{Terminal: terminal.ID, Draft: "other", Version: 2, Text: text}, nil),
	} {
		if err == nil || err.Code != api.DraftChangedSince {
			t.Errorf("%s: %+v", name, err)
		}
	}
	tablet, _ := a.approved("Tablet")
	if err := tablet.call(api.DraftSend, api.DraftSendArgs{Terminal: terminal.ID, Draft: x.opened.Draft, Version: 2, Text: text}, nil); err == nil || err.Code != api.DraftChangedSince {
		t.Errorf("without having it open: %+v", err)
	}
	if got := a.lastMessage(terminal.ID); got != "" {
		t.Fatal("sent:", got)
	}

	// A client that is not approved sends nothing, whatever it asks for.
	stranger := a.connect(newKey(t))
	for _, op := range []string{api.DraftSend, api.DraftAsk} {
		if err := stranger.call(op, api.DraftSendArgs{Terminal: terminal.ID, Draft: x.opened.Draft, Version: 2, Text: text}, nil); err == nil || err.Code != api.UnknownDevice {
			t.Errorf("%s: %+v", op, err)
		}
	}
	// A request that arrives late is not done.
	if err := laptop.callAt(time.Now().Add(-time.Minute), api.DraftSend, api.DraftSendArgs{Terminal: terminal.ID, Draft: x.opened.Draft, Version: 2, Text: text}, nil); err == nil || err.Code != api.Stale {
		t.Errorf("late: %+v", err)
	}

	// While another person has control, only they can send.
	rani.must("watch", api.WatchArgs{Watch: 1, Terminal: terminal.ID}, nil)
	rani.must("input", api.InputArgs{Watch: 1, Data: "\x1b[B"}, nil)
	if err := x.send(text, 2); err == nil || !strings.Contains(err.Message, "Rani has control") {
		t.Fatalf("%+v", err)
	}

	// Rani typed into the terminal, so the input there may not be empty.
	if err := y.send(text, 2); err == nil || err.Code != api.Leftover {
		t.Fatalf("%+v", err)
	}
	x.shows(text) // nothing was taken
	rani.must(api.DraftSend, api.DraftSendArgs{Terminal: terminal.ID, Draft: y.opened.Draft, Version: 2, Text: text, Empty: true}, nil)
	// The CLI got the text, as one prompt, and the draft is empty for everybody.
	eventually(t, "the CLI has answered", func() bool { return strings.Contains(a.lastMessage(terminal.ID), "and test it 😀") })
	if got := a.lastMessage(terminal.ID); !strings.HasPrefix(got, "echo: ") || !strings.HasSuffix(got, text) {
		t.Fatalf("the CLI got %q", got)
	}
	x.shows("")
	y.shows("")
	eventually(t, "nobody waits anymore", func() bool { s := laptop.states(terminal.ID); return len(s[len(s)-1].Asks) == 0 })

	// The log says who sent it, and who wrote in it, but not what.
	list, err := a.access.Log.Recent(100)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(list, func(e access.Event) bool { return e.Event == "draft-send" })
	if i < 0 || list[i].Result != "ok" || list[i].Person != "Rani" || list[i].Device != "Rani" || list[i].Terminal != terminal.Name ||
		!slices.Equal(list[i].Writers, []string{"owner (Laptop)", "Rani (Rani)"}) {
		t.Fatalf("%+v", list)
	}
	body, err := os.ReadFile(filepath.Join(a.folder, "access.log"))
	if err != nil || strings.Contains(string(body), "fix the") || strings.Contains(string(body), "test it") {
		t.Fatal(err, string(body))
	}
	if !slices.ContainsFunc(list, func(e access.Event) bool { return e.Event == "draft-ask" && e.Person == "Rani" }) {
		t.Error("asking is not in the log")
	}

	// The writers of the next draft start over, and the window of the host sends too.
	a.idle(terminal.ID)
	d := a.server.drafts
	opened, err := d.openWindow(api.DraftOpenArgs{Terminal: terminal.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.pushWindow(api.DraftPushArgs{Terminal: terminal.ID, Draft: opened.Draft, Client: opened.Client, Version: opened.Version,
		Changes: []json.RawMessage{[]byte(`[[0,"from the window"]]`)}}); err != nil {
		t.Fatal(err)
	}
	// The window has control only once Rani does not.
	send := api.DraftSendArgs{Terminal: terminal.ID, Draft: opened.Draft, Version: opened.Version + 1, Text: "from the window", Empty: true}
	if err := d.sendWindow(send); err == nil || !strings.Contains(err.Error(), "Take control first") {
		t.Fatal(err)
	}
	a.manager.Disconnected("none")
	rani.raw.Close()
	eventually(t, "control is free", func() bool { return len(a.manager.Controls()) == 0 })
	if err := d.sendWindow(send); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the CLI has answered", func() bool { return a.lastMessage(terminal.ID) == "echo: from the window" })
	list, err = a.access.Log.Recent(100)
	if err != nil {
		t.Fatal(err)
	}
	i = slices.IndexFunc(list, func(e access.Event) bool { return e.Event == "draft-send" })
	if list[i].Person != "owner" || !slices.Equal(list[i].Writers, []string{"owner"}) {
		t.Fatalf("%+v", list[i])
	}
}

// A person can only wait for so many drafts, and not for one while a text of an agent waits.
func TestAskToSendIsLimited(t *testing.T) {
	a := newApp(t)
	a.guests()
	rani, _ := a.approved("Rani")
	d := a.server.drafts
	ask := func() *api.Error {
		p := a.projectAt(fmt.Sprintf("p%d", len(a.manager.Projects())), t.TempDir())
		i := a.terminal(p, session.Claude)
		e := rani.openDraft(i.ID)
		if err := rani.call(api.DraftAsk, api.DraftAskArgs{Terminal: i.ID, Draft: e.opened.Draft}, nil); err == nil || err.Message != errAskNothing.Error() {
			t.Fatalf("asked to send nothing: %+v", err)
		}
		e.must(0, `[[0,"a"]]`)
		return rani.call(api.DraftAsk, api.DraftAskArgs{Terminal: i.ID, Draft: e.opened.Draft}, nil)
	}
	for range maxAsked {
		if err := ask(); err != nil {
			t.Fatalf("%+v", err)
		}
	}
	if err := ask(); err == nil || err.Message != errTooManyAsks.Error() {
		t.Fatalf("%+v", err)
	}
	d.mu.Lock()
	d.asked["rani"] = slices.Repeat([]time.Time{time.Now()}, maxAskedDaily)
	for _, s := range d.drafts {
		s.asks = nil
	}
	d.mu.Unlock()
	if err := ask(); err == nil || err.Message != errTooManyAsks.Error() {
		t.Fatalf("%+v", err)
	}
}

// A change that arrives while somebody sends is not typed: either nothing is sent, or what the sender saw,
// and the change stays in the draft.
func TestSendWhileOthersWrite(t *testing.T) {
	a, _, _, one, _, _ := drafted(t)
	d := a.server.drafts
	var typed []string
	var seen string
	// Instead of the terminal, which takes half a second for each. Package session tests that part.
	d.typeIn = func(_ string, _ session.Seat, text string, _ bool, take func() error) (func() session.Unsent, error) {
		if err := take(); err != nil {
			return nil, err
		}
		typed = append(typed, text)
		return func() session.Unsent { return "" }, nil
	}
	sender, writer := newDraftReader("sender"), newDraftReader("writer")
	open := func(r *draftReader) api.DraftState {
		out, ready, err := d.open(r, api.Person{ID: api.OwnerID}, api.DraftOpenArgs{Terminal: one.ID}, everyProject)
		if err != nil {
			t.Fatal(err)
		}
		ready()
		return out
	}
	open(sender)
	w := open(writer)
	draft := func() (string, int) {
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.drafts[one.ID].draft.Text(), d.drafts[one.ID].draft.Version()
	}
	push := func(version int, change string) error {
		return d.push(writer, api.DraftPushArgs{Terminal: one.ID, Draft: w.Draft, Client: w.Client, Version: version,
			Changes: []json.RawMessage{[]byte(change)}}, access.Event{}, everyProject)
	}
	sent, refused := 0, 0
	for i := range 1000 {
		before, version := draft()
		if err := push(version, fmt.Sprintf(`[[0,"<%d>"]%s]`, i, map[bool]string{true: fmt.Sprintf(",%d", len(before))}[before != ""])); err != nil {
			t.Fatal(err)
		}
		seen, version = draft()
		var wg sync.WaitGroup
		var sendErr, pushErr error
		n := len(typed)
		both := []func(){
			func() {
				_, sendErr = d.send(sender, session.Seat{}, access.Event{}, api.DraftSendArgs{Terminal: one.ID, Draft: w.Draft, Version: version, Text: seen}, everyProject)
			},
			func() { pushErr = push(version, fmt.Sprintf(`[%d,[0,"+"]]`, len(seen))) },
		}
		if i%2 == 0 {
			slices.Reverse(both)
		}
		for _, fn := range both {
			wg.Go(fn)
		}
		wg.Wait()
		if pushErr != nil {
			t.Fatal(i, pushErr)
		}
		after, _ := draft()
		switch {
		case sendErr == nil:
			sent++
			if len(typed) != n+1 || typed[n] != seen || after != "+" {
				t.Fatalf("%d: saw %q, typed %q, left %q", i, seen, typed[n:], after)
			}
		case errors.Is(sendErr, shared.ErrChanged):
			refused++
			if len(typed) != n || after != seen+"+" {
				t.Fatalf("%d: saw %q, typed %q, left %q", i, seen, typed[n:], after)
			}
		default:
			t.Fatal(i, sendErr)
		}
	}
	if sent == 0 || refused == 0 {
		t.Fatal("only one order happened", sent, refused)
	}
	t.Log(sent, "sent", refused, "refused")
}
