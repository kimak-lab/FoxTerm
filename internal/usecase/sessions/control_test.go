package sessions

import (
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"foxterm/internal/domain/session"
	"foxterm/internal/infra/pty"
)

// The window here and a second device are the owner. Rani and Budi are other persons.
var (
	ownerHere  = session.Seat{}
	ownerPhone = session.Seat{Device: "phone", Connection: "c1"}
	rani       = session.Seat{Person: session.Person{ID: "rani", Name: "Rani"}, Device: "r", Connection: "c2"}
	budi       = session.Seat{Person: session.Person{ID: "budi", Name: "Budi"}, Device: "b", Connection: "c3"}
)

// held is a terminal of an AI CLI that several persons type into.
type held struct {
	t *testing.T
	m *Manager
	s *record

	mu     sync.Mutex
	events []session.ControlEvent
}

func newHeld(t *testing.T) *held {
	t.Helper()
	h := &held{t: t}
	var err error
	h.m, err = NewManager(Config{Ports: ports, OnControl: func(e session.ControlEvent) {
		h.mu.Lock()
		defer h.mu.Unlock()
		if e.Kind != session.ControlChanged {
			h.events = append(h.events, e)
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	h.s = &record{
		id: "a", project: &project{id: "p", name: "shop"}, state: *play(session.Event{Name: "SessionStart"}), pty: &pty.PTY{},
		spec: spec{Kind: session.Claude, Name: "a"}, term: testTerminal(80, 24), input: newQueue(), changed: make(chan struct{}),
	}
	h.m.sessions = append(h.m.sessions, h.s)
	return h
}

// written returns what reached the program since the last call.
func (h *held) written() string {
	h.s.input.mu.Lock()
	defer h.s.input.mu.Unlock()
	out := string(h.s.input.buf)
	h.s.input.buf = nil
	return out
}

func (h *held) input(by session.Seat, data string) error { return h.m.InputFrom("a", by, "", data, "") }

// types checks that someone can type.
func (h *held) types(by session.Seat, data string) {
	h.t.Helper()
	if err := h.input(by, data); err != nil {
		h.t.Fatal(err)
	}
	if got := h.written(); got != data {
		h.t.Fatalf("written %q, want %q", got, data)
	}
}

// refused checks that not one byte of what someone types reaches the program.
func (h *held) refused(by session.Seat, data string) {
	h.t.Helper()
	if err := h.input(by, data); err == nil || !strings.Contains(err.Error(), "has control") {
		h.t.Fatal("not refused:", err)
	}
	if got := h.written(); got != "" {
		h.t.Fatalf("written %q", got)
	}
}

// happened returns the events since the last call, as "kind by>other".
func (h *held) happened() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	name := func(s session.Seat) string {
		if s.Person.Owner() {
			return "owner"
		}
		return s.Person.Name
	}
	var out []string
	for _, e := range h.events {
		line := string(e.Kind) + " " + name(e.By)
		if e.Other != nil {
			line += ">" + name(*e.Other)
		}
		out = append(out, line)
	}
	h.events = nil
	return strings.Join(out, ", ")
}

func (h *held) expect(events string) {
	h.t.Helper()
	if got := h.happened(); got != events {
		h.t.Fatalf("events %q, want %q", got, events)
	}
}

func (h *held) viewer(by session.Seat) *Viewer {
	return h.s.term.watch(WatchOptions{Local: by.Connection == "", Seat: by})
}

func (h *held) holder() string {
	list := h.m.Controls()
	if len(list) == 0 {
		return ""
	}
	if list[0].Holder.Person.Owner() {
		return "owner"
	}
	return list[0].Holder.Person.Name
}

func (h *held) request() string {
	if list := h.m.Controls(); len(list) > 0 {
		return list[0].Request
	}
	return ""
}

// Control only matters between persons: the devices of one type as before. Typing on another computer leaves the
// size as it is, and typing in the app window takes it back.
func TestControlOfOnePerson(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHeld(t)
		window, phone := h.viewer(ownerHere), h.viewer(ownerPhone)
		for _, step := range []struct {
			by     session.Seat
			viewer *Viewer
			take   bool
			size   string
		}{{ownerHere, window, false, ""}, {ownerPhone, phone, false, ""}, {ownerPhone, phone, true, phone.ID()}, {ownerHere, window, false, ""}, {ownerPhone, phone, false, ""}} {
			if step.take {
				if err := h.m.TakeControl("a", step.viewer.ID()); err != nil {
					t.Fatal(err)
				}
			}
			if err := h.m.InputFrom("a", step.by, step.viewer.ID(), "x", ""); err != nil || h.written() != "x" {
				t.Fatal(err)
			}
			if got := h.s.term.controlledBy(); got != step.size {
				t.Fatalf("the size is with %q", got)
			}
		}
		for _, v := range []*Viewer{window, phone} {
			if err := h.m.TakeControl("a", v.ID()); err != nil {
				t.Fatal(err)
			}
		}
		h.types(ownerHere, "y\r")
		h.expect("")
		h.m.Disconnected("c1")
		h.types(ownerPhone, "z")
		time.Sleep(time.Minute)
		h.expect("")
	})
}

// A size that someone has taken goes back to the app window once another person types, because they could not change
// it anymore. The one of the owner stays, who always can.
func TestSizeOfAnotherPerson(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHeld(t)
		phone, far, third := h.viewer(ownerPhone), h.viewer(rani), h.viewer(budi)
		for _, step := range []struct {
			taker *Viewer
			by    session.Seat
			at    *Viewer
			size  string
		}{{far, rani, far, far.ID()}, {far, budi, third, ""}, {far, ownerPhone, phone, ""}, {phone, rani, far, phone.ID()}} {
			if err := h.m.TakeControl("a", step.taker.ID()); err != nil {
				t.Fatal(err)
			}
			time.Sleep(time.Minute) // control of the typing is free again
			if err := h.m.InputFrom("a", step.by, step.at.ID(), "x", ""); err != nil {
				t.Fatal(err)
			}
			if got := h.s.term.controlledBy(); got != step.size {
				t.Fatalf("%s typed, and the size is with %q, want %q", step.by.Person.Name, got, step.size)
			}
			time.Sleep(time.Minute)
		}
	})
}

