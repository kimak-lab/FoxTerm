package mcpserver

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"foxterm/internal/session"
)

var laptop = session.Origin{Device: "laptop-id", Name: "laptop"}

// delegated opens a session in its own project on behalf of an agent on the laptop.
func (h *harness) delegated(project string, o session.StartOptions) *session.Delegated {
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
