package host

import (
	"crypto/ed25519"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/session"
)

// guests makes the devices called Rani and Budi those of other persons. There are no guests yet, so
// these are test identities.
func (a *app) guests() {
	a.server.cfg.Identify = func(d access.Device) session.Person {
		switch d.Name {
		case "Rani", "Budi":
			return session.Person{ID: strings.ToLower(d.Name), Name: d.Name}
		}
		return session.Person{}
	}
}

// controls returns the newest list of who has control that the device got.
func (d *device) controls() []api.Control {
	d.t.Helper()
	d.mu.Lock()
	defer d.mu.Unlock()
	var list api.Controls
	for _, m := range d.events {
		if m.Event == api.ControlChanged {
			list = api.Controls{}
			if err := json.Unmarshal(m.Data, &list); err != nil {
				d.t.Error(err)
			}
		}
	}
	return list.Terminals
}

func (d *device) control() api.Control {
	d.t.Helper()
	if list := d.controls(); len(list) > 0 {
		return list[0]
	}
	return api.Control{}
}

// news returns what the device was told once, as "kind by".
func (d *device) news() string {
	d.t.Helper()
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []string
	for _, m := range d.events {
		if m.Event == api.ControlNews {
			var n api.News
			if err := json.Unmarshal(m.Data, &n); err != nil {
				d.t.Error(err)
			}
			out = append(out, n.Kind+" "+n.By.Name)
		}
	}
	return strings.Join(out, ",")
}

func (d *device) told(events ...string) (n int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, m := range d.events {
		if slices.Contains(events, m.Event) {
			n++
		}
	}
	return n
}

// types sends what someone types, and returns why it was refused, or "".
func (d *device) types(data string) string {
	d.t.Helper()
	if err := d.call("input", api.InputArgs{Watch: 1, Data: data}, nil); err != nil {
		return err.Message
	}
	return ""
}

// shown connects a device, which shows a terminal.
func (a *app) shown(name, terminal string) *device {
	a.t.Helper()
	d, _ := a.approved(name)
	d.must("projects", struct{}{}, nil)
	d.must("watch", api.WatchArgs{Watch: 1, Terminal: terminal}, nil)
	eventually(a.t, "the terminal is shown", func() bool { return d.received(1) > 0 })
	return d
}