// Giving control and taking it over are about the typing. The app window keeps its size, and gets it back from somebody
// who cannot change it anymore.
func TestControlLeavesTheSize(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHeld(t)
		phone, far, third := h.viewer(ownerPhone), h.viewer(rani), h.viewer(budi)
		size := func(step, want string) {
			t.Helper()
			if got := h.s.term.controlledBy(); got != want {
				t.Fatalf("%s: the size is with %q, want %q", step, got, want)
			}
		}
		take := func(v *Viewer) {
			t.Helper()
			if err := h.m.TakeControl("a", v.ID()); err != nil {
				t.Fatal(err)
			}
		}
		h.types(rani, "a")
		take(phone)
		size("the owner takes over", "")
		take(phone)
		size("the owner fits it", phone.ID())

		time.Sleep(time.Minute)
		h.types(rani, "b")
		take(phone)
		size("the owner takes over with the size", phone.ID())

		time.Sleep(time.Minute)
		take(far)
		size("another person fits it", far.ID())
		take(phone)
		size("the owner takes over from who has the size", "")

		time.Sleep(time.Minute)
		take(far)
		if err := h.m.AskControl("a", third.ID()); err != nil {
			t.Fatal(err)
		}
		if err := h.m.AnswerControl("a", rani, h.request(), true); err != nil {
			t.Fatal(err)
		}
		size("who has the size gives control", "")
	})
}

func TestControlOfAnotherPerson(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHeld(t)
		window, far := h.viewer(ownerHere), h.viewer(rani)
		h.types(ownerHere, "a")
		h.refused(rani, "b")
		h.refused(rani, "\r")
		h.refused(rani, "\x1b[200~long paste\x1b[201~")
		// What the terminal of the other one reports by itself is dropped, without an error.
		for _, report := range []string{"\x1b[I", "\x1b[O", "\x1b[<0;4;7M", "\x1b]0;x\x07"} {
			if err := h.input(rani, report); err != nil || h.written() != "" {
				t.Fatalf("%q: %v", report, err)
			}
		}
		h.refused(rani, "\x1b]0;\r\x07") // a line break is never a report
		h.types(ownerPhone, "c")
		// Nor can the size be taken, which would take control.
		if err := h.m.TakeControl("a", far.ID()); err == nil {
			t.Fatal("took control")
		}
		if ok, err := h.m.Resize("a", far.ID(), 100, 40); ok || err != nil {
			t.Fatal("resized", err)
		}
		h.expect("")

		// Free 30 seconds after the last key, and no earlier. A report of the holder is no key.
		time.Sleep(20 * time.Second)
		h.types(ownerPhone, "\x1b[I")
		time.Sleep(controlIdle - 20*time.Second - time.Millisecond)
		h.refused(rani, "d")
		time.Sleep(time.Millisecond)
		synctest.Wait()
		if h.holder() != "" {
			t.Fatal("held by", h.holder())
		}
		// Nothing of what was refused arrives later.
		if got := h.written(); got != "" {
			t.Fatalf("written later: %q", got)
		}
		h.types(rani, "e")
		h.expect("take Rani>owner")

		// The owner asks nobody, but does not take control by typing either.
		h.refused(ownerHere, "f")
		h.refused(ownerPhone, "f")
		if err := h.m.TakeControl("a", window.ID()); err != nil {
			t.Fatal(err)
		}
		h.expect("take-over owner>Rani")
		h.types(ownerHere, "g")
		h.refused(rani, "h")

		// Free once the connection that it was used from has ended.
		time.Sleep(time.Minute)
		h.types(rani, "i")
		h.refused(budi, "j")
		h.m.Disconnected("c3") // another one
		h.refused(budi, "j")
		h.m.Disconnected("c2")
		h.types(budi, "k")
		h.expect("take Rani>owner, take Budi>Rani")

		// Someone who only looks at something else keeps control for the 30 seconds.
		// Also with the size still theirs from before, such as after the owner has typed where no viewer is.
		time.Sleep(time.Minute)
		sized := h.viewer(rani)
		h.s.term.setController(sized.ID())
		h.types(ownerHere, "n")
		if ok, err := h.m.Resize("a", sized.ID(), 100, 40); ok || err != nil {
			t.Fatal("resized while another one has control", err)
		}
		time.Sleep(time.Minute)

		lookingAway := h.viewer(budi)
		if err := h.m.TakeControl("a", lookingAway.ID()); err != nil {
			t.Fatal(err)
		}
		lookingAway.Close()
		if got := h.s.term.controlledBy(); got != "" {
			t.Fatalf("the size is with %q", got)
		}
		h.refused(rani, "l")
		time.Sleep(time.Minute)
		h.types(rani, "m")
	})
}

