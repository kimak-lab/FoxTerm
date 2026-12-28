package host

import (
	"crypto/ed25519"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/session"
	"foxterm/internal/fakecli"
	"foxterm/internal/infra/agentcli"
	localfiles "foxterm/internal/infra/files"
	"foxterm/internal/infra/hostkeys"
	"foxterm/internal/infra/local"
	"foxterm/internal/infra/storage"
	"foxterm/internal/usecase/sessions"
)

// commentApp is an app with the Switch and the hooks of the manager, as the app has them.
type commentApp struct {
	*app
	sw *Switch
}

// newCommentApp keeps the keys, the projects, and the comments in folder, so that another one can go on
// with them. identify can be nil.
func newCommentApp(t *testing.T, folder string, identify func(access.Device) session.Person) *commentApp {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("", "aco")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	a := &commentApp{app: &app{t: t, socket: filepath.Join(dir, "r"), folder: filepath.Join(folder, "remote")}}
	var sw *Switch
	a.manager, err = sessions.NewManager(sessions.Config{
		Ports:            local.Ports(agentcli.Config{Hook: []string{exe, "hook"}, Socket: filepath.Join(dir, "s"), Env: append(os.Environ(), anyShell, fakecli.FastExit, fakecli.Shell)}),
		Options:          session.Options{Claude: exe, Codex: exe, Shell: exe},
		Store:            storage.At(filepath.Join(folder, "projects.json")),
		OnChange:         func() { sw.Changed() },
		OnRenamed:        func(p, from, to string) { sw.TerminalRenamed(p, from, to) },
		OnProjectRemoved: func(p, name string) { sw.ProjectRemoved(p, name) },
	})
	if err != nil {
		t.Fatal(err)
	}
	sw = NewSwitch(SwitchConfig{Vault: hostkeys.Vault(a.folder), Files: localfiles.System{}, Addrs: local.Addrs, Listen: listenFor(a.socket), Manager: a.manager, App: "host-1", OnChange: func() {},
		Comments: storage.At(filepath.Join(folder, "comments.json")), Identify: identify})
	if err := sw.Set(true, 1); err != nil {
		t.Fatal(err)
	}
	a.sw, a.access, a.server = sw, sw.store, sw.server
	t.Cleanup(a.stop)
	return a
}

func (a *commentApp) stop() {
	a.sw.Close()
	a.manager.Shutdown()
}

func (a *commentApp) listed(terminal string) []api.CommentThread {
	a.t.Helper()
	out, err := a.sw.Comments(terminal)
	if err != nil {
		a.t.Fatal(err)
	}
	return out.Threads
}

// counted returns the newest counts that the device got, by terminal.
func (d *device) counted() map[string]api.CommentCount {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := map[string]api.CommentCount{}
	for _, m := range d.events {
		if m.Event == api.CommentsChanged {
			var list api.CommentCountList
			if err := json.Unmarshal(m.Data, &list); err != nil {
				d.t.Error(err)
			}
			clear(out)
			for _, n := range list.Terminals {
				out[n.Terminal] = n
			}
		}
	}
	return out
}

func (d *device) comments(terminal string) []api.CommentThread {
	d.t.Helper()
	var out api.CommentThreads
	d.must(api.CommentList, api.OfTerminal{Terminal: terminal}, &out)
	return out.Threads
}

