package mcpserver

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"foxterm/internal/domain/session"
	"foxterm/internal/fakecli"
	"foxterm/internal/usecase/sessions"
)

var laptop = session.Origin{Device: "laptop-id", Name: "laptop"}

// delegated opens a session in its own project on behalf of an agent on the laptop.
func (h *harness) delegated(project string, o session.StartOptions) *sessions.Delegated {
	h.t.Helper()
	p, err := h.manager.CreateProject(project, folder(h.t, project))
	if err != nil {
		h.t.Fatal(err)
	}
	o.ProjectID, o.Name = p.ID, "a"
	if _, err := h.manager.StartDelegated(laptop, o); err != nil {
		h.t.Fatal(err)
	}
	d, err := h.manager.DelegatedAt(laptop.Device, project+"/a")
	if err != nil {
		h.t.Fatal(err)
	}
	if i := d.Wait(h.t.Context(), session.ForReady, 10*time.Second); i.Status != session.Idle {
		h.t.Fatalf("%+v", i)
	}
	return d
}

// options are the ones of openHarness, to change some of them.
func (h *harness) options() session.Options {
	h.t.Helper()
	exe, err := os.Executable()
	if err != nil {
		h.t.Fatal(err)
	}
	return session.Options{Claude: exe, Codex: exe}
}

func TestDelegatedSessions(t *testing.T) {
	t.Parallel()
	store := filepath.Join(t.TempDir(), "projects.json")
	h := openHarness(t, store)
	d := h.delegated("shop", session.StartOptions{})
	p := h.manager.Projects()[0]
	for _, o := range []session.StartOptions{{Name: "mine"}, {Name: "sh", Kind: session.Shell}} {
		o.ProjectID = p.ID
		if _, err := h.manager.Start(o); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.manager.StartDelegated(session.Origin{Device: "tablet-id", Name: "tablet"}, session.StartOptions{ProjectID: p.ID, Name: "other"}); err != nil {
		t.Fatal(err)
	}

	list := h.manager.Delegated(laptop.Device)
	if len(list) != 1 || list[0].Name != "a" || *list[0].Origin != laptop {
		t.Fatalf("%+v", list)
	}
	_, missing := h.manager.DelegatedAt(laptop.Device, "shop/none")
	for _, name := range []string{"mine", "sh", "other"} {
		_, err := h.manager.DelegatedAt(laptop.Device, "shop/"+name)
		if err == nil || err.Error() != strings.Replace(missing.Error(), "none", name, 1) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, o := range []session.StartOptions{{Kind: session.Shell}, {PermissionMode: "auto"}, {PermissionMode: "default"}} {
		o.ProjectID = p.ID
		if _, err := h.manager.StartDelegated(laptop, o); err == nil {
			t.Errorf("%+v was accepted", o)
		}
	}

	// Another name does not make it another session.
	h.want(`shop/b`, "rename", args{"name": "shop/a", "new_name": "b"})
	if i := d.Info(); i.Name != "b" {
		t.Errorf("%+v", i)
	}

	// Where a session comes from is still known after a restart, and once it is reopened.
	h.manager.Shutdown()
	h = openHarness(t, store)
	list = h.manager.Delegated(laptop.Device)
	if len(list) != 1 || list[0].Status != session.Saved || *list[0].Origin != laptop {
		t.Fatalf("%+v", list)
	}
	if i, err := h.manager.Open(list[0].ID); err != nil || i.Origin == nil || *i.Origin != laptop {
		t.Fatalf("%+v %v", i, err)
	}
	d, err := h.manager.DelegatedAt(laptop.Device, "shop/b")
	if err != nil {
		t.Fatal(err)
	}
	d.Stop()
	if list = h.manager.Delegated(laptop.Device); len(list) != 0 {
		t.Errorf("%+v", list)
	}
}

// The user can choose modes for agents on this computer that no agent may choose. They do not apply
// to agents on another one.
func TestDelegatedMode(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	for preset, want := range map[string]string{"auto": "manual", "default": "manual", "plan": "plan", "acceptEdits": "acceptEdits"} {
		o := h.options()
		o.Presets = map[session.Kind]session.Preset{session.Claude: {Model: "sonnet", PermissionMode: preset}}
		h.manager.Configure(o)
		project := "with-" + strings.ToLower(preset)
		h.delegated(project, session.StartOptions{})
		h.shows(project+"/a", "mode="+want+" using=sonnet")
	}
	o := h.options()
	o.Presets = map[session.Kind]session.Preset{session.Claude: {PermissionMode: "auto"}}
	h.manager.Configure(o)
	h.delegated("asked", session.StartOptions{PermissionMode: "plan"})
	h.shows("asked/a", "mode=plan")
}

// What a CLI gets is what the user was shown, for real terminals.
func TestDraftArrives(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("the console of Windows does not pass on pasted lines to the fake CLI")
	}
	for _, kind := range []session.Kind{session.Claude, session.Codex} {
		t.Run(string(kind), func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			d := h.delegated("shop-"+fakecli.Pastes, session.StartOptions{Kind: kind})
			answer := func(a session.Answer) {
				t.Helper()
				i, err := d.Ask()
				if err != nil {
					t.Fatal(err)
				}
				if err := h.manager.Answer(i.ID, i.ConfirmID, a); err != nil {
					t.Fatal(err)
				}
			}
			write := func(text string) {
				t.Helper()
				if _, err := d.Write(text, false); err != nil {
					t.Fatal(err)
				}
			}
			arrives := func(want string) {
				t.Helper()
				answer(session.Answer{OK: true, Shown: true})
				if i := d.Wait(t.Context(), session.ForDone, 10*time.Second); i.LastMessage != "echo: "+want {
					t.Fatalf("got %.200q, want %.200q", i.LastMessage, want)
				}
			}
			write("one\ntwo")
			write("three")
			arrives("one\ntwo\nthree")
			write("declined")
			answer(session.Answer{})
			write("withdrawn")
			h.manager.Withdraw(func(session.Info) bool { return true })
			write("new")
			arrives("new")
			// A terminal takes lines of up to 4,096 bytes.
			line := strings.Repeat("x", 1999)
			long := strings.Repeat(line+"\n", 9) + line
			write(long)
			arrives(long)
		})
	}
}

// Whoever already holds a session loses it at the same moment as the project gets another folder, and
// none is opened in the old one.
func TestDelegatedInOldFolder(t *testing.T) {
	t.Parallel()
	h := openHarness(t, "")
	d, m := h.delegated("shop", session.StartOptions{}), h.manager
	p := m.Projects()[0]
	if _, err := m.ChangeProjectFolder(p.ID, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	_, missing := m.DelegatedAt(laptop.Device, "shop/none")
	if _, err := m.DelegatedAt(laptop.Device, "shop/a"); err == nil || err.Error() != strings.Replace(missing.Error(), "none", "a", 1) {
		t.Error("found it:", err)
	}
	if _, err := d.Write("text", false); err == nil || d.Draft() != "" {
		t.Error("wrote a draft:", err)
	}
	if _, err := d.Ask(); !errors.Is(err, session.ErrMoved) {
		t.Error("asked:", err)
	}
	if err := d.HangUp(); !errors.Is(err, session.ErrMoved) {
		t.Error("closed it:", err)
	}
	if _, err := m.StartDelegated(laptop, session.StartOptions{ProjectID: p.ID, Cwd: p.Path, Name: "b"}); !errors.Is(err, session.ErrMoved) {
		t.Error("opened one in the old folder:", err)
	}
	if list := m.List(); len(list) != 1 || list[0].Status != session.Idle {
		t.Errorf("%+v", list)
	}
}