func TestAskForControl(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHeld(t)
		window, far, third := h.viewer(ownerHere), h.viewer(rani), h.viewer(budi)
		if h.m.AskControl("a", far.ID()) == nil {
			t.Fatal("asked for a terminal that is free")
		}
		if err := h.m.InputFrom("a", ownerHere, window.ID(), "x", ""); err != nil {
			t.Fatal(err)
		}
		h.written()
		if h.m.AskControl("a", window.ID()) == nil {
			t.Fatal("asked oneself")
		}
		ask := func() string {
			t.Helper()
			if err := h.m.AskControl("a", far.ID()); err != nil {
				t.Fatal(err)
			}
			return h.request()
		}
		first := ask()
		h.expect("ask Rani>owner")
		if ask() != first {
			t.Fatal("asking again is another request")
		}
		if h.m.AskControl("a", third.ID()) == nil {
			t.Fatal("two have asked")
		}
		h.refused(rani, "asking gives nothing")

		// Only who has control answers, and only the request that they have seen.
		for _, by := range []session.Seat{rani, budi} {
			if h.m.AnswerControl("a", by, first, true) == nil {
				t.Fatal("answered by", by.Person.Name)
			}
		}
		if h.m.AnswerControl("a", ownerHere, "other", true) == nil {
			t.Fatal("answered another request")
		}
		// Keep also says that they are there, so it starts the 30 seconds again.
		time.Sleep(20 * time.Second)
		if err := h.m.AnswerControl("a", ownerPhone, first, false); err != nil {
			t.Fatal(err)
		}
		h.expect("keep owner>Rani")
		time.Sleep(20 * time.Second)
		h.refused(rani, "kept")

		second := ask()
		if second == first || h.m.AnswerControl("a", ownerHere, first, true) == nil {
			t.Fatal("an old answer gives the new request")
		}
		if err := h.m.AnswerControl("a", ownerHere, second, true); err != nil {
			t.Fatal(err)
		}
		h.expect("ask Rani>owner, give owner>Rani")
		if got := h.s.term.controlledBy(); got != "" {
			t.Fatalf("the size is with %q", got)
		}
		h.types(rani, "given")
		h.refused(ownerHere, "gone")

		// Free with an open request: who asked is told.
		if err := h.m.AskControl("a", third.ID()); err != nil {
			t.Fatal(err)
		}
		time.Sleep(controlIdle)
		synctest.Wait()
		h.expect("ask Budi>Rani, free Budi>Rani")
		if h.m.AnswerControl("a", rani, h.request(), true) == nil {
			t.Fatal("answered without control")
		}

		// A request from a connection that has ended is gone.
		h.types(rani, "n")
		if err := h.m.AskControl("a", third.ID()); err != nil {
			t.Fatal(err)
		}
		h.m.Disconnected("c3")
		if h.request() != "" {
			t.Fatal("the request is still there")
		}
	})
}

// Answering a permission dialog or a question is typing too.
func TestControlOfAnswers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHeld(t)
		h.types(rani, "rm")
		question := func() string {
			h.m.update(h.s, func() { h.s.submission, h.s.confirmID = asking, "q" })
			return "q"
		}
		if err := h.m.Answer("a", question(), session.Answer{OK: true}); err == nil || h.written() != "" {
			t.Fatal("answered while another one has control", err)
		}
		if h.m.InputFrom("a", ownerHere, "", "\r", "q") == nil || h.written() != "" {
			t.Fatal("answered by typing")
		}
		// Not sending writes nothing, so it is allowed.
		if err := h.m.Answer("a", question(), session.Answer{}); err != nil || h.written() != "" {
			t.Fatal(err)
		}
		if err := h.m.AnswerFrom("a", rani, question(), session.Answer{OK: true}); err != nil || h.written() != "\r" {
			t.Fatal(err)
		}
	})
}

