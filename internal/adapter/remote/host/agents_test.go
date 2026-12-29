package host

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/delegate"
	"foxterm/internal/domain/session"
	"foxterm/internal/fakecli"
	localfiles "foxterm/internal/infra/files"
	"foxterm/internal/infra/hostkeys"
	"foxterm/internal/infra/local"
)

// allow does what the owner does in the window.
func (a *app) allow(d access.Device, mode access.AgentMode, projects ...session.Project) {
	a.t.Helper()
	agents := access.Agents{Mode: mode}
	for _, p := range projects {
		agents.Projects = append(agents.Projects, access.AgentProject{ID: p.ID, Path: p.Path})
	}
	if err := a.server.SetAgents(d.ID, agents, false); err != nil {
		a.t.Fatal(err)
	}
}

func (a *app) projectAt(name, path string) session.Project {
	a.t.Helper()
	p, err := a.manager.CreateProject(name, path)
	if err != nil {
		a.t.Fatal(err)
	}
	return p
}

func named(project, terminal string) api.AgentArgs {
	return api.AgentArgs{Project: project, Terminal: terminal}
}

// open starts a session as an agent, and waits until it accepts a prompt.
func (d *device) open(project, name string) {
	d.t.Helper()
	d.must("agent-start", delegate.Start{Project: project, Name: name}, nil)
	var v delegate.View
	d.must("agent-wait", api.AgentWaitArgs{AgentArgs: named(project, name), Until: session.ForReady, Seconds: 20}, &v)
	if v.Status != session.Idle {
		d.t.Fatalf("%+v", v)
	}
}

func (d *device) draft(at api.AgentArgs, text string) delegate.Draft {
	d.t.Helper()
	var out delegate.Draft
	d.must("agent-draft", api.AgentDraftArgs{AgentArgs: at, Text: text}, &out)
	return out
}

// info returns the session of an agent as the window of the host shows it.
func (a *app) info(device string, at api.AgentArgs) session.Info {
	a.t.Helper()
	d, err := a.manager.DelegatedAt(device, at.Project+"/"+at.Terminal)
	if err != nil {
		a.t.Fatal(err)
	}
	return d.Info()
}

// refusesAll checks that every operation of agents is refused.
func (a *app) refusesAll(d *device, p session.Project, code api.Code) {
	a.t.Helper()
	n := 0
	for op, args := range a.everything(p, "") {
		if !strings.HasPrefix(op, access.AgentPrefix) {
			continue
		}
		n++
		if err := d.call(op, args, nil); err == nil || err.Code != code {
			a.t.Errorf("%s: %+v", op, err)
		}
	}
	if n != 7 {
		a.t.Errorf("%d operations", n)
	}
}