func TestControlOfAnotherPerson(t *testing.T) {
	a := newApp(t)
	a.guests()
	a.useFakeShell()
	p := a.project()
	shell := a.terminal(p, session.Shell)
	laptop, rani, budi := a.shown("Laptop", shell.ID), a.shown("Rani", shell.ID), a.shown("Budi", shell.ID)
	refused := func(d *device, data string) {
		t.Helper()
		if got := d.types(data); !strings.Contains(got, "has control") {
			t.Fatal("not refused:", got)
		}
	}
	accepted := func(d *device, data string) {
		t.Helper()
		if got := d.types(data); got != "" {
			t.Fatal(got)
		}
	}
	arrives := func(text string) {
		t.Helper()
		eventually(t, text+" arrives", func() bool { return laptop.shows(1, text) })
	}

	accepted(laptop, "echo fir''st\r")
	arrives("first")
	refused(rani, "echo intru''der\r")
	for _, op := range []struct {
		name string
		args any
	}{
		{"take-control", api.OfWatch{Watch: 1}},
		{"confirm", api.ConfirmArgs{Terminal: shell.ID, OK: true}},
	} {
		if err := rani.call(op.name, op.args, nil); err == nil {
			t.Error("allowed:", op.name)
		}
	}
	var resized bool
	if err := rani.call("resize", api.SizeArgs{Watch: 1, Cols: 99, Rows: 33}, &resized); err != nil || resized {
		t.Error("resized", err)
	}
	within(t, time.Second, "who has control", func() bool { return rani.control().Terminal == shell.ID })
	if got := rani.control(); got.Holder.ID != api.OwnerID || got.Yours || got.MayTake || got.Request != "" {
		t.Fatalf("%+v", got)
	}
	// The same person, here or on another device, is told nothing.
	if got := laptop.controls(); len(got) != 0 || len(a.server.Controls()) != 0 {
		t.Fatalf("%+v %+v", got, a.server.Controls())
	}

	// Ask, and keep.
	rani.must(api.ControlAsk, api.OfWatch{Watch: 1}, nil)
	within(t, time.Second, "the request", func() bool { return laptop.control().Request != "" })
	within(t, time.Second, "the request at the host", func() bool {
		list := a.server.Controls()
		return len(list) == 1 && list[0].Request != ""
	})
	if got := laptop.control(); got.Asker.Name != "Rani" || !got.Yours {
		t.Fatalf("%+v", got)
	}
	within(t, time.Second, "waiting", func() bool { return rani.control().Asked })
	if err := budi.call(api.ControlAsk, api.OfWatch{Watch: 1}, nil); err == nil {
		t.Error("two have asked")
	}
	first := laptop.control().Request
	if got := budi.control(); got.Request != "" || got.Asker != (api.Person{}) || got.Asked {
		t.Errorf("a third one is told about the request: %+v", got)
	}
	for _, d := range []*device{rani, budi} {
		if d.call(api.ControlAnswer, api.ControlAnswerArgs{Watch: 1, Request: first, Give: true}, nil) == nil {
			t.Fatal("answered without control")
		}
	}
	laptop.must(api.ControlAnswer, api.ControlAnswerArgs{Watch: 1, Request: first}, nil)
	within(t, time.Second, "kept", func() bool { return rani.news() == "kept " && !rani.control().Asked })
	refused(rani, "echo ke''pt\r")

	// Ask, and give.
	rani.must(api.ControlAsk, api.OfWatch{Watch: 1}, nil)
	within(t, time.Second, "the request", func() bool { r := laptop.control().Request; return r != "" && r != first })
	laptop.must(api.ControlAnswer, api.ControlAnswerArgs{Watch: 1, Request: laptop.control().Request, Give: true}, nil)
	within(t, time.Second, "given", func() bool { return rani.news() == "kept ,given " && len(rani.controls()) == 0 })
	accepted(rani, "echo gi''ven\r")
	arrives("given")
	refused(laptop, "echo not''yet\r")
	within(t, time.Second, "who has control now", func() bool { return laptop.control().Holder.Name == "Rani" })
	if got := laptop.control(); !got.MayTake || got.Yours {
		t.Fatalf("%+v", got)
	}
	if got := a.server.Controls(); len(got) != 1 || got[0].Holder.Name != "Rani" || !got[0].MayTake {
		t.Fatalf("%+v", got)
	}
	// The other one of the guests has to ask too.
	refused(budi, "echo bu''di\r")

	// The owner takes over, and who had control is told.
	laptop.must("take-control", api.OfWatch{Watch: 1}, nil)
	within(t, time.Second, "taken", func() bool { return rani.news() == "kept ,given ,taken " })
	refused(rani, "echo af''ter\r")
	accepted(laptop, "echo ba''ck\r")
	arrives("back")
	if got := budi.news(); got != "" {
		t.Error("a third one is told:", got)
	}
	// Nothing that was refused has arrived, also not now.
	for _, text := range []string{"intru", "notyet", "not''yet", "af''ter", "bu''di", "ke''pt"} {
		if laptop.shows(1, text) {
			t.Errorf("%q has arrived", text)
		}
	}

	// The log has every move between two persons with both names, and nothing that was typed.
	events, err := a.access.Log.Recent(1000)
	if err != nil {
		t.Fatal(err)
	}
	var moves []string
	for _, e := range slices.Backward(events) {
		if !strings.HasPrefix(e.Event, "control-") {
			continue
		}
		moves = append(moves, e.Event+" "+e.Person+">"+e.Other)
		if e.Device == "" || e.DeviceID == "" || e.Project != p.Name || e.Terminal != shell.Name {
			t.Errorf("%+v", e)
		}
	}
	want := []string{"control-ask Rani>owner", "control-keep owner>Rani", "control-ask Rani>owner", "control-give owner>Rani", "control-take-over owner>Rani"}
	if !slices.Equal(moves, want) {
		t.Errorf("%v, want %v", moves, want)
	}
	body, err := os.ReadFile(filepath.Join(a.folder, "access.log"))
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"echo", "intru", "given"} {
		if strings.Contains(strings.ReplaceAll(string(body), "control-give", ""), text) {
			t.Errorf("the log has what was typed: %q", text)
		}
	}
}

// Once the connection of who has control has ended, the next one types without asking.
func TestControlWhenTheConnectionEnds(t *testing.T) {
	a := newApp(t)
	a.guests()
	a.useFakeShell()
	p := a.project()
	shell := a.terminal(p, session.Shell)
	rani, budi := a.shown("Rani", shell.ID), a.shown("Budi", shell.ID)
	if got := rani.types("x"); got != "" {
		t.Fatal(got)
	}
	within(t, time.Second, "the window of the host is told", func() bool { return len(a.server.Controls()) == 1 })
	if got := budi.types("y"); got == "" {
		t.Fatal("not refused")
	}
	// Looking at something else does not give it up.
	rani.must("unwatch", api.OfWatch{Watch: 1}, nil)
	if got := budi.types("y"); got == "" {
		t.Fatal("not refused")
	}
	rani.raw.Close()
	within(t, time.Second, "free", func() bool { return len(a.server.Controls()) == 0 })
	if got := budi.types("y"); got != "" {
		t.Fatal(got)
	}
	events, err := a.access.Log.Recent(1000)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(events, func(e access.Event) bool {
		return e.Event == "control-take" && e.Person == "Budi" && e.Other == "Rani"
	}) {
		t.Errorf("%+v", events)
	}
}