// A paste that the one before did not end must not take in what the next one types.
func TestControlEndsPaste(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHeld(t)
		h.s.term.write([]byte("\x1b[?2004h"))
		h.types(rani, session.PasteStart+"half")
		h.m.Disconnected("c2")
		if err := h.input(ownerHere, "x"); err != nil {
			t.Fatal(err)
		}
		if got := h.written(); got != session.PasteEnd+"x" {
			t.Fatalf("written %q", got)
		}
	})
}

// What is refused is not kept while a text is delivered either, and a terminal that has ended is nobody's.
func TestControlDuringDeliveryAndAtTheEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHeld(t)
		h.types(ownerHere, "a")
		h.s.delivering = true
		h.refused(rani, "b")
		if len(h.s.held) != 0 {
			t.Fatalf("kept %q", h.s.held)
		}
		h.s.delivering = false
		h.m.update(h.s, func() {
			h.s.dead = true
			h.s.releaseLocked()
		})
		if h.holder() != "" {
			t.Fatal("held by", h.holder())
		}
	})
}

// An agent cannot type into a terminal that another person than the owner has control of, also if the
// user has turned confirming off.
func TestControlKeepsAgentsOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHeld(t)
		h.m.cfg.SkipConfirm = true
		h.types(rani, "a")
		for name, act := range map[string]func() (session.Info, error){
			"type":   func() (session.Info, error) { return h.m.Type("shop/a", "rm -r build") },
			"key":    func() (session.Info, error) { return h.m.Key("shop/a", []string{"Down"}) },
			"submit": func() (session.Info, error) { return h.m.Submit(t.Context(), "shop/a") },
		} {
			if _, err := act(); err == nil || !strings.Contains(err.Error(), "has control") {
				t.Fatal(name, "was not refused:", err)
			}
			if got := h.written(); got != "" {
				t.Fatalf("%s wrote %q", name, got)
			}
		}

		// Once it is free, or the owner has it, agents type as before.
		time.Sleep(controlIdle)
		h.types(ownerPhone, "b")
		if _, err := h.m.Type("shop/a", "ls"); err != nil {
			t.Fatal(err)
		}
		if got := h.written(); got != "ls" {
			t.Fatalf("written %q", got)
		}
	})
}

// Two persons type at the same time, while control moves between them. Exactly what was accepted arrives:
// one byte for each.
func TestControlWhileBothType(t *testing.T) {
	h := newHeld(t)
	window := h.viewer(ownerHere)
	var accepted [2]int
	var typists sync.WaitGroup
	stop := make(chan struct{})
	for i, by := range []session.Seat{ownerPhone, rani} {
		typists.Go(func() {
			for range 2000 {
				if h.input(by, string("or"[i])) == nil {
					accepted[i]++
				}
			}
		})
	}
	moved := make(chan struct{})
	go func() {
		defer close(moved)
		for {
			select {
			case <-stop:
				return
			default:
			}
			_ = h.m.TakeControl("a", window.ID())
			h.m.Disconnected("c2")
			h.m.Controls()
		}
	}()
	typists.Wait()
	close(stop)
	<-moved
	got := h.written()
	if o, r := strings.Count(got, "o"), strings.Count(got, "r"); o != accepted[0] || r != accepted[1] || o+r != len(got) {
		t.Fatalf("%d and %d were accepted, and %d and %d arrived", accepted[0], accepted[1], o, r)
	}
}

func TestLimit(t *testing.T) {
	h := newHeld(t)
	// One that has not been opened since FoxTerm started has no screen.
	h.m.sessions = append(h.m.sessions, &record{id: "saved", project: h.s.project, spec: spec{Kind: session.Claude, Name: "saved"}})
	guest := session.Seat{Person: session.Person{ID: "g", Name: "Budi"}, Connection: "c"}
	owner := session.Seat{}
	h.types(guest, "x")
	h.m.mu.Lock()
	h.s.held = []byte("later")
	h.m.mu.Unlock()

	h.m.Limit("c", map[string]bool{"p": true})
	h.m.Limit("other", nil)
	h.m.Limit("", nil)
	if c := h.m.Controls(); len(c) != 1 || string(h.s.held) != "later" {
		t.Fatalf("%+v, %q", c, h.s.held)
	}
	h.m.Limit("c", map[string]bool{"another": true})
	if c := h.m.Controls(); len(c) != 0 || h.s.held != nil {
		t.Errorf("%+v, %q", c, h.s.held)
	}
	h.types(owner, "y")
}
