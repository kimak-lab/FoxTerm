package host

import (
	"crypto/ed25519"
	"os"
	"path/filepath"
	"testing"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/infra/agentcli"
	localfiles "foxterm/internal/infra/files"
	"foxterm/internal/infra/hostkeys"
	"foxterm/internal/infra/local"
	"foxterm/internal/usecase/devices"
	"foxterm/internal/usecase/sessions"
)

func TestSwitch(t *testing.T) {
	a := &app{t: t}
	var err error
	if a.manager, err = sessions.NewManager(sessions.Config{Ports: local.Ports(agentcli.Config{})}); err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("", "aci")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	a.socket, a.folder = filepath.Join(dir, "remote.sock"), filepath.Join(dir, "remote")
	w := NewSwitch(SwitchConfig{Vault: hostkeys.Vault(a.folder), Files: localfiles.System{}, Addrs: local.Addrs, Listen: listenFor(a.socket), Manager: a.manager, App: "host", OnChange: func() {},
		Defaults: func() api.Defaults { return api.Defaults{} }})
	t.Cleanup(func() { _ = w.Set(false, 1) })

	// It is off at first. Looking at it, and trying to use it, leaves nothing behind.
	state, err := w.State()
	if err != nil || state.On || state.Devices == nil || state.Connections == nil || state.Enrolment != nil {
		t.Errorf("%+v %v", state, err)
	}
	if list, err := w.Log(10); err != nil || len(list) != 0 {
		t.Error(list, err)
	}
	w.Changed()
	w.CancelAddDevice()
	if w.AddDevice() == nil || w.Approve("", "x") == nil || w.Refuse("") == nil || w.RemoveDevice("x") == nil || w.ReplaceKey() == nil {
		t.Error("something works while remote access is off")
	}
	if err := w.Set(false, 1); err != nil {
		t.Error(err)
	}
	if list, err := os.ReadDir(dir); err != nil || len(list) != 0 {
		t.Fatal("something was created", list, err)
	}

	if err := w.Set(true, 1); err != nil {
		t.Fatal(err)
	}
	if err := w.Set(true, 1); err != nil {
		t.Fatal(err)
	}
	a.access = w.store
	key := newKey(t)
	d := a.connect(key)
	if err := w.AddDevice(); err != nil {
		t.Fatal(err)
	}
	answer := make(chan *api.Error, 1)
	go func() { answer <- d.call(api.Enroll, api.EnrollArgs{Name: "Laptop"}, nil) }()
	var r *EnrolRequest
	eventually(t, "the device asks", func() bool {
		state, _ := w.State()
		if state.Enrolment != nil {
			r = state.Enrolment.Request
		}
		return r != nil
	})
	if err := w.Approve(r.ID, "Laptop"); err != nil {
		t.Fatal(err)
	}
	if err := <-answer; err != nil {
		t.Fatal(err)
	}
	state, err = w.State()
	if err != nil || !state.On || len(state.Devices) != 1 || len(state.Connections) != 1 {
		t.Errorf("%+v %v", state, err)
	}

	// Turning it off ends the connection, and leaves no socket.
	if err := w.Set(false, 1); err != nil {
		t.Fatal(err)
	}
	if !d.hasEnded(time.Second) {
		t.Error("still connected after a second")
	}
	if _, err := os.Stat(a.socket); !os.IsNotExist(err) {
		t.Error("the socket is still there", err)
	}

	// The device can be removed before it is turned on again.
	state, _ = w.State()
	if state.On || len(state.Devices) != 1 {
		t.Errorf("%+v", state)
	}
	if err := w.RemoveDevice(state.Devices[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := w.Set(true, 1); err != nil {
		t.Fatal(err)
	}
	if err := a.connect(key).call("projects", struct{}{}, nil); err == nil || err.Code != api.UnknownDevice {
		t.Errorf("%+v", err)
	}
	old := w.store.Key().Public().(ed25519.PublicKey)
	if err := w.ReplaceKey(); err != nil || old.Equal(w.store.Key().Public()) {
		t.Error("the key was not replaced", err)
	}
	log, err := w.Log(100)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range log {
		names = append(names, e.Event+"="+e.Result)
	}
	for _, want := range []string{"remote-access=on", "remote-access=off", "approve-device=ok", "remove-device=ok", "replace-key=ok"} {
		found := false
		for _, n := range names {
			found = found || n == want
		}
		if !found {
			t.Errorf("%s is not in the log: %q", want, names)
		}
	}
}

// A list that cannot be read must not turn into an empty one that is saved.
func TestSwitchWithBrokenList(t *testing.T) {
	folder := t.TempDir()
	if _, err := devices.Open(hostkeys.Vault(folder)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "devices.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(folder, "s")
	w := NewSwitch(SwitchConfig{Vault: hostkeys.Vault(folder), Files: localfiles.System{}, Addrs: local.Addrs, Listen: listenFor(socket), OnChange: func() {}})
	if w.Set(true, 1) == nil {
		t.Error("turned on")
	}
	if _, err := w.State(); err == nil {
		t.Error("no error")
	}
	if w.problem == "" {
		t.Error("nothing says why it is off")
	}
	if err := w.Set(false, 1); err != nil || w.problem != "" {
		t.Error(w.problem, err)
	}
	if _, err := os.Stat(socket); !os.IsNotExist(err) {
		t.Error("there is a socket", err)
	}
}
