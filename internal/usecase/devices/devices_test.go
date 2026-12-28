package devices

import (
	"bufio"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"foxterm/internal/domain/access"
	"foxterm/internal/infra/hostkeys"
)

const (
	devicesFile = "devices.json"
	hostKeyFile = "host.key"
	screenFile  = "screen.json"
)

// This test binary also acts as an app that is killed right after it removed a device.
func TestMain(m *testing.M) {
	if folder := os.Getenv("TEST_REMOVE_IN"); folder != "" {
		s, err := Open(hostkeys.Vault(folder))
		if err == nil {
			err = s.Remove(s.Devices()[0].ID)
		}
		if err != nil {
			panic(err)
		}
		os.Stdout.WriteString("removed\n")
		select {}
	}
	os.Exit(m.Run())
}

func open(t *testing.T, folder string) *Store {
	t.Helper()
	s, err := Open(hostkeys.Vault(folder))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func newDevice(t *testing.T) ed25519.PublicKey {
	t.Helper()
	key, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func add(t *testing.T, s *Store, name string) access.Device {
	t.Helper()
	d, err := s.Add(newDevice(t), name)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestRights(t *testing.T) {
	folder := t.TempDir()
	s := open(t, folder)
	d := add(t, s, "Laptop")
	if err := s.Can(d.ID, "input"); err != nil {
		t.Error(err)
	}
	for _, op := range []string{"", "hook", "enroll", "show", "Input", "input "} {
		if err := s.Can(d.ID, op); !errors.Is(err, access.ErrNoRight) {
			t.Errorf("%q: %v", op, err)
		}
	}
	for _, id := range []string{"", "x", access.DeviceID(newDevice(t))} {
		if err := s.Can(id, "input"); !errors.Is(err, access.ErrUnknownDevice) {
			t.Errorf("device %q: %v", id, err)
		}
	}

	ports := []string{"port-on", "port-off", "port-open", "port-window", "port-close"}
	for _, op := range ports {
		if err := s.Can(d.ID, op); err != nil {
			t.Errorf("%q: %v", op, err)
		}
		if err := s.Can(access.DeviceID(newDevice(t)), op); !errors.Is(err, access.ErrUnknownDevice) {
			t.Errorf("%q of an unknown device: %v", op, err)
		}
		// Agents on a device have their own operations, and none of them is for ports.
		if err := s.Can(d.ID, access.AgentPrefix+op); !errors.Is(err, access.ErrNoRight) {
			t.Errorf("%q of agents: %v", op, err)
		}
	}
	for _, op := range access.Owner.Operations() {
		if strings.HasPrefix(op, access.AgentPrefix) && strings.Contains(op, "port") {
			t.Errorf("agents have an operation for ports: %q", op)
		}
	}

	comments := []string{"comment-counts", "comment-list", "comment-add", "comment-resolve", "comment-delete"}
	for _, op := range comments {
		if err := s.Can(d.ID, op); err != nil {
			t.Errorf("%q: %v", op, err)
		}
		if err := s.Can(access.DeviceID(newDevice(t)), op); !errors.Is(err, access.ErrUnknownDevice) {
			t.Errorf("%q of an unknown device: %v", op, err)
		}
		if err := s.Can(d.ID, access.AgentPrefix+op); !errors.Is(err, access.ErrNoRight) {
			t.Errorf("%q of agents: %v", op, err)
		}
	}
	for _, op := range access.Owner.Operations() {
		if strings.HasPrefix(op, access.AgentPrefix) && strings.Contains(op, "comment") {
			t.Errorf("agents have an operation for comments: %q", op)
		}
	}

	reading := []string{"files-list", "files-read", "files-more", "files-exist"}
	for _, op := range reading {
		if err := s.Can(d.ID, op); err != nil {
			t.Errorf("%q: %v", op, err)
		}
		if err := s.Can(access.DeviceID(newDevice(t)), op); !errors.Is(err, access.ErrUnknownDevice) {
			t.Errorf("%q of an unknown device: %v", op, err)
		}
		if err := s.Can(d.ID, access.AgentPrefix+op); !errors.Is(err, access.ErrNoRight) {
			t.Errorf("%q of agents: %v", op, err)
		}
	}
	for _, op := range access.Owner.Operations() {
		if strings.HasPrefix(op, access.AgentPrefix) && strings.Contains(op, "file") {
			t.Errorf("agents have an operation for files: %q", op)
		}
	}

	for _, op := range []string{"control-ask", "control-answer"} {
		if err := s.Can(d.ID, op); err != nil {
			t.Errorf("%q: %v", op, err)
		}
		if err := s.Can(access.DeviceID(newDevice(t)), op); !errors.Is(err, access.ErrUnknownDevice) {
			t.Errorf("%q of an unknown device: %v", op, err)
		}
		// Agents have no operation that takes or gives control.
		if err := s.Can(d.ID, access.AgentPrefix+op); !errors.Is(err, access.ErrNoRight) {
			t.Errorf("%q of agents: %v", op, err)
		}
	}
	for _, op := range access.Owner.Operations() {
		if strings.HasPrefix(op, access.AgentPrefix) && strings.Contains(op, "control") {
			t.Errorf("agents have an operation for control: %q", op)
		}
	}

	drafts := []string{"draft-open", "draft-push", "draft-close", "draft-send", "draft-ask"}
	for _, op := range drafts {
		if err := s.Can(d.ID, op); err != nil {
			t.Errorf("%q: %v", op, err)
		}
		if err := s.Can(access.DeviceID(newDevice(t)), op); !errors.Is(err, access.ErrUnknownDevice) {
			t.Errorf("%q of an unknown device: %v", op, err)
		}
		// Agents have no operation for the shared draft. "agent-draft" is the text of the agent itself.
		if err := s.Can(d.ID, access.AgentPrefix+op); !errors.Is(err, access.ErrNoRight) {
			t.Errorf("%q of agents: %v", op, err)
		}
	}

	// Editors are off at first, and are then only for this device.
	for _, on := range []bool{false, true, false} {
		if err := s.SetEditors(d.ID, on); err != nil {
			t.Fatal(err)
		}
		for _, op := range []string{"editor-check", "editor-on", "editor-open", "editor-window", "editor-close"} {
			if err := open(t, folder).Can(d.ID, op); on != (err == nil) || !on && !errors.Is(err, access.ErrEditorsOff) {
				t.Errorf("%q: %v", op, err)
			}
			if err := s.Can(access.DeviceID(newDevice(t)), op); !errors.Is(err, access.ErrUnknownDevice) {
				t.Errorf("%q of an unknown device: %v", op, err)
			}
			if err := s.Can(d.ID, access.AgentPrefix+op); !errors.Is(err, access.ErrNoRight) {
				t.Errorf("%q of agents: %v", op, err)
			}
		}
	}
	if s.SetEditors("x", true) == nil {
		t.Error("a device that is not there")
	}

	if err := s.Can(d.ID, "presence"); err != nil {
		t.Error(err)
	}
	if err := s.Can(access.DeviceID(newDevice(t)), "presence"); !errors.Is(err, access.ErrUnknownDevice) {
		t.Error("presence of an unknown device:", err)
	}
	// Agents learn nothing about who is where.
	for _, op := range access.Owner.Operations() {
		if strings.HasPrefix(op, access.AgentPrefix) && strings.Contains(op, "presence") {
			t.Errorf("agents have an operation for presence: %q", op)
		}
	}
	if err := s.Can(d.ID, access.AgentPrefix+"presence"); !errors.Is(err, access.ErrNoRight) {
		t.Error("presence of agents:", err)
	}

	// A role from a later version, and one that is missing, have no rights here.
	for _, role := range []access.Role{"viewer", ""} {
		d.Role = role
		body, _ := json.Marshal([]access.Device{d})
		if err := os.WriteFile(filepath.Join(folder, devicesFile), body, 0o600); err != nil {
			t.Fatal(err)
		}
		for _, op := range slices.Concat([]string{"projects", "presence"}, ports, reading, drafts) {
			if err := open(t, folder).Can(d.ID, op); !errors.Is(err, access.ErrNoRight) {
				t.Errorf("role %q, %q: %v", role, op, err)
			}
		}
	}
}

func TestDevicesAreKept(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "remote")
	s := open(t, folder)
	key := newDevice(t)
	if _, err := s.Add(key, " My\x1b[31m\nlaptop\u202e "); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Add(newDevice(t), "My[31mlaptop"); err == nil {
		t.Error("two devices have the same name")
	}
	if _, err := s.Add(newDevice(t), "\x07\n"); err == nil {
		t.Error("a device has no name")
	}
	other := add(t, s, "Desktop")

	again := open(t, folder)
	if !again.Key().Equal(s.Key()) {
		t.Error("the key has changed")
	}
	list := again.Devices()
	if len(list) != 2 || list[0].Name != "My[31mlaptop" || !list[0].Key.Equal(key) || list[1].ID != other.ID {
		t.Fatalf("%+v", list)
	}
	// Approving the same key again only changes the name.
	if d, err := again.Add(key, "Laptop"); err != nil || d.ID != list[0].ID || len(again.Devices()) != 2 {
		t.Fatal(d, err, again.Devices())
	}

	if err := again.ReplaceKey(); err != nil {
		t.Fatal(err)
	}
	last := open(t, folder)
	if len(last.Devices()) != 0 || last.Key().Equal(s.Key()) || !last.Key().Equal(again.Key()) {
		t.Error("the devices or the key were kept")
	}
	if err := last.Can(other.ID, "input"); !errors.Is(err, access.ErrUnknownDevice) {
		t.Error(err)
	}
}

func TestRemovalSurvivesKill(t *testing.T) {
	folder := t.TempDir()
	s := open(t, folder)
	removed, kept := add(t, s, "Laptop"), add(t, s, "Desktop")

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), "TEST_REMOVE_IN="+folder)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	line, _ := bufio.NewReader(out).ReadString('\n')
	_ = cmd.Process.Kill()
	_ = cmd.Wait()
	if line != "removed\n" {
		t.Fatalf("%q", line)
	}

	s = open(t, folder)
	if err := s.Can(removed.ID, "input"); !errors.Is(err, access.ErrUnknownDevice) {
		t.Error("the device is back:", err)
	}
	if err := s.Can(kept.ID, "input"); err != nil {
		t.Error(err)
	}
}