// Devices of one person type into the same terminal as before, without asking and without being told.
func TestControlOfTheOwnDevices(t *testing.T) {
	a := newApp(t)
	a.useFakeShell()
	p := a.project()
	shell := a.terminal(p, session.Shell)
	laptop, tablet := a.shown("Laptop", shell.ID), a.shown("Tablet", shell.ID)
	for range 5 {
		for _, d := range []*device{laptop, tablet} {
			if got := d.types("x"); got != "" {
				t.Fatal(got)
			}
			d.must("take-control", api.OfWatch{Watch: 1}, nil)
		}
		if err := a.manager.Input(shell.ID, "x", ""); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(3 * presenceEvery)
	for _, d := range []*device{laptop, tablet} {
		if n := d.told(api.ControlChanged, api.ControlNews); n != 0 {
			t.Error("told", n, "times")
		}
	}
	events, err := a.access.Log.Recent(1000)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		if strings.HasPrefix(e.Event, "control-") {
			t.Errorf("%+v", e)
		}
	}
}

// A client with a version from before cannot get around the rules. It is told nothing that it would not
// understand.
func TestControlWithOldClient(t *testing.T) {
	a := newApp(t)
	a.guests()
	a.useFakeShell()
	p := a.project()
	shell := a.terminal(p, session.Shell)
	key := newKey(t)
	if _, err := a.access.Add(key.Public().(ed25519.PublicKey), "Rani"); err != nil {
		t.Fatal(err)
	}
	hello := api.Hello("client-0")
	hello.Features = []string{api.FeatureAgents, api.FeaturePorts, api.FeatureFiles, api.FeaturePresence}
	old := a.connectAs(key, hello)
	old.must("projects", struct{}{}, nil)
	old.must("watch", api.WatchArgs{Watch: 1, Terminal: shell.ID}, nil)
	if err := a.manager.Input(shell.ID, "x", ""); err != nil {
		t.Fatal(err)
	}
	for _, data := range []string{"y", "\r", "\x03", "\x1b[200~z\x1b[201~"} {
		if got := old.types(data); !strings.Contains(got, "has control") {
			t.Errorf("%q: %q", data, got)
		}
	}
	if old.call("take-control", api.OfWatch{Watch: 1}, nil) == nil {
		t.Error("took control")
	}
	var resized bool
	if err := old.call("resize", api.SizeArgs{Watch: 1, Cols: 99, Rows: 33}, &resized); err != nil || resized {
		t.Error("resized", err)
	}
	time.Sleep(3 * presenceEvery)
	if n := old.told(api.ControlChanged, api.ControlNews); n != 0 {
		t.Error("an old client got", n, "events")
	}
}

// Who may not see a project learns nothing about control in it.
func TestControlOfProjectsThatMayNotBeSeen(t *testing.T) {
	a := newApp(t)
	a.guests()
	a.useFakeShell()
	p := a.project()
	shell := a.terminal(p, session.Shell)
	rani := a.shown("Rani", shell.ID)
	a.server.sight = func(string, string) bool { return false }
	if err := a.manager.Input(shell.ID, "x", ""); err != nil {
		t.Fatal(err)
	}
	time.Sleep(3 * presenceEvery)
	if n := rani.told(api.ControlChanged, api.ControlNews); n != 0 {
		t.Error("told", n, "times")
	}
}

// Two persons type at the same time through their connections: all of one is accepted, and none of the
// other.
func TestControlWhenBothTypeAtOnce(t *testing.T) {
	a := newApp(t)
	a.guests()
	a.useFakeShell()
	p := a.project()
	shell := a.terminal(p, session.Shell)
	rani, budi := a.shown("Rani", shell.ID), a.shown("Budi", shell.ID)
	const keys = 200
	var accepted [2]int
	var typists sync.WaitGroup
	for i, d := range []*device{rani, budi} {
		typists.Go(func() {
			var answers []<-chan api.Message
			for range keys {
				answer, err := d.send(time.Now(), "input", api.InputArgs{Watch: 1, Data: "x"})
				if err != nil {
					t.Error(err)
					return
				}
				answers = append(answers, answer)
			}
			for _, answer := range answers {
				select {
				case m := <-answer:
					if m.Error == nil {
						accepted[i]++
					}
				case <-time.After(20 * time.Second):
					t.Error("no answer")
					return
				}
			}
		})
	}
	typists.Wait()
	if accepted[0]+accepted[1] != keys || accepted[0] != 0 && accepted[1] != 0 {
		t.Error("accepted:", accepted)
	}
}
