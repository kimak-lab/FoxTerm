package client

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/domain/session"
	"foxterm/internal/infra/agentcli"
	localfiles "foxterm/internal/infra/files"
	"foxterm/internal/infra/hostkeys"
	localports "foxterm/internal/infra/local"
	"foxterm/internal/infra/storage"
	"foxterm/internal/usecase/sessions"
)

func TestWaiting(t *testing.T) {
	info := func(s session.Status, from *session.Origin) session.Info {
		return session.Info{Status: s, Origin: from}
	}
	agent := &session.Origin{Device: "laptop"}
	computer := func(s Status, terminals ...session.Info) State {
		return State{Status: s, Projects: []session.Project{{}, {Terminals: terminals}}}
	}
	for name, c := range map[string]struct {
		local  []session.Info
		others []State
		want   int
	}{
		"nothing": {},
		"every question here": {
			local: []session.Info{info(session.Permission, nil), info(session.Question, nil), info(session.Confirm, nil), info(session.Confirm, agent)},
			want:  4,
		},
		"nobody has to do anything": {
			local:  []session.Info{info(session.Idle, nil), info(session.Working, nil), info(session.Ended, agent)},
			others: []State{computer(Online, info(session.Idle, agent), info(session.Working, agent))},
		},
		"sessions of agents on other computers": {
			local: []session.Info{info(session.Question, nil)},
			others: []State{
				computer(Online, info(session.Confirm, agent), info(session.Permission, agent)),
				computer(Online, info(session.Question, agent)),
			},
			want: 4,
		},
		"what the user opened there": {others: []State{computer(Online, info(session.Permission, nil))}},
		"no connection": {
			others: []State{computer(Waiting, info(session.Confirm, agent)), computer(Stopped, info(session.Confirm, agent))},
		},
	} {
		if got := waiting(c.local, c.others); got != c.want {
			t.Errorf("%s: %d, want %d", name, got, c.want)
		}
	}
}

// The focus of the window on the host is not typing, so it leaves the size with whoever typed last.
func TestFocusDoesNotTakeControl(t *testing.T) {
	a := newApp(t)
	a.useFakeShell()
	p, err := a.manager.CreateProject("work", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	info, err := a.manager.Start(session.StartOptions{ProjectID: p.ID, Kind: session.Shell})
	if err != nil {
		t.Fatal(err)
	}
	window, err := a.manager.Watch(info.ID, sessions.WatchOptions{Local: true})
	if err != nil {
		t.Fatal(err)
	}
	other, err := a.manager.Watch(info.ID, sessions.WatchOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.manager.TakeControl(info.ID, other.ID()); err != nil {
		t.Fatal(err)
	}
	here := local{Manager: a.manager}
	for data, want := range map[string]string{"\x1b[I": other.ID(), "x": ""} {
		if err := a.manager.TakeControl(info.ID, other.ID()); err != nil {
			t.Fatal(err)
		}
		if err := here.Input(info.ID, window.ID(), data, ""); err != nil {
			t.Fatal(err)
		}
		if got := a.manager.Projects()[0].Terminals[0].Controller; got != want {
			t.Errorf("after %q control is with %q", data, got)
		}
	}
}

// TestAnswerAgentFromHere sends the text of an agent from the window of the other computer.
func TestAnswerAgentFromHere(t *testing.T) {
	a := newApp(t)
	c, s := a.client(a.open)
	eventually(t, "online", isOnline(c))
	p, err := a.manager.CreateProject("shop", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.manager.StartDelegated(session.Origin{Device: "d", Name: "laptop"}, session.StartOptions{ProjectID: p.ID, Name: "api"}); err != nil {
		t.Fatal(err)
	}
	d, err := a.manager.DelegatedAt("d", "shop/api")
	if err != nil {
		t.Fatal(err)
	}
	if i := d.Wait(t.Context(), session.ForReady, 20*time.Second); i.Status != session.Idle {
		t.Fatal(i)
	}
	here := func() session.Info { return find(c.Projects(), "api") }
	ask := func(text string) {
		t.Helper()
		if _, err := d.Write(text, false); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Ask(); err != nil {
			t.Fatal(err)
		}
		eventually(t, "the question", func() bool { return here().Question != nil && here().Question.Text == text })
	}

	ask("declined text")
	if i := here(); i.Origin == nil || i.Origin.Name != "laptop" || i.Question.From != "laptop" || i.Question.Leftover {
		t.Fatalf("%+v %+v", i.Origin, i.Question)
	}
	if err := c.Answer(here().ID, here().ConfirmID, session.Answer{}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "declined", func() bool { return here().Declined })

	shown, err := c.Attach(here().ID)
	if err != nil {
		t.Fatal(err)
	}
	const text = "the  second <b>text</b>"
	ask(text)
	if err := c.Answer(here().ID, here().ConfirmID, session.Answer{OK: true}); err == nil || !strings.Contains(err.Error(), "cannot show the text") {
		t.Fatal("sent without showing the text", err)
	}

	// What else is typed has to be cleared first, and then the question is another one.
	before := here().ConfirmID
	if err := c.Input(here().ID, shown.Viewer, "x", ""); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the leftover", func() bool { return here().ConfirmID != before && here().Question != nil && here().Question.Leftover })
	if err := c.Answer(here().ID, before, session.Answer{OK: true, Shown: true, Empty: true}); err == nil {
		t.Fatal("sent with the answer to an earlier question")
	}
	if err := c.Answer(here().ID, here().ConfirmID, session.Answer{OK: true, Shown: true}); err == nil || !strings.Contains(err.Error(), "Clear it first") {
		t.Fatal("sent with other text", err)
	}
	if err := c.Answer(here().ID, here().ConfirmID, session.Answer{OK: true, Shown: true, Empty: true}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "sent", func() bool { return here().Status == session.Idle && s.has(shown.Viewer, text) })
	if unsent := here().Unsent; unsent != "" {
		t.Fatal(unsent)
	}
}

// TestFilesOfAnyComputer asks for files by the ID of a project, as the window does.
func TestFilesOfAnyComputer(t *testing.T) {
	m, err := sessions.NewManager(sessions.Config{Ports: localports.Ports(agentcli.Config{}), Store: storage.At(filepath.Join(t.TempDir(), "projects.json")), OnChange: func() {}})
	if err != nil {
		t.Fatal(err)
	}
	p, err := m.CreateProject("shop", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(p.Path, ".env"), "TOKEN=very-secret")
	terminals := NewTerminals(m, nil, localfiles.System{}, NewComputers(ComputersConfig{Folder: hostkeys.Vault(t.TempDir()), OnChange: func() {}}), nil)

	here, err := terminals.Of(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if list, err := here.ListFiles(t.Context(), p.ID, ""); err != nil || len(list.Entries) != 1 || list.Entries[0].Name != ".env" {
		t.Errorf("%v %+v", err, list)
	}
	if env, err := here.ReadFile(t.Context(), p.ID, ".env", false); err != nil || !env.Secret || env.Text != "" {
		t.Errorf("%v %+v", err, env)
	}
	paths := slices.Repeat([]string{".env"}, api.MaxFilesExist+1)
	if there, err := here.FilesExist(t.Context(), p.ID, paths); err != nil || len(there) != len(paths) || !there[0] || there[api.MaxFilesExist] {
		t.Errorf("%v %v", err, there)
	}

	// A project of a computer that is not in the list is never read here instead.
	if b, err := terminals.Of("gone:" + p.ID); err == nil || b != nil {
		t.Errorf("%v %v", b, err)
	}
}
