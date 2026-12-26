package client

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/session"
)

// drafting returns a client that collects what it is told about shared drafts.
func (a *app) drafting() (*Client, func() []api.DraftState) {
	a.t.Helper()
	key := newKey(a.t)
	public := key.Public().(ed25519.PublicKey)
	if _, err := a.access.Add(public, "Laptop "+access.DeviceID(public)); err != nil {
		a.t.Fatal(err)
	}
	var mu sync.Mutex
	var told []api.DraftState
	c := Start(Config{Host: Host{ID: "h1", Name: "Desktop", Address: "desktop", Key: a.access.Key().Public().(ed25519.PublicKey)},
		Key: key, App: "client", Open: a.open, OnOutput: func(session.Output) {}, OnChange: func() {},
		OnDraft: func(d api.DraftState) {
			mu.Lock()
			defer mu.Unlock()
			told = append(told, d)
		}})
	a.t.Cleanup(c.Close)
	eventually(a.t, "online", isOnline(c))
	return c, func() []api.DraftState {
		mu.Lock()
		defer mu.Unlock()
		return append([]api.DraftState(nil), told...)
	}
}

func TestSharedDraftOfAnotherComputer(t *testing.T) {
	a := newApp(t)
	a.useFakeShell()
	p, err := a.manager.CreateProject("work", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	info, err := a.manager.Start(session.StartOptions{ProjectID: p.ID, Kind: session.Claude})
	if err != nil {
		t.Fatal(err)
	}
	id := "h1:" + info.ID
	writer, _ := a.drafting()
	reader, told := a.drafting()
	mine, err := writer.OpenDraft(api.DraftOpenArgs{Terminal: id})
	if err != nil || mine.Terminal != id || mine.Text == nil {
		t.Fatal(mine, err)
	}
	if _, err := reader.OpenDraft(api.DraftOpenArgs{Terminal: id}); err != nil {
		t.Fatal(err)
	}
	push := api.DraftPushArgs{Terminal: id, Draft: mine.Draft, Client: mine.Client, Cursor: &api.DraftSelection{Anchor: 1, Head: 1}}
	// Each waits for the one before, so that the host does not end the connection.
	const pushes = 2 * 40
	start := time.Now()
	for i := range pushes {
		push.Version, push.Changes = i, []json.RawMessage{[]byte(`[[0,"<a>"],` + strconv.Itoa(3*i) + `]`)}
		if i == 0 {
			push.Changes = []json.RawMessage{[]byte(`[[0,"<a>"]]`)}
		}
		if err := writer.PushDraft(push); err != nil {
			t.Fatal(i, err)
		}
	}
	if took := time.Since(start); took < (pushes-1)*draftEvery {
		t.Error("too fast:", took)
	}
	version := func() int {
		list := told()
		if len(list) == 0 {
			return 0
		}
		return list[len(list)-1].Version
	}
	eventually(t, "the other one is told", func() bool { return version() == pushes })
	for _, d := range told() {
		if d.Terminal != id {
			t.Fatal(d.Terminal)
		}
	}
	last := told()[len(told())-1]
	if len(last.Cursors) != 1 || last.Cursors[0].Client != mine.Client {
		t.Fatalf("%+v", last.Cursors)
	}

	// Too much is refused here, so that the host does not end the connection.
	push.Version, push.Changes = pushes, []json.RawMessage{[]byte(`[[0,"` + strings.Repeat("a", 300<<10) + `"]]`)}
	if err := writer.PushDraft(push); err == nil || !isOnline(writer)() {
		t.Fatal(err)
	}

	// The changes reach the host as they are written here. Half of a surrogate pair is therefore refused,
	// and does not silently become another text.
	push.Changes = []json.RawMessage{[]byte(`[` + strconv.Itoa(3*pushes) + `,[0,"\ud83d"]]`)}
	if err := writer.PushDraft(push); err == nil {
		t.Fatal("accepted")
	}
	// Until then, the connection that has ended is still there for a moment.
	var again api.DraftState
	eventually(t, "online again", func() bool {
		again, err = writer.OpenDraft(api.DraftOpenArgs{Terminal: id, Draft: mine.Draft, Version: pushes, Client: mine.Client})
		return err == nil
	})
	if again.Version != pushes || again.Client != mine.Client || len(again.Updates) != 0 || again.Text != nil {
		t.Fatal(again, err)
	}
	// Asking to send, and sending, with the IDs of this computer.
	if err := reader.AskDraft(api.DraftAskArgs{Terminal: id, Draft: mine.Draft}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "who asks is in the draft", func() bool {
		list := told()
		asks := list[len(list)-1].Asks
		return len(asks) == 1 && asks[0].You
	})
	eventually(t, "the CLI waits for a prompt", func() bool {
		return a.manager.Projects()[0].Terminals[0].Status == session.Idle
	})
	full, err := writer.OpenDraft(api.DraftOpenArgs{Terminal: id})
	if err != nil {
		t.Fatal(err)
	}
	send := api.DraftSendArgs{Terminal: id, Draft: full.Draft, Version: full.Version - 1, Text: *full.Text}
	var refused *api.Error
	if err := writer.SendDraft(send); !errors.As(err, &refused) || refused.Code != api.DraftChangedSince {
		t.Fatal(err)
	}
	// The fake CLI does not take several lines, so take them out first.
	push.Version, push.Changes, push.Cursor = full.Version, []json.RawMessage{[]byte(`[[` + strconv.Itoa(len(*full.Text)) + `,"go on"]]`)}, nil
	push.Client = full.Client
	if err := writer.PushDraft(push); err != nil {
		t.Fatal(err)
	}
	send.Version, send.Text = full.Version+1, "go on"
	if err := writer.SendDraft(send); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the CLI got it", func() bool { return a.manager.Projects()[0].Terminals[0].LastMessage == "echo: go on" })
	if err := writer.CloseDraft(id); err != nil {
		t.Fatal(err)
	}
}

// A host of an earlier version is not asked anything about drafts.
func TestSharedDraftWithAnEarlierHost(t *testing.T) {
	s := newStranger(t, api.FeatureAgents, api.FeaturePresence, api.FeatureControl)
	s.set("projects", struct{}{})
	c := Start(Config{Host: s.host("Old"), Key: newKey(t), App: "client", Open: s.open, OnOutput: func(session.Output) {}, OnChange: func() {}})
	t.Cleanup(c.Close)
	eventually(t, "online", isOnline(c))
	_, open := c.OpenDraft(api.DraftOpenArgs{Terminal: "h:x"})
	push := c.PushDraft(api.DraftPushArgs{Terminal: "h:x"})
	closed := c.CloseDraft("h:x")
	for _, err := range []error{open, push, closed} {
		if err != errNoDrafts {
			t.Error(err)
		}
	}
	for _, err := range []error{c.SendDraft(api.DraftSendArgs{Terminal: "h:x"}), c.AskDraft(api.DraftAskArgs{Terminal: "h:x"})} {
		if err != errNoDraftSend {
			t.Error(err)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, op := range s.asked {
		if strings.HasPrefix(op, "draft") {
			t.Error("asked", op)
		}
	}
}