// A device must not stay approved in memory only, and must not be removed in memory only.
func TestChangesFailTogether(t *testing.T) {
	folder := t.TempDir()
	s := open(t, folder)
	d := add(t, s, "Laptop")
	path := filepath.Join(folder, devicesFile)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(path, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	if s.Remove(d.ID) == nil {
		t.Error("the removal is not on disk")
	}
	if _, err := s.Add(newDevice(t), "Desktop"); err == nil || len(s.Devices()) != 1 {
		t.Error("the approval is not on disk", err)
	}
}

func TestUnreadableFiles(t *testing.T) {
	folder := t.TempDir()
	s := open(t, folder)
	add(t, s, "Laptop")
	for _, file := range []string{devicesFile, hostKeyFile} {
		path := filepath.Join(folder, file)
		good, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(hostkeys.Vault(folder)); err == nil {
			t.Errorf("opened with a corrupt %s", file)
		}
		if err := os.WriteFile(path, good, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// An ID that does not belong to the key could give the rights of one device to another.
	list := s.Devices()
	list[0].Key = newDevice(t)
	body, _ := json.Marshal(list)
	if err := os.WriteFile(filepath.Join(folder, devicesFile), body, 0o600); err != nil {
		t.Fatal(err)
	}
	if n := len(open(t, folder).Devices()); n != 0 {
		t.Errorf("%d devices", n)
	}
}

func TestDeviceKeyIsSeparate(t *testing.T) {
	folder := t.TempDir()
	s := open(t, folder)
	key, err := hostkeys.Vault(folder).DeviceKey()
	if err != nil {
		t.Fatal(err)
	}
	again, err := hostkeys.Vault(folder).DeviceKey()
	if err != nil || !again.Equal(key) || key.Equal(s.Key()) {
		t.Error("the key as a device changed, or is the key as a host", err)
	}
	// The list of devices must not be enough to pose as one of them.
	d, err := s.Add(key.Public().(ed25519.PublicKey), "Laptop")
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(folder, devicesFile))
	if err != nil || strings.Contains(string(body), string(key.Seed())) || !d.Key.Equal(key.Public()) {
		t.Error("the list has a private key", err)
	}
}

func TestAgents(t *testing.T) {
	folder := t.TempDir()
	s := open(t, folder)
	key := newDevice(t)
	d, err := s.Add(key, "Laptop")
	if err != nil {
		t.Fatal(err)
	}
	var ops []string
	for _, op := range access.Owner.Operations() {
		if strings.HasPrefix(op, access.AgentPrefix) {
			ops = append(ops, op)
		}
	}
	if len(ops) != 7 {
		t.Fatal(ops)
	}
	check := func(what string, s *Store, can, one, other bool) {
		t.Helper()
		for _, op := range ops {
			if err := s.Can(d.ID, op); (err == nil) != can || err != nil && !errors.Is(err, access.ErrAgentsOff) {
				t.Errorf("%s: %s: %v", what, op, err)
			}
		}
		if err := s.Can(d.ID, "input"); err != nil {
			t.Errorf("%s: %v", what, err)
		}
		if s.MayUse(d.ID, "one", "/one") != one || s.MayUse(d.ID, "other", "/other") != other || s.MayUse("x", "one", "/one") {
			t.Errorf("%s: wrong projects", what)
		}
		if s.MayUse(d.ID, "one", "/elsewhere") != other {
			t.Errorf("%s: wrong for another folder", what)
		}
	}
	set := func(a access.Agents) {
		t.Helper()
		if err := s.SetAgents(d.ID, a); err != nil {
			t.Fatal(err)
		}
	}
	one := []access.AgentProject{{ID: "one", Path: "/one"}}
	check("at first", s, false, false, false)
	set(access.Agents{Mode: access.AgentsChosen, Projects: one})
	check("chosen", s, true, true, false)
	check("chosen, after a restart", open(t, folder), true, true, false)
	for _, a := range []access.Agents{{}, {Mode: "some"}, {Mode: access.AgentsChosen}} {
		if s.SetAgents(d.ID, a) == nil {
			t.Errorf("%+v was accepted", a)
		}
	}
	check("after a mistake", s, true, true, false)
	set(access.Agents{Mode: access.AgentsAll, Projects: one})
	check("all", s, true, true, true)
	set(access.Agents{Mode: access.AgentsOff, Projects: one})
	check("off", s, false, false, false)
	if got, _ := s.Device(d.ID); len(got.Agents.Projects) != 0 {
		t.Error("projects are kept that are not used")
	}
	set(access.Agents{Mode: access.AgentsAll})
	if _, err := s.Add(key, "Laptop"); err != nil {
		t.Fatal(err)
	}
	check("approved again", s, false, false, false)
	if s.SetAgents("x", access.Agents{Mode: access.AgentsAll}) == nil {
		t.Error("an unknown device was accepted")
	}

	// A list of an earlier version, a choice of a later one, and a role without rights.
	for _, c := range []struct{ role, agents string }{{"owner", ""}, {"owner", `{"mode":"some"}`}, {"viewer", `{"mode":"all"}`}} {
		list := []map[string]any{{"id": d.ID, "name": "Laptop", "role": c.role, "key": key}}
		if c.agents != "" {
			list[0]["agents"] = json.RawMessage(c.agents)
		}
		body, err := json.Marshal(list)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(folder, devicesFile), body, 0o600); err != nil {
			t.Fatal(err)
		}
		if s := open(t, folder); len(s.Devices()) != 1 || s.Can(d.ID, "agent-list") == nil || s.MayUse(d.ID, "one", "/one") {
			t.Errorf("%+v", c)
		}
	}
}

func TestSkipConfirm(t *testing.T) {
	folder := t.TempDir()
	s := open(t, folder)
	key := newDevice(t)
	d, err := s.Add(key, "Laptop")
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.Add(newDevice(t), "Tablet")
	if err != nil {
		t.Fatal(err)
	}
	set := func(a access.Agents, want bool) {
		t.Helper()
		if err := s.SetAgents(d.ID, a); err != nil {
			t.Fatal(err)
		}
		for _, s := range []*Store{s, open(t, folder)} { // also after a restart
			if got := s.SkipsConfirm(d.ID); got != want {
				t.Errorf("%+v: %v", a, got)
			}
			if s.SkipsConfirm(other.ID) || s.SkipsConfirm("x") {
				t.Error("it is also on for another device")
			}
		}
	}
	one := []access.AgentProject{{ID: "one", Path: "/one"}}
	if s.SkipsConfirm(d.ID) {
		t.Error("it is on at first")
	}
	set(access.Agents{Mode: access.AgentsAll}, false)
	set(access.Agents{Mode: access.AgentsAll, SkipConfirm: true}, true)
	set(access.Agents{Mode: access.AgentsChosen, Projects: one, SkipConfirm: true}, true)
	set(access.Agents{Mode: access.AgentsChosen, Projects: one}, false)
	set(access.Agents{Mode: access.AgentsOff, SkipConfirm: true}, false)
	if got, _ := s.Device(d.ID); got.Agents.SkipConfirm {
		t.Error("it is kept while agents are off")
	}
	set(access.Agents{Mode: access.AgentsAll, SkipConfirm: true}, true)
	if _, err := s.Add(key, "Laptop"); err != nil {
		t.Fatal(err)
	}
	if s.SkipsConfirm(d.ID) {
		t.Error("it is on after the device was approved again")
	}

	// A list of an earlier version, a choice of a later one, and a role without rights.
	for _, c := range []struct{ role, agents string }{
		{"owner", `{"mode":"all"}`}, {"owner", `{"mode":"some","skipConfirm":true}`}, {"viewer", `{"mode":"all","skipConfirm":true}`},
	} {
		body, err := json.Marshal([]map[string]any{{"id": d.ID, "name": "Laptop", "role": c.role, "key": key, "agents": json.RawMessage(c.agents)}})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(folder, devicesFile), body, 0o600); err != nil {
			t.Fatal(err)
		}
		if open(t, folder).SkipsConfirm(d.ID) {
			t.Errorf("%s %s: it is on", c.role, c.agents)
		}
	}
}

func TestScreenStoppedIsSaved(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "remote")
	open := func() *Store {
		t.Helper()
		s, err := Open(hostkeys.Vault(folder))
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open()
	// A folder in its place makes every write fail.
	file := filepath.Join(folder, screenFile)
	if err := os.MkdirAll(filepath.Join(file, "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := s.SetScreenStopped(true); err == nil {
		t.Fatal("it was saved")
	}
	if !s.ScreenStopped() {
		t.Error("it does not hold")
	}
	if err := os.RemoveAll(file); err != nil {
		t.Fatal(err)
	}
	if err := s.SetScreenStopped(true); err != nil {
		t.Fatal(err)
	}
	if s = open(); !s.ScreenStopped() {
		t.Error("the second time was not saved either")
	}
	if err := s.SetScreenStopped(false); err != nil || s.ScreenStopped() || open().ScreenStopped() {
		t.Error("it is not allowed again", err)
	}
	s.HoldScreen()
	if err := s.SetScreenStopped(true); err != nil || !open().ScreenStopped() {
		t.Error("it is not saved after HoldScreen", err)
	}
}