func TestAgentsAreOff(t *testing.T) {
	folder, key := filepath.Join(t.TempDir(), "remote"), newKey(t)
	a := newAppIn(t, folder)
	p := a.project()
	public := key.Public().(ed25519.PublicKey)
	info, err := a.access.Add(public, "Laptop")
	if err != nil {
		t.Fatal(err)
	}
	d := a.connect(key)
	a.refusesAll(d, p, api.AgentsOff)
	d.must("start", api.StartArgs{ProjectID: p.ID, Kind: session.Shell}, nil) // the user of the device still can

	a.allow(info, access.AgentsAll)
	d.open("work", "a")
	a.allow(info, access.AgentsOff)
	a.refusesAll(d, p, api.AgentsOff)

	// A device that is approved again starts over.
	a.allow(info, access.AgentsAll)
	d.must("agent-list", struct{}{}, nil)
	if err := a.server.Remove(info.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := a.access.Add(public, "Laptop"); err != nil {
		t.Fatal(err)
	}
	a.refusesAll(a.connect(key), p, api.AgentsOff)

	// So does one with a choice of a later version.
	info.Agents = access.Agents{Mode: "some", Projects: []access.AgentProject{{ID: p.ID, Path: p.Path}}}
	later := filepath.Join(t.TempDir(), "remote")
	if err := os.Mkdir(later, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(later, "devices.json"), marshal([]access.Device{info}), 0o600); err != nil {
		t.Fatal(err)
	}
	b := newAppIn(t, later)
	b.refusesAll(b.connect(key), b.project(), api.AgentsOff)
}

func TestSetAgents(t *testing.T) {
	a := newApp(t)
	p := a.project()
	_, info := a.approved("Laptop")
	chosen := func(id, path string) access.Agents {
		return access.Agents{Mode: access.AgentsChosen, Projects: []access.AgentProject{{ID: id, Path: path}}}
	}
	for name, agents := range map[string]access.Agents{
		"no mode": {}, "an unknown mode": {Mode: "some"}, "no project": {Mode: access.AgentsChosen},
		"a project that is gone": chosen("x", p.Path), "another folder": chosen(p.ID, t.TempDir()),
	} {
		if a.server.SetAgents(info.ID, agents, false) == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	if a.server.SetAgents("x", access.Agents{Mode: access.AgentsAll}, false) == nil {
		t.Error("an unknown device was accepted")
	}
	a.allow(info, access.AgentsChosen, p)
	a.allow(info, access.AgentsAll)
	a.allow(info, access.AgentsOff)
	log := strings.Join(slices.DeleteFunc(a.log(), func(l string) bool { return !strings.HasPrefix(l, "agents-allowed") }), "\n")
	if !strings.HasSuffix(log, "agents-allowed=chosen: 1 Laptop\nagents-allowed=all Laptop\nagents-allowed=off Laptop") {
		t.Error(log)
	}
}

// Agents do everything from the start to the end, and the user answers.
func TestAgentSession(t *testing.T) {
	a := newApp(t)
	p := a.project()
	d, info := a.approved("Laptop")
	a.allow(info, access.AgentsChosen, p)
	at := named("work", "api")
	d.open("work", "api")
	i := a.info(info.ID, at)
	if i.Origin == nil || i.Origin.Name != "Laptop" || i.Cwd != p.Path {
		t.Errorf("%+v", i)
	}
	var answers []json.RawMessage
	do := func(op string, args any) (v delegate.View) {
		t.Helper()
		var raw json.RawMessage
		d.must(op, args, &raw)
		answers = append(answers, raw)
		if err := json.Unmarshal(raw, &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	wait := func(until session.WaitFor) delegate.View {
		t.Helper()
		return do("agent-wait", api.AgentWaitArgs{AgentArgs: at, Until: until, Seconds: 20})
	}

	if err := d.call("agent-submit", at, nil); err == nil || err.Code != api.Failed {
		t.Errorf("%+v", err)
	}
	const secret, other = "correct-horse-battery", "staple"
	d.draft(at, other)
	if v := do("agent-read", api.AgentReadArgs{AgentArgs: at, History: 200}); v.Draft != other || !strings.Contains(v.Screen, "FAKE") {
		t.Errorf("%+v", v)
	}
	if v := do("agent-submit", at); v.Status != session.Confirm {
		t.Errorf("%+v", v)
	}
	if err := d.call("agent-draft", api.AgentDraftArgs{AgentArgs: at, Text: "more"}, nil); err == nil {
		t.Error("the text was changed while the user reads it")
	}
	if i = a.info(info.ID, at); i.Question == nil || i.Question.Text != other || i.Question.From != "Laptop" {
		t.Fatalf("%+v", i)
	}
	// A window of v0.7.0 does not show the text, so it can only decline.
	old := map[string]any{"terminal": i.ID, "confirmId": i.ConfirmID, "ok": true}
	if err := d.call("confirm", old, nil); err == nil || a.info(info.ID, at).Status != session.Confirm {
		t.Error("sent a text that nobody has seen", err)
	}
	old["ok"] = false
	d.must("confirm", old, nil)
	if v := wait(session.ForAnswer); !v.Declined || v.Draft != "" || v.Status != session.Idle {
		t.Errorf("%+v", v)
	}

	d.draft(at, "wrong")
	do("agent-draft", api.AgentDraftArgs{AgentArgs: at, Text: secret, Replace: true})
	do("agent-submit", at)
	i = a.info(info.ID, at)
	d.must("confirm", api.ConfirmArgs{Terminal: i.ID, ConfirmID: i.ConfirmID, OK: true, Shown: true}, nil)
	if v := wait(session.ForDone); v.LastMessage != "echo: "+secret || v.Status != session.Idle || v.Cut {
		t.Errorf("%+v", v)
	}

	// Only the user answers a permission dialog.
	d.draft(at, "need permission")
	do("agent-submit", at)
	i = a.info(info.ID, at)
	if err := a.manager.Answer(i.ID, i.ConfirmID, session.Answer{OK: true, Shown: true}); err != nil {
		t.Fatal(err)
	}
	if v := wait(session.ForDone); v.Status != session.Permission || !strings.Contains(strings.Join(v.Waiting, " "), "rm x") {
		t.Errorf("%+v", v)
	}
	if d.call("agent-draft", api.AgentDraftArgs{AgentArgs: at, Text: "y"}, nil) == nil || d.call("agent-submit", at, nil) == nil {
		t.Error("an agent got around the dialog")
	}
	if err := a.manager.Input(i.ID, "y\r", ""); err != nil {
		t.Fatal(err)
	}
	wait(session.ForDone)
	do("agent-list", struct{}{})
	do("agent-stop", at)
	if n := len(a.manager.Delegated(info.ID)); n != 0 {
		t.Error(n, "sessions")
	}

	for _, raw := range answers {
		for _, hidden := range []string{p.Path, p.ID, i.ID, i.ConfirmID} {
			if strings.Contains(string(raw), hidden) {
				t.Errorf("an agent got %q: %s", hidden, raw)
			}
		}
	}
	log := a.log()
	for _, want := range []string{
		"agent-start=ok Laptop work/api", "agent-draft=ok Laptop work/api", "agent-draft=failed Laptop work/api",
		"agent-submit=ok Laptop work/api", "agent-confirm=declined Laptop work/api", "agent-confirm=ok Laptop work/api",
		"agent-stop=ok Laptop work/api",
	} {
		if !slices.Contains(log, want) {
			t.Errorf("%q is not in the log:\n%s", want, strings.Join(log, "\n"))
		}
	}
	reads := 0
	for _, line := range log {
		if line == "agent-read=ok Laptop work/api" {
			reads++
		}
	}
	if reads != 1 {
		t.Error("reading is in the log", reads, "times")
	}
	body, err := os.ReadFile(filepath.Join(a.folder, "access.log"))
	if err != nil {
		t.Fatal(err)
	}
	for _, hidden := range []string{secret, other, "need permission", "rm x", "FAKE", p.Path} {
		if strings.Contains(string(body), hidden) {
			t.Errorf("%q is in the log", hidden)
		}
	}
	if !strings.Contains(string(body), `"via":"agent"`) {
		t.Error("the log does not say that it was an agent")
	}
}

// Whatever an agent may not use looks the same as what does not exist.
func TestAgentSeesOnlyItsOwn(t *testing.T) {
	a := newApp(t)
	open, closed, moved := a.projectAt("open", t.TempDir()), a.projectAt("closed", t.TempDir()), a.projectAt("moved", t.TempDir())
	d, info := a.approved("Laptop")
	other, tablet := a.approved("Tablet")
	a.allow(info, access.AgentsAll)
	a.allow(tablet, access.AgentsAll)
	for _, p := range []string{"open", "closed", "moved"} {
		d.open(p, "own")
	}
	other.open("open", "tablet")
	for name, kind := range map[string]session.Kind{"user": session.Claude, "sh": session.Shell} {
		if _, err := a.manager.Start(session.StartOptions{ProjectID: open.ID, Kind: kind, Name: name}); err != nil {
			t.Fatal(err)
		}
	}
	a.allow(info, access.AgentsChosen, open, moved)
	if _, err := a.manager.ChangeProjectFolder(moved.ID, t.TempDir()); err != nil {
		t.Fatal(err)
	}

	var list api.AgentProjects
	d.must("agent-list", struct{}{}, &list)
	if len(list.Projects) != 1 || list.Projects[0].Name != "open" || len(list.Projects[0].Sessions) != 1 || list.Projects[0].Sessions[0].Name != "own" {
		t.Errorf("%+v", list)
	}
	for _, at := range []api.AgentArgs{
		named("none", "own"), named("open", "none"), named("closed", "own"), named("moved", "own"),
		named("open", "tablet"), named("open", "user"), named("open", "sh"), named("", ""), named("open/own", ""), named("open", ""),
	} {
		for op, args := range map[string]any{
			"agent-draft": api.AgentDraftArgs{AgentArgs: at, Text: "x"}, "agent-submit": at, "agent-stop": at, "agent-read": api.AgentReadArgs{AgentArgs: at},
			"agent-wait": api.AgentWaitArgs{AgentArgs: at, Until: session.ForDone, Seconds: 1},
		} {
			if err := d.call(op, args, nil); err == nil || *err != *errAgentNotFound {
				t.Errorf("%s %+v: %+v", op, at, err)
			}
		}
	}
	for _, name := range []string{"none", "closed", "moved", "", closed.ID, closed.Path} {
		if err := d.call("agent-start", delegate.Start{Project: name, Name: "b"}, nil); err == nil || *err != *errAgentNotFound {
			t.Errorf("start in %s: %+v", name, err)
		}
	}
	if n := len(a.manager.List()); n != 5 { // without the shell
		t.Error(n, "sessions")
	}
	// The only thing that shows: a name in a project that the agent may use.
	if err := d.call("agent-start", delegate.Start{Project: "open", Name: "user"}, nil); err == nil || err.Code != api.Failed {
		t.Errorf("%+v", err)
	}
}

// What happens to a project, and whether agents may still use it, if it was chosen and if all are allowed.
func TestAgentProjects(t *testing.T) {
	must := func(t *testing.T, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for name, c := range map[string]struct {
		change      func(t *testing.T, a *app, p session.Project)
		project     string
		chosen, all bool
		suspended   bool
	}{
		"nothing": {func(*testing.T, *app, session.Project) {}, "work", true, true, false},
		"another name": {func(t *testing.T, a *app, p session.Project) {
			_, err := a.manager.RenameProject(p.ID, "new")
			must(t, err)
		}, "new", true, true, false},
		"another folder": {func(t *testing.T, a *app, p session.Project) {
			_, err := a.manager.ChangeProjectFolder(p.ID, t.TempDir())
			must(t, err)
		}, "work", false, true, true},
		"another folder and back": {func(t *testing.T, a *app, p session.Project) {
			_, err := a.manager.ChangeProjectFolder(p.ID, t.TempDir())
			must(t, err)
			_, err = a.manager.ChangeProjectFolder(p.ID, p.Path)
			must(t, err)
		}, "work", true, true, false},
		"removed and created again": {func(t *testing.T, a *app, p session.Project) {
			must(t, a.manager.RemoveProject(p.ID))
			a.projectAt(p.Name, p.Path)
		}, "work", false, true, false},
		"a folder in it": {func(t *testing.T, a *app, p session.Project) {
			sub := filepath.Join(p.Path, "sub")
			must(t, os.Mkdir(sub, 0o700))
			a.projectAt("sub", sub)
		}, "sub", false, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			for mode, want := range map[access.AgentMode]bool{access.AgentsChosen: c.chosen, access.AgentsAll: c.all} {
				a := newApp(t)
				p := a.project()
				d, info := a.approved("Laptop")
				if mode == access.AgentsAll {
					a.allow(info, mode)
				} else {
					a.allow(info, mode, p)
				}
				c.change(t, a, p)
				var list api.AgentProjects
				d.must("agent-list", struct{}{}, &list)
				listed := slices.ContainsFunc(list.Projects, func(p delegate.Project) bool { return p.Name == c.project })
				err := d.call("agent-start", delegate.Start{Project: c.project, Name: "a"}, nil)
				if listed != want || (err == nil) != want || err != nil && *err != *errAgentNotFound {
					t.Errorf("%s: listed %v, started %+v", mode, listed, err)
				}
				device, _ := a.access.Device(info.ID)
				for _, p := range agentAccess(a.manager, device).Projects {
					if p.Name == c.project && (p.Allowed != want || p.Changed != (c.suspended && mode == access.AgentsChosen)) {
						t.Errorf("%s: the window shows %+v", mode, p)
					}
				}
			}
		})
	}
}

// A session stays where it was opened, and follows the name of its project.
func TestAgentSessionFollowsProject(t *testing.T) {
	a := newApp(t)
	p := a.project()
	d, info := a.approved("Laptop")
	a.allow(info, access.AgentsChosen, p)
	d.open("work", "a")
	sub := filepath.Join(p.Path, "sub")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	a.projectAt("sub", sub)
	if _, err := a.manager.RenameProject(p.ID, "new"); err != nil {
		t.Fatal(err)
	}
	d.must("agent-read", api.AgentReadArgs{AgentArgs: named("new", "a")}, nil)
	if err := d.call("agent-read", api.AgentReadArgs{AgentArgs: named("work", "a")}, nil); err == nil || *err != *errAgentNotFound {
		t.Errorf("%+v", err)
	}

	// Another folder takes the text back that the user was asked about.
	at := named("new", "a")
	d.draft(at, "old")
	d.must("agent-submit", at, nil)
	if _, err := a.manager.ChangeProjectFolder(p.ID, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if i := a.manager.List()[0]; i.Status != session.Idle || i.Question != nil || i.Unsent != session.Withdrawn {
		t.Errorf("%+v", i)
	}
}

// A session that was opened before its project got another folder goes on for the user. Agents never get
// it back, whatever is allowed later, and it looks to them as if it did not exist.
func TestAgentSessionInOldFolder(t *testing.T) {
	change := func(t *testing.T, a *app, id, path string) {
		t.Helper()
		if _, err := a.manager.ChangeProjectFolder(id, path); err != nil {
			t.Fatal(err)
		}
	}
	for name, c := range map[string]struct {
		do     func(t *testing.T, a *app, p session.Project)
		usable bool
	}{
		"another name": {func(t *testing.T, a *app, p session.Project) {
			for _, name := range []string{"other", p.Name} {
				if _, err := a.manager.RenameProject(p.ID, name); err != nil {
					t.Fatal(err)
				}
			}
		}, true},
		"the same folder again": {func(t *testing.T, a *app, p session.Project) { change(t, a, p.ID, p.Path) }, true},
		"another folder":        {func(t *testing.T, a *app, p session.Project) { change(t, a, p.ID, t.TempDir()) }, false},
		"another folder and back": {func(t *testing.T, a *app, p session.Project) {
			change(t, a, p.ID, t.TempDir())
			change(t, a, p.ID, p.Path)
		}, false},
		"another folder over MCP": {func(t *testing.T, a *app, p session.Project) {
			if _, err := a.manager.UpdateProject(p.Name, "", t.TempDir()); err != nil {
				t.Fatal(err)
			}
		}, false},
		// The session is then reopened in the new folder.
		"a folder that was moved": {func(t *testing.T, a *app, p session.Project) {
			next := filepath.Join(t.TempDir(), "next")
			if err := os.Rename(p.Path, next); err != nil {
				t.Skip(err) // Windows, while a program runs in it
			}
			change(t, a, p.ID, next)
		}, false},
	} {
		for _, mode := range []access.AgentMode{access.AgentsChosen, access.AgentsAll} {
			t.Run(fmt.Sprintf("%s, %s", name, mode), func(t *testing.T) {
				a := newApp(t)
				p := a.projectAt("work", t.TempDir())
				d, info := a.approved("Laptop")
				allow := func() {
					if mode == access.AgentsAll {
						a.allow(info, mode)
					} else {
						a.allow(info, mode, a.manager.Projects()[0])
					}
				}
				allow()
				d.open("work", "a")
				at := named("work", "a")
				d.draft(at, "old")
				c.do(t, a, p)
				check := func(when string) {
					t.Helper()
					var list api.AgentProjects
					d.must("agent-list", struct{}{}, &list)
					if len(list.Projects) != 1 || len(list.Projects[0].Sessions) != map[bool]int{true: 1}[c.usable] {
						t.Errorf("%s: %+v", when, list)
					}
					for op, args := range map[string]any{
						"agent-draft": api.AgentDraftArgs{AgentArgs: at, Text: "x"}, "agent-submit": at, "agent-read": api.AgentReadArgs{AgentArgs: at},
						"agent-wait": api.AgentWaitArgs{AgentArgs: at, Until: session.ForReady, Seconds: 1}, "agent-stop": at,
					} {
						if c.usable && op != "agent-read" {
							continue
						}
						if err := d.call(op, args, nil); (err == nil) != c.usable || err != nil && *err != *errAgentNotFound {
							t.Errorf("%s: %s: %+v", when, op, err)
						}
					}
				}
				if mode == access.AgentsAll {
					check("before it is allowed again")
				}
				allow()
				check("allowed again")
				if t.Failed() {
					return // the session may be closed
				}

				// The user still has it.
				i := a.manager.List()[0]
				if i.Name != "a" || i.Status != session.Idle || i.Origin == nil || i.Origin.Name != "Laptop" {
					t.Errorf("%+v", i)
				}
				if c.usable {
					return
				}
				if err := a.manager.Input(i.ID, "exit\r", ""); err != nil {
					t.Fatal(err)
				}
				eventually(t, "the session ends", func() bool { return a.manager.List()[0].Status == session.Ended })
				if _, err := a.manager.Open(i.ID); err != nil {
					t.Fatal(err)
				}
				check("reopened")

				// Agents can go on with a new one.
				d.open("work", "b")
				device, _ := a.access.Device(info.ID)
				if ps := agentAccess(a.manager, device).Projects; ps[0].Sessions != 1 {
					t.Errorf("the window counts %d sessions of agents", ps[0].Sessions)
				}
				if err := a.server.SetAgents(info.ID, access.Agents{Mode: access.AgentsOff}, true); err != nil {
					t.Fatal(err)
				}
				if list := a.manager.List(); len(list) != 1 || list[0].Name != "a" {
					t.Errorf("closed with the sessions that agents lost now: %+v", list)
				}
			})
		}
	}
}

// Sessions that agents cannot use anymore still run on this computer.
func TestSessionsInOldFolderCount(t *testing.T) {
	a := newApp(t)
	p := a.project()
	d, info := a.approved("Laptop")
	a.allow(info, access.AgentsAll)
	for n := range maxAgentSessions {
		d.must("agent-start", delegate.Start{Project: "work", Name: fmt.Sprint("a", n)}, nil)
	}
	if _, err := a.manager.ChangeProjectFolder(p.ID, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if err := d.call("agent-start", delegate.Start{Project: "work", Name: "b"}, nil); err == nil || err.Code != api.TooMany {
		t.Errorf("%+v", err)
	}
}

// Nothing of the screen is sent once the project is somewhere else, also to a request that waits.
func TestMovedWhileWaiting(t *testing.T) {
	a := newApp(t)
	path := filepath.Join(t.TempDir(), "untrusted") // so that nothing else ends the wait
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	p := a.projectAt("work", path)
	d, info := a.approved("Laptop")
	a.allow(info, access.AgentsAll)
	d.must("agent-start", delegate.Start{Project: "work", Name: "a"}, nil)
	var v delegate.View
	answer := make(chan *api.Error, 1)
	go func() {
		answer <- d.call("agent-wait", api.AgentWaitArgs{AgentArgs: named("work", "a"), Until: session.ForReady, Seconds: 5}, &v)
	}()
	select {
	case err := <-answer:
		t.Fatalf("ended early: %+v", err)
	case <-time.After(300 * time.Millisecond):
	}
	start := time.Now()
	if _, err := a.manager.ChangeProjectFolder(p.ID, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if err := <-answer; err == nil || *err != *errAgentNotFound || v.Screen != "" {
		t.Errorf("%+v %+v", err, v)
	}
	if took := time.Since(start); took > time.Second {
		t.Error("it took", took)
	}
	if i := a.manager.List()[0]; i.Status != session.Starting {
		t.Errorf("%+v", i)
	}
}

// An agent cannot push older events out of the log by changing its text.
func TestDraftIsLoggedOnce(t *testing.T) {
	a := newApp(t)
	p := a.project()
	d, info := a.approved("Laptop")
	a.allow(info, access.AgentsAll)
	d.open("work", "a")
	at := named("work", "a")
	count := func(line string) (n int) {
		for _, l := range a.log() {
			if l == line {
				n++
			}
		}
		return n
	}
	const secret = "only for the session"
	change := func() {
		for n := range 100 {
			d.must("agent-draft", api.AgentDraftArgs{AgentArgs: at, Text: secret, Replace: n%2 == 1}, nil)
			if d.call("agent-draft", api.AgentDraftArgs{AgentArgs: at, Text: secret + "\u200b"}, nil) == nil {
				t.Fatal("hidden text was accepted")
			}
		}
	}
	answer := func(ok bool) {
		d.must("agent-submit", at, nil)
		i := a.info(info.ID, at)
		if err := a.manager.Answer(i.ID, i.ConfirmID, session.Answer{OK: ok, Shown: true}); err != nil {
			t.Fatal(err)
		}
		d.must("agent-wait", api.AgentWaitArgs{AgentArgs: at, Until: session.ForDone, Seconds: 20}, nil)
	}
	for n, end := range []func(){
		func() { answer(false) },
		func() { answer(true) },
		func() { a.allow(info, access.AgentsOff); a.allow(info, access.AgentsChosen, p) },
		func() {},
	} {
		change()
		for _, result := range []string{"ok", "failed"} {
			if got := count("agent-draft=" + result + " Laptop work/a"); got != n+1 {
				t.Errorf("%d drafts are in the log as %s %d times", n+1, result, got)
			}
		}
		end()
	}

	// What agents may not use is still in the log.
	a.allow(info, access.AgentsOff)
	if d.call("agent-draft", api.AgentDraftArgs{AgentArgs: at, Text: secret}, nil) == nil {
		t.Error("not refused")
	}
	body, err := os.ReadFile(filepath.Join(a.folder, "access.log"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "request agent-draft") || strings.Contains(string(body), secret) {
		t.Errorf("%s", body)
	}
}

func TestAgentsAfterRestart(t *testing.T) {
	dir := t.TempDir()
	folder, store := filepath.Join(dir, "remote"), filepath.Join(dir, "projects.json")
	key := newKey(t)
	a := newAppWith(t, folder, store)
	p := a.project()
	info, err := a.access.Add(key.Public().(ed25519.PublicKey), "Laptop")
	if err != nil {
		t.Fatal(err)
	}
	a.allow(info, access.AgentsChosen, p)
	a.connect(key).open("work", "a")
	stop := func() { a.server.Close(); a.manager.Shutdown() }
	stop()

	a = newAppWith(t, folder, store)
	d := a.connect(key)
	var list api.AgentProjects
	d.must("agent-list", struct{}{}, &list)
	if len(list.Projects) != 1 || len(list.Projects[0].Sessions) != 1 || list.Projects[0].Sessions[0].Status != session.Saved {
		t.Fatalf("%+v", list)
	}
	at := named("work", "a")
	if err := d.call("agent-draft", api.AgentDraftArgs{AgentArgs: at, Text: "x"}, nil); err == nil || !strings.Contains(err.Message, "Only the user can reopen it") {
		t.Errorf("%+v", err)
	}
	if _, err := a.manager.Open(a.info(info.ID, at).ID); err != nil {
		t.Fatal(err)
	}
	d.must("agent-wait", api.AgentWaitArgs{AgentArgs: at, Until: session.ForReady, Seconds: 20}, nil)
	d.draft(at, "x")

	// A session in an old folder is still not for agents, also if the project comes back.
	d.open("work", "moved")
	for _, path := range []string{t.TempDir(), p.Path} {
		if _, err := a.manager.ChangeProjectFolder(p.ID, path); err != nil {
			t.Fatal(err)
		}
	}
	d.open("work", "new")
	stop()
	a = newAppWith(t, folder, store)
	list = api.AgentProjects{}
	a.connect(key).must("agent-list", struct{}{}, &list)
	if len(list.Projects) != 1 || len(list.Projects[0].Sessions) != 1 || list.Projects[0].Sessions[0].Name != "new" || len(a.manager.List()) != 3 {
		t.Fatalf("%+v", list)
	}
	stop()

	// A version without IDs of projects has written the list.
	body, err := os.ReadFile(store)
	if err != nil {
		t.Fatal(err)
	}
	without := regexp.MustCompile(`"id":\s*"[^"]*",?`).ReplaceAll(body, nil)
	if len(without) == len(body) {
		t.Fatal("there are no IDs")
	}
	if err := os.WriteFile(store, without, 0o600); err != nil {
		t.Fatal(err)
	}
	a = newAppWith(t, folder, store)
	if n := len(a.manager.Projects()); n != 1 {
		t.Fatal(n, "projects")
	}
	list = api.AgentProjects{}
	a.connect(key).must("agent-list", struct{}{}, &list)
	if len(list.Projects) != 0 {
		t.Errorf("%+v", list)
	}
}

func TestRevokedWhileWaiting(t *testing.T) {
	a := newApp(t)
	p, spare := a.project(), a.projectAt("spare", t.TempDir())
	d, info := a.approved("Laptop")
	_, tablet := a.approved("Tablet")
	at := named("work", "a")
	a.allow(info, access.AgentsAll)
	d.open("work", "a")
	for name, c := range map[string]struct {
		revoke func()
		code   api.Code
	}{
		"off":           {func() { a.allow(info, access.AgentsOff) }, api.AgentsOff},
		"other project": {func() { a.allow(info, access.AgentsChosen, spare) }, api.NotFound},
	} {
		a.allow(info, access.AgentsChosen, p, spare)
		d.draft(at, "text")
		d.must("agent-submit", at, nil)
		type result struct {
			v   delegate.View
			err *api.Error
		}
		answer := make(chan result, 1)
		go func() {
			var r result
			r.err = d.call("agent-wait", api.AgentWaitArgs{AgentArgs: at, Until: session.ForAnswer, Seconds: 20}, &r.v)
			answer <- r
		}()
		// A change that does not concern the session does not end the wait.
		a.allow(info, access.AgentsAll)
		a.allow(tablet, access.AgentsAll)
		select {
		case r := <-answer:
			t.Fatalf("%s: ended early: %+v", name, r)
		case <-time.After(300 * time.Millisecond):
		}
		start := time.Now()
		c.revoke()
		r := <-answer
		if took := time.Since(start); took > time.Second {
			t.Error(name, "took", took)
		}
		if r.err == nil || r.err.Code != c.code || r.v.Screen != "" {
			t.Errorf("%s: %+v", name, r)
		}
		if i := a.info(info.ID, at); i.Status != session.Idle || i.Question != nil {
			t.Errorf("%s: %+v", name, i)
		}
	}
}

// Also a wait that nothing else would end, because the session does not change.
func TestRevokedWhileStarting(t *testing.T) {
	a := newApp(t)
	path := filepath.Join(t.TempDir(), "untrusted")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	a.projectAt("work", path)
	d, info := a.approved("Laptop")
	a.allow(info, access.AgentsAll)
	at := named("work", "a")
	d.must("agent-start", delegate.Start{Project: "work", Name: "a"}, nil)
	answer := make(chan *api.Error, 1)
	go func() {
		answer <- d.call("agent-wait", api.AgentWaitArgs{AgentArgs: at, Until: session.ForReady, Seconds: 20}, nil)
	}()
	select {
	case err := <-answer:
		t.Fatalf("ended early: %+v", err)
	case <-time.After(300 * time.Millisecond):
	}
	start := time.Now()
	a.allow(info, access.AgentsOff)
	if err := <-answer; err == nil || err.Code != api.AgentsOff {
		t.Errorf("%+v", err)
	}
	if took := time.Since(start); took > time.Second {
		t.Error("it took", took)
	}
	if i := a.info(info.ID, at); i.Status != session.Starting {
		t.Errorf("%+v", i)
	}
}

// After any way to lose access, neither the draft nor the question is left, and the next text comes
// alone.
func TestRevokedTextIsGone(t *testing.T) {
	for name, lose := range map[string]func(a *app, d access.Device) error{
		"agents off": func(a *app, d access.Device) error {
			return a.server.SetAgents(d.ID, access.Agents{Mode: access.AgentsOff}, false)
		},
		"removed":     func(a *app, d access.Device) error { return a.server.Remove(d.ID) },
		"another key": func(a *app, _ access.Device) error { return a.server.ReplaceKey() },
		"remote off":  func(a *app, _ access.Device) error { a.server.Close(); return nil },
	} {
		for _, asked := range []bool{false, true} {
			t.Run(name, func(t *testing.T) {
				a := newApp(t)
				a.project()
				d, info := a.approved("Laptop")
				a.allow(info, access.AgentsAll)
				d.open("work", "a")
				at := named("work", "a")
				d.draft(at, "old")
				question := ""
				if asked {
					d.must("agent-submit", at, nil)
					question = a.info(info.ID, at).ConfirmID
				}
				if err := lose(a, info); err != nil {
					t.Fatal(err)
				}
				s, err := a.manager.DelegatedAt(info.ID, "work/a")
				if err != nil {
					t.Fatal(err)
				}
				if i := s.Info(); s.Draft() != "" || i.Question != nil || i.Status != session.Idle {
					t.Fatalf("%q %+v", s.Draft(), i)
				}
				if asked && a.manager.Answer(s.Info().ID, question, session.Answer{OK: true, Shown: true}) == nil {
					t.Error("the old question was answered")
				}

				if name == "agents off" { // and on again
					a.allow(info, access.AgentsAll)
					d.draft(at, "new")
					d.must("agent-submit", at, nil)
				} else {
					if _, err := s.Write("new", false); err != nil {
						t.Fatal(err)
					}
					if _, err := s.Ask(); err != nil {
						t.Fatal(err)
					}
				}
				i := s.Info()
				if err := a.manager.Answer(i.ID, i.ConfirmID, session.Answer{OK: true, Shown: true}); err != nil {
					t.Fatal(err)
				}
				if i := s.Wait(t.Context(), session.ForDone, 20*time.Second); i.LastMessage != "echo: new" {
					t.Errorf("the CLI got %q", i.LastMessage)
				}
			})
		}
	}
}

// Several texts of an agent arrive as the user was shown them.
func TestAgentTextWithLines(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the console of Windows does not pass on pasted lines to the fake CLI")
	}
	a := newApp(t)
	path := filepath.Join(t.TempDir(), fakecli.Pastes)
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	a.projectAt("work", path)
	d, info := a.approved("Laptop")
	a.allow(info, access.AgentsAll)
	d.open("work", "a")
	at := named("work", "a")
	d.draft(at, "one\ntwo")
	if all := d.draft(at, "three"); all.Text != "one\ntwo\nthree" {
		t.Errorf("%+v", all)
	}
	d.must("agent-submit", at, nil)
	i := a.info(info.ID, at)
	d.must("confirm", api.ConfirmArgs{Terminal: i.ID, ConfirmID: i.ConfirmID, OK: true, Shown: true}, nil)
	var v delegate.View
	d.must("agent-wait", api.AgentWaitArgs{AgentArgs: at, Until: session.ForDone, Seconds: 20}, &v)
	if v.LastMessage != "echo: "+i.Question.Text || i.Question.Text != "one\ntwo\nthree" {
		t.Errorf("shown %q, got %q", i.Question.Text, v.LastMessage)
	}
}

// No question is left if the access is taken away at the same time as an agent asks.
func TestRevokeWhileAsking(t *testing.T) {
	a := newApp(t)
	a.project()
	d, info := a.approved("Laptop")
	a.allow(info, access.AgentsAll)
	d.open("work", "a")
	at := named("work", "a")
	s, err := a.manager.DelegatedAt(info.ID, "work/a")
	if err != nil {
		t.Fatal(err)
	}
	asked := 0
	for n := range 100 {
		a.allow(info, access.AgentsAll)
		d.draft(at, "text")
		var both sync.WaitGroup
		both.Go(func() {
			if d.call("agent-submit", at, nil) == nil {
				asked++
			}
			_ = d.call("agent-draft", api.AgentDraftArgs{AgentArgs: at, Text: "more"}, nil)
		})
		both.Go(func() {
			time.Sleep(time.Duration(n%10) * 100 * time.Microsecond)
			_ = a.server.SetAgents(info.ID, access.Agents{Mode: access.AgentsOff}, false)
		})
		both.Wait()
		if i := s.Info(); i.Status != session.Idle || i.Question != nil || s.Draft() != "" {
			t.Fatalf("round %d: %q %+v", n, s.Draft(), i)
		}
	}
	t.Logf("the agent was first %d times", asked)
}

// What an agent may use is checked while the owner cannot change it, so that nothing is done afterwards.
func TestAgentIsCheckedWithTheLock(t *testing.T) {
	a := newApp(t)
	p := a.project()
	d, info := a.approved("Laptop")
	a.allow(info, access.AgentsAll)
	d.open("work", "a")
	at := named("work", "a")
	d.draft(at, "text")
	answers := make(chan *api.Error, 4)
	a.server.agents.Lock() // as while the owner changes it
	for op, args := range map[string]any{
		"agent-start": delegate.Start{Project: p.Name, Name: "b"}, "agent-draft": api.AgentDraftArgs{AgentArgs: at, Text: "x"}, "agent-submit": at,
		"agent-stop": at,
	} {
		go func() { answers <- d.call(op, args, nil) }()
	}
	select {
	case err := <-answers:
		t.Errorf("did not wait: %+v", err)
		answers <- err
	case <-time.After(300 * time.Millisecond):
	}
	err := a.access.SetAgents(info.ID, access.Agents{Mode: access.AgentsOff})
	a.server.agents.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	for range 4 {
		if err := <-answers; err == nil || err.Code != api.AgentsOff {
			t.Errorf("%+v", err)
		}
	}
	if list := a.manager.Delegated(info.ID); len(list) != 1 || list[0].Status != session.Idle {
		t.Errorf("%+v", list)
	}
}

// Agents that wait do not keep the user of the device from anything.
func TestManyAgentsWait(t *testing.T) {
	a := newApp(t)
	a.useFakeShell()
	p := a.project()
	shell := a.terminal(p, session.Shell)
	d, info := a.approved("Laptop")
	a.allow(info, access.AgentsAll)
	d.open("work", "a")
	d.must("watch", api.WatchArgs{Watch: 1, Terminal: shell.ID}, nil)
	eventually(t, "the shell is ready", func() bool { return d.shows(1, fakecli.Prompt) })
	at := named("work", "a")
	d.draft(at, "text")
	d.must("agent-submit", at, nil)

	const count = 20
	answers := make(chan *api.Error, count)
	for range count {
		go func() {
			answers <- d.call("agent-wait", api.AgentWaitArgs{AgentArgs: at, Until: session.ForAnswer, Seconds: 20}, nil)
		}()
	}
	for range count - maxAgentRunning {
		if err := <-answers; err == nil || err.Code != api.Busy {
			t.Errorf("%+v", err)
		}
	}
	start := time.Now()
	d.must(api.Ping, nil, nil)
	d.must("input", api.InputArgs{Watch: 1, Data: "echo do''ne\r"}, nil)
	d.must("defaults", struct{}{}, nil)
	if took := time.Since(start); took > time.Second {
		t.Error("the user waited", took)
	}
	eventually(t, "the shell answers", func() bool { return d.shows(1, "done") })
	i := a.info(info.ID, at)
	d.must("confirm", api.ConfirmArgs{Terminal: i.ID, ConfirmID: i.ConfirmID}, nil)
	for range maxAgentRunning {
		if err := <-answers; err != nil {
			t.Errorf("%+v", err)
		}
	}
	d.must("agent-list", struct{}{}, nil)
}

func TestTooManyAgentSessions(t *testing.T) {
	a := newApp(t)
	p := a.project()
	d, info := a.approved("Laptop")
	other, tablet := a.approved("Tablet")
	a.allow(info, access.AgentsAll)
	a.allow(tablet, access.AgentsAll)
	a.terminal(p, session.Claude) // of the user, so it does not count
	// Several rounds, because two that start at the same time do not always get in each other's way.
	for round := range 8 {
		var starting sync.WaitGroup
		results := make(chan *api.Error, 7)
		for n := range cap(results) {
			name := fmt.Sprintf("a%d-%d", round, n)
			starting.Go(func() { results <- d.call("agent-start", delegate.Start{Project: "work", Name: name}, nil) })
		}
		starting.Wait()
		close(results)
		for err := range results {
			if err != nil && err.Code != api.TooMany {
				t.Errorf("%+v", err)
			}
		}
		list := a.manager.Delegated(info.ID)
		if len(list) != maxAgentSessions {
			t.Fatal(len(list), "sessions")
		}
		if round < 7 {
			for _, i := range list {
				d.must("agent-stop", named("work", i.Name), nil)
			}
		}
	}
	other.must("agent-start", delegate.Start{Project: "work", Name: "tablet"}, nil)
	d.must("agent-stop", named("work", a.manager.Delegated(info.ID)[0].Name), nil)
	d.must("agent-start", delegate.Start{Project: "work", Name: "next"}, nil)
}

func TestCloseSessionsWithoutAccess(t *testing.T) {
	a := newApp(t)
	kept, lost := a.projectAt("kept", t.TempDir()), a.projectAt("lost", t.TempDir())
	d, info := a.approved("Laptop")
	other, tablet := a.approved("Tablet")
	a.allow(info, access.AgentsAll)
	a.allow(tablet, access.AgentsAll)
	d.open("kept", "a")
	d.open("lost", "a")
	other.open("lost", "tablet")
	a.terminal(lost, session.Claude)
	names := func() (out []string) {
		for _, i := range a.manager.List() {
			out = append(out, i.Project+"/"+i.Name)
		}
		slices.Sort(out)
		return out
	}
	chosen := access.Agents{Mode: access.AgentsChosen, Projects: []access.AgentProject{{ID: kept.ID, Path: kept.Path}}}
	for _, c := range []struct {
		close bool
		want  []string
	}{
		{false, []string{"kept/a", "lost/a", "lost/claude", "lost/tablet"}},
		{true, []string{"kept/a", "lost/claude", "lost/tablet"}},
	} {
		if err := a.server.SetAgents(info.ID, chosen, c.close); err != nil {
			t.Fatal(err)
		}
		if got := names(); !slices.Equal(got, c.want) {
			t.Errorf("close=%v: %q", c.close, got)
		}
	}
}

func TestAgentArguments(t *testing.T) {
	a := newApp(t)
	gone := filepath.Join(t.TempDir(), "gone")
	if err := os.Mkdir(gone, 0o700); err != nil {
		t.Fatal(err)
	}
	a.project()
	a.projectAt("gone", gone)
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	d, info := a.approved("Laptop")
	a.allow(info, access.AgentsAll)
	d.open("work", "a")
	at := named("work", "a")
	for name, c := range map[string]struct {
		op   string
		args any
	}{
		"no name":       {"agent-start", delegate.Start{Project: "work"}},
		"a bad name":    {"agent-start", delegate.Start{Project: "work", Name: "../x"}},
		"a shell":       {"agent-start", delegate.Start{Project: "work", Name: "b", Kind: session.Shell}},
		"auto":          {"agent-start", delegate.Start{Project: "work", Name: "b", PermissionMode: session.AutoMode}},
		"default":       {"agent-start", delegate.Start{Project: "work", Name: "b", PermissionMode: session.DefaultMode}},
		"a folder":      {"agent-start", map[string]any{"project": "work", "name": "b", "cwd": "/"}},
		"no folder":     {"agent-start", delegate.Start{Project: "gone", Name: "b"}},
		"no state":      {"agent-wait", api.AgentWaitArgs{AgentArgs: at, Seconds: 1}},
		"no time":       {"agent-wait", api.AgentWaitArgs{AgentArgs: at, Until: session.ForDone}},
		"a long time":   {"agent-wait", api.AgentWaitArgs{AgentArgs: at, Until: session.ForDone, Seconds: 21}},
		"a long screen": {"agent-read", api.AgentReadArgs{AgentArgs: at, History: 201}},
		"less than one": {"agent-read", api.AgentReadArgs{AgentArgs: at, History: -1}},
		"a command":     {"agent-draft", api.AgentDraftArgs{AgentArgs: at, Text: "!ls"}},
	} {
		if err := d.call(c.op, c.args, nil); err == nil || err.Code != api.Failed || strings.Contains(err.Message, gone) {
			t.Errorf("%s: %+v", name, err)
		}
	}
	if n := len(a.manager.List()); n != 1 {
		t.Error(n, "sessions")
	}
}

// The owner can also decide while remote access is off.
func TestSwitchForAgents(t *testing.T) {
	a := newApp(t)
	p := a.project()
	_, info := a.approved("Laptop")
	w := NewSwitch(SwitchConfig{Vault: hostkeys.Vault(a.folder), Files: localfiles.System{}, Addrs: local.Addrs, Manager: a.manager, OnChange: func() {}})
	if err := w.SetAgents(info.ID, access.Agents{Mode: access.AgentsChosen, Projects: []access.AgentProject{{ID: p.ID, Path: p.Path}}}, false); err != nil {
		t.Fatal(err)
	}
	state, err := w.State()
	if err != nil || len(state.Devices) != 1 {
		t.Fatal(state, err)
	}
	got := state.Devices[0].Agents
	if got.Mode != access.AgentsChosen || len(got.Projects) != 1 || !got.Projects[0].Allowed || got.Projects[0].Path != p.Path {
		t.Errorf("%+v", got)
	}
	if got.SkipConfirm {
		t.Error("the owner is not asked, although they did not choose that")
	}
	if err := w.SetAgents(info.ID, access.Agents{Mode: access.AgentsAll, SkipConfirm: true}, false); err != nil {
		t.Fatal(err)
	}
	if state, err := w.State(); err != nil || !state.Devices[0].Agents.SkipConfirm {
		t.Errorf("%+v %v", state, err)
	}
	(*Switch)(nil).Answered(session.Info{}, true)
	w.Answered(session.Info{}, true)
}

func TestPathsInErrors(t *testing.T) {
	for text, want := range map[string]bool{
		"Cannot run /home/me/bin/claude: no such file": true, `Cannot run C:\tools\claude.exe: not found`: true, "Cannot run C:/tools/claude.exe: not found": true,
		`Terminal "api" already exists.`: false,
	} {
		if got := hasPath(errors.New(text)); got != want {
			t.Errorf("%s: %v", text, got)
		}
	}
}

// unasked lets agents on a device use all projects, and send with or without asking the owner.
func (a *app) unasked(d access.Device, skip bool) {
	a.t.Helper()
	if err := a.server.SetAgents(d.ID, access.Agents{Mode: access.AgentsAll, SkipConfirm: skip}, false); err != nil {
		a.t.Fatal(err)
	}
}

func TestSendWithoutConfirmation(t *testing.T) {
	a := newApp(t)
	a.useFakeShell()
	a.project()
	d, info := a.approved("Laptop")
	other, tablet := a.approved("Tablet")
	a.allow(tablet, access.AgentsAll)
	at := named("work", "a")
	submit := func(d *device, at api.AgentArgs, text string, asks bool) {
		t.Helper()
		d.draft(at, text)
		var s delegate.Session
		d.must("agent-submit", at, &s)
		if (s.Status == session.Confirm) != asks { // the CLI may already have reacted to a text that was sent
			t.Fatalf("%s: %+v", text, s)
		}
	}
	answer := func(text string) {
		t.Helper()
		var v delegate.View
		d.must("agent-wait", api.AgentWaitArgs{AgentArgs: at, Until: session.ForDone, Seconds: 20}, &v)
		if v.LastMessage != "echo: "+text || v.Status != session.Idle {
			t.Fatalf("%s: %+v", text, v)
		}
	}
	confirm := func(args session.Answer) {
		t.Helper()
		i := a.info(info.ID, at)
		if err := a.manager.Answer(i.ID, i.ConfirmID, args); err != nil {
			t.Fatal(err)
		}
	}
	yes := session.Answer{OK: true, Shown: true}

	// It is off at first, also if agents on this computer send without asking.
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	a.manager.Configure(session.Options{Claude: exe, SkipConfirm: true})
	a.allow(info, access.AgentsAll)
	d.open("work", "a")
	submit(d, at, "asked-1", true)

	// A text that waits for the user still does after it is turned on.
	a.unasked(info, true)
	time.Sleep(500 * time.Millisecond)
	if i := a.info(info.ID, at); i.Status != session.Confirm || i.Question == nil {
		t.Fatalf("%+v", i)
	}
	if d.call("agent-submit", at, nil) == nil {
		t.Error("sent although the user was asked")
	}
	confirm(yes)
	answer("asked-1")

	submit(d, at, "unasked-1", false)
	answer("unasked-1")

	// It is only for the device that it was chosen for.
	other.open("work", "b")
	submit(other, named("work", "b"), "asked-2", true)

	// Something else may be in the input.
	if err := a.manager.Input(a.info(info.ID, at).ID, "x\x7f", ""); err != nil {
		t.Fatal(err)
	}
	submit(d, at, "asked-3", true)
	if i := a.info(info.ID, at); !i.Question.Leftover {
		t.Errorf("%+v", i)
	}
	confirm(session.Answer{})

	// Dialogs are still only for the user.
	if err := a.manager.Input(a.info(info.ID, at).ID, "\r", ""); err != nil { // so that the input is empty again
		t.Fatal(err)
	}
	eventually(t, "the CLI takes it", func() bool {
		i := a.info(info.ID, at)
		return i.Status == session.Idle && strings.HasPrefix(i.LastMessage, "echo:") && i.LastMessage != "echo: unasked-1"
	})
	submit(d, at, "need permission", false)
	var v delegate.View
	d.must("agent-wait", api.AgentWaitArgs{AgentArgs: at, Until: session.ForDone, Seconds: 20}, &v)
	if v.Status != session.Permission || d.call("agent-submit", at, nil) == nil {
		t.Errorf("%+v", v)
	}
	if err := a.manager.Input(a.info(info.ID, at).ID, "y\r", ""); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the CLI goes on", func() bool { return a.info(info.ID, at).Status == session.Idle })

	// Turned off, it asks right away again, also about a text from before.
	d.draft(at, "asked-4")
	a.unasked(info, false)
	d.must("agent-submit", at, nil)
	if i := a.info(info.ID, at); i.Status != session.Confirm {
		t.Fatalf("%+v", i)
	}
	confirm(yes)
	answer("asked-4")

	// So it does after agents were off for a while.
	a.unasked(info, true)
	a.allow(info, access.AgentsOff)
	a.allow(info, access.AgentsAll)
	submit(d, at, "asked-5", true)

	log := a.log()
	count := func(line string) (n int) {
		for _, l := range log {
			if l == line {
				n++
			}
		}
		return n
	}
	for line, want := range map[string]int{
		"agent-submit=without confirmation Laptop work/a": 2, "agent-submit=ok Laptop work/a": 4, "agent-confirm=ok Laptop work/a": 2,
		"agents-allowed=all, without confirmation Laptop": 2, "agents-allowed=all, without confirmation Tablet": 0,
	} {
		if got := count(line); got != want {
			t.Errorf("%q is in the log %d times, not %d:\n%s", line, got, want, strings.Join(log, "\n"))
		}
	}
	body, err := os.ReadFile(filepath.Join(a.folder, "access.log"))
	if err != nil || strings.Contains(string(body), "asked-") || strings.Contains(string(body), "need permission") {
		t.Error("the log has a prompt", err)
	}
}

// Once the owner has turned it off, or has taken the access away, nothing is typed anymore.
func TestTakingBackWaitsForSending(t *testing.T) {
	for name, back := range map[string]func(a *app, d access.Device){
		"asks again": func(a *app, d access.Device) { a.unasked(d, false) },
		"agents off": func(a *app, d access.Device) { a.allow(d, access.AgentsOff) },
	} {
		t.Run(name, func(t *testing.T) {
			a := newApp(t)
			a.project()
			d, info := a.approved("Laptop")
			a.unasked(info, true)
			d.open("work", "a")
			at := named("work", "a")
			d.draft(at, "text")
			sent := make(chan *api.Error, 1)
			go func() { sent <- d.call("agent-submit", at, nil) }()
			eventually(t, "the text is being typed", func() bool { return a.info(info.ID, at).Status == session.Working })
			back(a, info)
			log := a.log()
			if n := len(log); !strings.HasPrefix(log[n-1], "agents-allowed=") || log[n-2] != "agent-submit=without confirmation Laptop work/a" {
				t.Errorf("%q", log)
			}
			if err := <-sent; err != nil {
				t.Errorf("%+v", err)
			}
			if d.draftFails(at, "more") != (name == "agents off") {
				t.Error("wrong access afterwards")
			}
		})
	}
}

// draftFails waits until the session is idle, if agents may see that, and reports whether a text is refused.
func (d *device) draftFails(at api.AgentArgs, text string) bool {
	d.t.Helper()
	_ = d.call("agent-wait", api.AgentWaitArgs{AgentArgs: at, Until: session.ForDone, Seconds: 20}, nil)
	return d.call("agent-draft", api.AgentDraftArgs{AgentArgs: at, Text: text}, nil) != nil
}

// Neither the device nor an agent on it can choose that the owner is not asked.
func TestOnlyTheOwnerTurnsConfirmingOff(t *testing.T) {
	a := newApp(t)
	a.project()
	d, info := a.approved("Laptop")
	a.allow(info, access.AgentsAll)
	d.open("work", "a")
	at := named("work", "a")
	d.draft(at, "text")
	for op, args := range map[string]any{
		"agent-submit": map[string]any{"project": "work", "terminal": "a", "skipConfirm": true},
		"agent-draft":  map[string]any{"project": "work", "terminal": "a", "text": "x", "replace": true, "skipConfirm": true},
		"agent-start":  map[string]any{"project": "work", "name": "b", "skipConfirm": true},
	} {
		if d.call(op, args, nil) == nil {
			t.Errorf("%s was accepted", op)
		}
	}
	for _, op := range []string{"set-agents", "agents", "agent-allow", "agent-set", "agent-confirm", "settings", "save"} {
		if err := d.call(op, map[string]any{"id": info.ID, "mode": "all", "skipConfirm": true}, nil); err == nil || err.Code != api.NoRight {
			t.Errorf("%s: %+v", op, err)
		}
	}
	if a.access.SkipsConfirm(info.ID) {
		t.Error("it is on")
	}
	var s delegate.Session
	if d.must("agent-submit", at, &s); s.Status != session.Confirm {
		t.Errorf("%+v", s)
	}
}