func TestComments(t *testing.T) {
	a := newCommentApp(t, t.TempDir(), nil)
	p := a.project()
	shell := a.terminal(p, session.Shell)
	one, _ := a.approved("Laptop")
	two, _ := a.approved("Tablet")
	one.must(api.CommentCounts, struct{}{}, nil)
	two.must(api.CommentCounts, struct{}{}, nil)

	one.must(api.CommentAdd, api.CommentAddArgs{Terminal: shell.ID, Quote: "panic: <nil>", Text: "Why? secret-comment"}, nil)
	within(t, time.Second, "the count", func() bool { return two.counted()[shell.ID].Open == 1 })
	thread := two.comments(shell.ID)[0]
	first := thread.Comments[0]
	if thread.Quote != "panic: <nil>" || first.Text != "Why? secret-comment" || first.Author.Device != "Laptop" || first.Author.You ||
		first.Author.Person.ID != api.OwnerID || !first.MayDelete || first.At == 0 {
		t.Fatalf("%+v", thread)
	}
	if !one.comments(shell.ID)[0].Comments[0].Author.You {
		t.Fatal("not of this device")
	}

	// A reply and Resolve of another device, and of the window here.
	version := one.counted()[shell.ID].Version
	two.must(api.CommentAdd, api.CommentAddArgs{Terminal: shell.ID, Thread: thread.ID, Text: "Fixed."}, nil)
	within(t, time.Second, "the reply", func() bool { return one.counted()[shell.ID].Version != version })
	if err := a.sw.ResolveComment(api.CommentResolveArgs{Terminal: shell.ID, Thread: thread.ID, Resolved: true}); err != nil {
		t.Fatal(err)
	}
	within(t, time.Second, "resolved", func() bool { return one.counted()[shell.ID].Open == 0 && two.counted()[shell.ID].Open == 0 })
	got := one.comments(shell.ID)[0]
	if !got.Resolved || got.ResolvedBy == nil || got.ResolvedBy.Device != "" || got.ResolvedBy.You || len(got.Comments) != 2 {
		t.Fatalf("%+v", got)
	}
	if n := a.sw.CommentCounts(); len(n) != 1 || n[0].Terminal != shell.ID || n[0].Open != 0 {
		t.Fatalf("%+v", n)
	}

	two.must(api.CommentDelete, api.CommentDeleteArgs{Terminal: shell.ID, Thread: thread.ID, Comment: first.ID}, nil)
	if got := a.listed(shell.ID)[0]; !got.Comments[0].Deleted || got.Quote != "" {
		t.Fatalf("%+v", got)
	}
	if err := a.sw.DeleteComment(api.CommentDeleteArgs{Terminal: shell.ID, Thread: thread.ID, Comment: got.Comments[1].ID}); err != nil {
		t.Fatal(err)
	}
	within(t, time.Second, "gone", func() bool { return len(one.counted()) == 0 })

	// Who has done what is in the log, without the texts and quotes.
	all := strings.Join(a.log(), "\n")
	for _, line := range []string{"comment-add=ok Laptop work/" + shell.Name, "comment-reply=ok Tablet", "comment-resolve=ok  work", "comment-delete=ok Tablet", "comment-delete=ok  work"} {
		if !strings.Contains(all, line) {
			t.Errorf("no %q in\n%s", line, all)
		}
	}
	body, err := os.ReadFile(filepath.Join(a.folder, "access.log"))
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"secret-comment", "panic", "Fixed"} {
		if strings.Contains(string(body), private) {
			t.Error("the log has", private)
		}
	}
}

