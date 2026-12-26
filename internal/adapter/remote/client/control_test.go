package client

import (
	"crypto/ed25519"
	"strings"
	"sync"
	"testing"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/session"
	localfiles "foxterm/internal/infra/files"
	"foxterm/internal/usecase/sessions"
)

// guest makes a device called Rani one of another person. There are no guests yet, so this is a test
// identity.
func guest(d access.Device) session.Person {
	if d.Name == "Rani" {
		return session.Person{ID: "rani", Name: "Rani"}
	}
	return session.Person{}
}

// soon waits for what has to happen within a second.
func soon(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for start := time.Now(); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Since(start) > time.Second {
			t.Fatalf("not within a second: %s", what)
		}
	}
}

// The window of the host and the client of another person, both with the code that the app runs.
func TestControlBetweenTheWindowAndAGuest(t *testing.T) {
	a := newApp(t)
	a.useFakeShell()
	key := newKey(t)
	if _, err := a.access.Add(key.Public().(ed25519.PublicKey), "Rani"); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var news []string
	out := newScreen()
	c := Start(Config{
		Host: Host{ID: "h1", Name: "Desktop", Address: "desktop", Key: a.access.Key().Public().(ed25519.PublicKey)},
		Key:  key, App: "client", Open: a.open, OnOutput: out.add, OnChange: func() {},
		OnControlNews: func(n api.News) {
			mu.Lock()
			defer mu.Unlock()
			news = append(news, n.Kind+" "+n.Terminal)
		},
	})
	t.Cleanup(c.Close)
	told := func() string {
		mu.Lock()
		defer mu.Unlock()
		return strings.Join(news, ",")
	}
	eventually(t, "online", isOnline(c))
	p, err := a.manager.CreateProject("work", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	info, err := a.manager.Start(session.StartOptions{ProjectID: p.ID, Kind: session.Shell, Name: "sh"})
	if err != nil {
		t.Fatal(err)
	}
	here := local{a.manager, sessions.NewWindow(a.manager, func(session.Output) {}), localfiles.System{}}
	mine, err := here.Attach(info.ID)
	if err != nil {
		t.Fatal(err)
	}
	id := "h1:" + info.ID
	theirs, err := c.Attach(id)
	if err != nil {
		t.Fatal(err)
	}
	refused := func(err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "has control") {
			t.Fatal("not refused:", err)
		}
	}
	controlOfRani := func() api.Control {
		if list := c.Controls(); len(list) == 1 {
			return list[0]
		}
		return api.Control{}
	}
	atHost := func() api.Control {
		if list := a.server.Controls(); len(list) == 1 {
			return list[0]
		}
		return api.Control{}
	}

	if err := here.Input(info.ID, mine.Viewer, "echo he''re\r", ""); err != nil {
		t.Fatal(err)
	}
	refused(c.Input(id, theirs.Viewer, "echo the''re\r", ""))
	refused(c.TakeControl(id, theirs.Viewer))
	soon(t, "who has control", func() bool { return controlOfRani().Terminal == id })

	if err := c.AskControl(id, theirs.Viewer); err != nil {
		t.Fatal(err)
	}
	soon(t, "the request", func() bool { return atHost().Request != "" })
	if err := here.AnswerControl(info.ID, mine.Viewer, atHost().Request, true); err != nil {
		t.Fatal(err)
	}
	soon(t, "the answer", func() bool { return told() == "given "+id })
	if err := c.Input(id, theirs.Viewer, "echo gi''ven\r", ""); err != nil {
		t.Fatal(err)
	}
	eventually(t, "what was typed", func() bool { return out.has(theirs.Viewer, "given") })
	// A paste in several parts is refused as a whole.
	refused(here.Input(info.ID, mine.Viewer, "x", ""))
	soon(t, "the window of the host is told", func() bool { return atHost().Holder.Name == "Rani" && atHost().MayTake })

	if err := here.TakeControl(info.ID, mine.Viewer); err != nil {
		t.Fatal(err)
	}
	soon(t, "taken", func() bool { return told() == "given "+id+",taken "+id })
	refused(c.Input(id, theirs.Viewer, strings.Repeat("y", maxInput+10), ""))
	if out.has(theirs.Viewer, "there") || out.has(theirs.Viewer, "the''re") || out.has(theirs.Viewer, "yyyy") {
		t.Error("what was refused has arrived")
	}

	c.Close()
	if got := c.Controls(); len(got) != 0 {
		t.Errorf("still told: %+v", got)
	}
}