// Comments stay when a terminal is opened again, is renamed, and when the app is started again. Closing the
// terminal keeps them, and removing the project deletes them.
func TestCommentsStay(t *testing.T) {
	folder := t.TempDir()
	a := newCommentApp(t, folder, nil)
	p := a.project()
	shell := a.terminal(p, session.Claude) // only sessions of an AI CLI can be renamed
	one, _ := a.approved("Laptop")
	one.must(api.CommentAdd, api.CommentAddArgs{Terminal: shell.ID, Text: "Read me tomorrow."}, nil)
	a.stop()

	a = newCommentApp(t, folder, nil)
	p = a.manager.Projects()[0]
	saved := p.Terminals[0]
	if saved.ID == shell.ID || len(a.listed(saved.ID)) != 1 {
		t.Fatal("not there after a restart")
	}
	opened, err := a.manager.Open(saved.ID)
	if err != nil || opened.ID == saved.ID {
		t.Fatal(opened, err)
	}
	if len(a.listed(opened.ID)) != 1 {
		t.Fatal("not there after it was opened again")
	}
	if _, err := a.manager.Rename(p.Name+"/"+opened.Name, "renamed"); err != nil {
		t.Fatal(err)
	}
	if got := a.listed(opened.ID); len(got) != 1 || got[0].Comments[0].Text != "Read me tomorrow." {
		t.Fatal("not there after a rename", got)
	}
	if err := a.manager.Remove(opened.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := a.sw.Comments(opened.ID); err == nil {
		t.Fatal("a closed terminal has no comments to show")
	}
	again, err := a.manager.Start(session.StartOptions{ProjectID: p.ID, Kind: session.Claude, Name: "renamed"})
	if err != nil {
		t.Fatal(err)
	}
	if len(a.listed(again.ID)) != 1 {
		t.Fatal("not there in a new terminal with the name")
	}

	for name, remove := range map[string]func(session.Project) error{
		"by the user": func(p session.Project) error { return a.manager.RemoveProject(p.ID) },
		"over MCP": func(p session.Project) error {
			for _, t := range a.manager.Projects()[0].Terminals {
				if err := a.manager.Remove(t.ID); err != nil {
					return err
				}
			}
			return a.manager.DeleteProject(p.Name)
		},
	} {
		p := a.manager.Projects()
		if len(p) == 0 {
			fresh := a.project()
			a.terminal(fresh, session.Shell)
			p = a.manager.Projects()
			if err := a.sw.AddComment(api.CommentAddArgs{Terminal: p[0].Terminals[0].ID, Text: "Read me tomorrow."}); err != nil {
				t.Fatal(err)
			}
		}
		if err := remove(p[0]); err != nil {
			t.Fatal(name, err)
		}
		body, err := os.ReadFile(filepath.Join(folder, "comments.json"))
		if err != nil || strings.Contains(string(body), "Read me") || strings.Contains(string(body), p[0].ID) {
			t.Fatal(name, string(body), err)
		}
	}
	if all := strings.Join(a.log(), "\n"); !strings.Contains(all, "comment-delete=ok: project removed  work/renamed") {
		t.Error(all)
	}
}

// Nothing about the comments of a project that a device may not see reaches it, also not that there are
// some. Until there are guests, only Server.sight hides a project, as in the tests of drafts.
func TestCommentsOfProjectsThatMayNotBeSeen(t *testing.T) {
	a := newCommentApp(t, t.TempDir(), nil)
	shown := a.project()
	secret, err := a.manager.CreateProject("secret", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	open, closed := a.terminal(shown, session.Shell), a.terminal(secret, session.Shell)
	a.server.sight = func(device, project string) bool { return project != secret.ID }
	if err := a.sw.AddComment(api.CommentAddArgs{Terminal: closed.ID, Quote: "secret-quote", Text: "secret-text"}); err != nil {
		t.Fatal(err)
	}
	thread := a.listed(closed.ID)[0]

	d, _ := a.approved("Laptop")
	d.must(api.CommentCounts, struct{}{}, nil)
	d.must(api.CommentAdd, api.CommentAddArgs{Terminal: open.ID, Text: "here"}, nil)
	within(t, time.Second, "the count", func() bool { return d.counted()[open.ID].Open == 1 })
	missing := d.call(api.CommentList, api.OfTerminal{Terminal: "nothing"}, nil)
	for op, args := range map[string]any{
		api.CommentList:    api.OfTerminal{Terminal: closed.ID},
		api.CommentAdd:     api.CommentAddArgs{Terminal: closed.ID, Thread: thread.ID, Text: "x"},
		api.CommentResolve: api.CommentResolveArgs{Terminal: closed.ID, Thread: thread.ID, Resolved: true},
		api.CommentDelete:  api.CommentDeleteArgs{Terminal: closed.ID, Thread: thread.ID, Comment: thread.Comments[0].ID},
	} {
		if err := d.call(op, args, nil); err == nil || missing == nil || *err != *missing {
			t.Error(op, err, missing)
		}
	}
	// The thread of a hidden terminal is not reached through one that may be seen.
	if err := d.call(api.CommentResolve, api.CommentResolveArgs{Terminal: open.ID, Thread: thread.ID, Resolved: true}, nil); err == nil || err.Code != api.NotFound {
		t.Error(err)
	}
	time.Sleep(3 * commentsEvery)
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, m := range d.events {
		if m.Event == api.CommentsChanged && strings.Contains(string(m.Data), closed.ID) {
			t.Error(string(m.Data))
		}
	}
	if got := a.listed(closed.ID)[0]; got.Resolved || len(got.Comments) != 1 {
		t.Fatalf("%+v", got)
	}
}

// Who is not the owner can delete only their own comments. Guests do not exist yet, so this uses a test
// identity.
func TestCommentsOfAGuest(t *testing.T) {
	guest := newKey(t)
	a := newCommentApp(t, t.TempDir(), func(d access.Device) session.Person {
		if d.Name == "Rani's PC" {
			return session.Person{ID: "rani", Name: "Rani"}
		}
		return session.Person{}
	})
	p := a.project()
	shell := a.terminal(p, session.Shell)
	if _, err := a.access.Add(guest.Public().(ed25519.PublicKey), "Rani's PC"); err != nil {
		t.Fatal(err)
	}
	d := a.connect(guest)
	if err := a.sw.AddComment(api.CommentAddArgs{Terminal: shell.ID, Text: "of the owner"}); err != nil {
		t.Fatal(err)
	}
	d.must(api.CommentAdd, api.CommentAddArgs{Terminal: shell.ID, Text: "of Rani"}, nil)
	threads := d.comments(shell.ID)
	owners, hers := threads[0], threads[1]
	if owners.Comments[0].MayDelete || !hers.Comments[0].MayDelete || hers.Comments[0].Author.Person != (api.Person{ID: "rani", Name: "Rani"}) {
		t.Fatalf("%+v", threads)
	}
	if err := d.call(api.CommentDelete, api.CommentDeleteArgs{Terminal: shell.ID, Thread: owners.ID, Comment: owners.Comments[0].ID}, nil); err == nil || err.Code != api.NoRight {
		t.Fatal(err)
	}
	d.must(api.CommentDelete, api.CommentDeleteArgs{Terminal: shell.ID, Thread: hers.ID, Comment: hers.Comments[0].ID}, nil)
	d.must(api.CommentAdd, api.CommentAddArgs{Terminal: shell.ID, Text: "again"}, nil)
	again := a.listed(shell.ID)[1]
	if !again.Comments[0].MayDelete {
		t.Fatal("the owner may not delete it")
	}
	if err := a.sw.DeleteComment(api.CommentDeleteArgs{Terminal: shell.ID, Thread: again.ID, Comment: again.Comments[0].ID}); err != nil {
		t.Fatal(err)
	}
	if all := strings.Join(a.log(), "\n"); !strings.Contains(all, "comment-delete=ok Rani's PC") {
		t.Error(all)
	}
}

func TestCommentsCutOffAndSlowDown(t *testing.T) {
	a := newCommentApp(t, t.TempDir(), nil)
	p := a.project()
	shell := a.terminal(p, session.Shell)
	d, _ := a.approved("Laptop")
	refused := 0
	for range commentBurst + 5 {
		if err := d.call(api.CommentAdd, api.CommentAddArgs{Terminal: shell.ID, Text: "x"}, nil); err != nil {
			if err.Code != api.Busy {
				t.Fatal(err)
			}
			refused++
		}
	}
	if refused == 0 || len(a.listed(shell.ID)) > commentBurst+1 {
		t.Fatal("no limit", refused)
	}

	bad, _ := a.approved("Tablet")
	bad.send(time.Now(), api.CommentAdd, api.CommentAddArgs{Terminal: shell.ID, Text: strings.Repeat("x", 4001)})
	if !bad.hasEnded(2 * time.Second) {
		t.Fatal("still connected")
	}
	if all := strings.Join(a.log(), "\n"); !strings.Contains(all, "request comment-add=disconnected: too long Tablet") {
		t.Error(all)
	}
	// A change that arrives much later is not made, because the sender has seen something else.
	before := len(a.listed(shell.ID))
	other, _ := a.approved("Phone")
	if err := other.callAt(time.Now().Add(-2*staleAfter), api.CommentAdd, api.CommentAddArgs{Terminal: shell.ID, Text: "late"}, nil); err == nil || err.Code != api.Stale {
		t.Fatal(err)
	}
	if len(a.listed(shell.ID)) != before {
		t.Fatal("added")
	}
}

// A device with a version without comments is not told anything about them.
func TestCommentsWithOldClient(t *testing.T) {
	a := newCommentApp(t, t.TempDir(), nil)
	p := a.project()
	shell := a.terminal(p, session.Shell)
	key := newKey(t)
	if _, err := a.access.Add(key.Public().(ed25519.PublicKey), "Old"); err != nil {
		t.Fatal(err)
	}
	hello := api.Hello("client-0")
	hello.Features = []string{api.FeatureAgents, api.FeaturePorts, api.FeatureFiles}
	old := a.connectAs(key, hello)
	old.must("projects", struct{}{}, nil)
	if err := a.sw.AddComment(api.CommentAddArgs{Terminal: shell.ID, Text: "x"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(3 * commentsEvery)
	old.mu.Lock()
	defer old.mu.Unlock()
	for _, m := range old.events {
		if m.Event == api.CommentsChanged {
			t.Error("an old device got", string(m.Data))
		}
	}
}
