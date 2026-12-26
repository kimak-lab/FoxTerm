package host

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"foxterm/internal/adapter/control"
	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/wire"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/delegate"
	"foxterm/internal/domain/screen"
	"foxterm/internal/domain/session"
	"foxterm/internal/fakecli"
	"foxterm/internal/infra/agentcli"
	localfiles "foxterm/internal/infra/files"
	"foxterm/internal/infra/hostkeys"
	"foxterm/internal/infra/local"
	"foxterm/internal/infra/socket"
	"foxterm/internal/infra/storage"
	"foxterm/internal/usecase/devices"
	"foxterm/internal/usecase/sessions"
)

func TestMain(m *testing.M) {
	if !fakecli.Run() {
		os.Exit(m.Run())
	}
}

// app is a host with fake CLIs.
type app struct {
	t       *testing.T
	manager *sessions.Manager
	access  *devices.Store
	server  *Server
	socket  string
	folder  string // of the access store
}

func newApp(t *testing.T) *app { return newAppIn(t, filepath.Join(t.TempDir(), "remote")) }

func newAppIn(t *testing.T, folder string) *app { return newAppWith(t, folder, "") }

// newAppWith keeps the projects in the file store, unless it is empty.
func newAppWith(t *testing.T, folder, store string) *app {
	return newAppScreen(t, folder, store, nil)
}

// newAppScreen has a screen that can be shared, unless it is nil.
func newAppScreen(t *testing.T, folder, store string, system screen.System) *app {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// Short, because the path of a socket is limited to about 104 bytes.
	dir, err := os.MkdirTemp("", "aci")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	a := &app{t: t, socket: filepath.Join(dir, "r"), folder: folder}
	if a.access, err = devices.Open(hostkeys.Vault(a.folder)); err != nil {
		t.Fatal(err)
	}
	a.manager, err = sessions.NewManager(sessions.Config{
		Ports:     local.Ports(agentcli.Config{Hook: []string{exe, "hook"}, Socket: filepath.Join(dir, "s"), Env: append(os.Environ(), anyShell, fakecli.FastExit, fakecli.Shell)}),
		Options:   session.Options{Claude: exe, Codex: exe},
		OnChange:  func() { a.server.Changed() },
		OnAnswer:  func(i session.Info, ok bool) { a.server.Answered(i, ok) },
		OnControl: func(e session.ControlEvent) { a.server.Controlled(e) },
		Store:     storage.At(store),
	})
	if err != nil {
		t.Fatal(err)
	}
	a.server = New(Config{Manager: a.manager, Access: a.access, App: "host-1", Files: localfiles.System{}, Addrs: local.Addrs, Screen: system, Defaults: func() api.Defaults {
		return api.Defaults{Kind: session.Codex, Claude: api.Preset{Model: "opus"}}
	}})
	hooks, ok, err := socket.Listen(filepath.Join(dir, "s"))
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	go control.Serve(hooks, a.manager, nil, func() {})
	l, err := Listen(a.socket)
	if err != nil {
		t.Fatal(err)
	}
	go a.server.Serve(l)
	t.Cleanup(func() { l.Close(); a.server.Close(); a.manager.Shutdown(); hooks.Close() })
	return a
}

// useFakeShell makes new shells the one of package fakecli, whose speed does not depend on the system.
func (a *app) useFakeShell() {
	a.t.Helper()
	exe, err := os.Executable()
	if err != nil {
		a.t.Fatal(err)
	}
	a.manager.Configure(session.Options{Claude: exe, Codex: exe, Shell: exe})
}

var caller = api.Caller{From: "100.64.77.2", To: "100.64.77.1"}

// begin sends the first line, and returns the answer to it.
func (a *app) begin(c api.Caller) (net.Conn, string) {
	a.t.Helper()
	conn, err := net.Dial("unix", a.socket)
	if err != nil {
		a.t.Fatal(err)
	}
	a.t.Cleanup(func() { conn.Close() })
	line, _ := json.Marshal(c)
	if _, err := conn.Write(append(line, '\n')); err != nil {
		a.t.Fatal(err)
	}
	var status []byte
	for b := make([]byte, 1); ; status = append(status, b[0]) {
		if _, err := io.ReadFull(conn, b); err != nil {
			a.t.Fatal(err)
		}
		if b[0] == '\n' {
			return conn, string(status)
		}
	}
}

// device is a client without any of the code of the real one.
type device struct {
	t   *testing.T
	raw net.Conn
	tls *wire.Conn
	w   *wire.Writer

	mu      sync.Mutex
	id      uint64
	answers map[uint64]chan api.Message
	events  []api.Message
	output  map[uint32]string
	ended   chan struct{}
	// mux is set once the connection is one for ports.
	mux atomic.Pointer[wire.Mux]
	// screen is set for a connection for the screen, see screen_test.go.
	screen *screenDevice
	// gate is locked by a test to stop the device from reading.
	gate sync.Mutex
	// began is when the device connected, and first when there was text in the output.
	began, first time.Time
}

func (a *app) connect(key ed25519.PrivateKey) *device {
	a.t.Helper()
	return a.connectAs(key, api.Hello("client-1"))
}

func (a *app) connectAs(key ed25519.PrivateKey, hello wire.Hello) *device {
	a.t.Helper()
	raw, status := a.begin(caller)
	if status != "ok" {
		a.t.Fatal(status)
	}
	tls, err := wire.Client(a.t.Context(), raw, key, wire.Pin(a.access.Key().Public().(ed25519.PublicKey)))
	if err != nil {
		a.t.Fatal(err)
	}
	if _, _, err := wire.Greet(tls, hello); err != nil {
		a.t.Fatal(err)
	}
	d := &device{t: a.t, raw: raw, tls: tls, w: wire.NewWriter(tls, wire.MaxToHost), answers: map[uint64]chan api.Message{},
		output: map[uint32]string{}, ended: make(chan struct{}), began: time.Now()}
	if slices.Contains(hello.Features, api.FeatureScreenOnly) {
		d.screen = &screenDevice{}
	}
	go d.read()
	return d
}

func (d *device) read() {
	defer close(d.ended)
	r := wire.NewReader(d.tls, wire.MaxToClient)
	r.AllowStreams() // so that a test fails if a connection without ports gets such a frame
	if d.screen != nil {
		r.AllowScreens()
	}
	defer func() {
		if mux := d.mux.Load(); mux != nil {
			mux.Close()
		}
	}()
	for {
		d.gate.Lock()
		d.gate.Unlock() //nolint:staticcheck // it only waits
		kind, body, err := r.Next()
		if err != nil {
			return
		}
		if kind == wire.Screen {
			d.screen.got(d, body)
			continue
		}
		if kind == wire.Stream {
			mux := d.mux.Load()
			if mux == nil {
				d.t.Error("a stream frame on a connection without ports")
			} else if err := mux.Data(body); err != nil {
				d.t.Error(err)
			}
			continue
		}
		d.mu.Lock()
		if kind == wire.Output {
			watch, data, _ := wire.ParseOutput(body)
			d.output[watch] += string(data)
			if d.first.IsZero() && strings.TrimSpace(ansi.Strip(string(data))) != "" {
				d.first = time.Now()
			}
			d.mu.Unlock()
			_ = d.w.JSON(api.Request{Op: api.Ack, Args: marshal(api.AckArgs{Bytes: len(data)})})
			continue
		}
		var m api.Message
		if err := wire.Decode(body, &m); err != nil {
			d.t.Error(err)
		}
		if m.ID != 0 {
			d.answers[m.ID] <- m
		} else if !d.streamEvent(m) {
			d.events = append(d.events, m)
		}
		d.mu.Unlock()
	}
}

// send sends a request without waiting for the answer.
func (d *device) send(at time.Time, op string, args any) (<-chan api.Message, error) {
	d.mu.Lock()
	d.id++
	id, answer := d.id, make(chan api.Message, 1)
	d.answers[id] = answer
	d.mu.Unlock()
	return answer, d.w.JSON(api.Request{ID: id, Op: op, At: at.UnixMilli(), Args: marshal(args)})
}

func (d *device) callAt(at time.Time, op string, args, result any) *api.Error {
	d.t.Helper()
	answer, err := d.send(at, op, args)
	if err != nil {
		return &api.Error{Code: "write", Message: err.Error()}
	}
	return d.await(op, answer, result)
}

func (d *device) await(op string, answer <-chan api.Message, result any) *api.Error {
	d.t.Helper()
	select {
	case m := <-answer:
		if m.Error == nil && result != nil {
			if err := json.Unmarshal(m.Result, result); err != nil {
				d.t.Fatal(err)
			}
		}
		return m.Error
	case <-d.ended:
		return &api.Error{Code: "ended"}
	case <-time.After(20 * time.Second):
		d.t.Fatalf("no answer to %s", op)
		return nil
	}
}

func (d *device) call(op string, args, result any) *api.Error {
	d.t.Helper()
	return d.callAt(time.Now(), op, args, result)
}

func (d *device) must(op string, args, result any) {
	d.t.Helper()
	if err := d.call(op, args, result); err != nil {
		d.t.Fatalf("%s: %+v", op, err)
	}
}

func (d *device) shows(watch uint32, text string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return strings.Contains(d.output[watch], text)
}

func (d *device) received(watch uint32) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.output[watch])
}

// logOutput says how much output arrived, and when, if the test fails.
func (d *device) logOutput(watch uint32) {
	d.t.Cleanup(func() {
		if !d.t.Failed() {
			return
		}
		n := d.received(watch)
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.first.IsZero() {
			d.t.Logf("%d bytes of output, without any text", n)
		} else {
			d.t.Logf("%d bytes of output, with the first text after %v", n, d.first.Sub(d.began))
		}
	})
}

func (d *device) hasEnded(within time.Duration) bool {
	select {
	case <-d.ended:
		return true
	case <-time.After(within):
		return false
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("did not happen: %s", what)
		}
	}
}

// arrives waits for more than want bytes of output. How fast a terminal passes output on differs a lot
// between computers, so this only fails once hardly anything arrives anymore.
func arrives(t *testing.T, want int, received func() int) {
	t.Helper()
	const least, within = 64 << 10, 15 * time.Second
	start := time.Now()
	for n, since := 0, start; ; time.Sleep(10 * time.Millisecond) {
		now := received()
		if now > want {
			return
		}
		if now >= n+least {
			n, since = now, time.Now()
		} else if time.Since(since) > within {
			t.Fatalf("the output stopped after %d of %d bytes in %v", now, want, time.Since(start))
		}
	}
}

func newKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// approved returns a device that the owner has approved before.
func (a *app) approved(name string) (*device, access.Device) {
	a.t.Helper()
	key := newKey(a.t)
	d, err := a.access.Add(key.Public().(ed25519.PublicKey), name)
	if err != nil {
		a.t.Fatal(err)
	}
	return a.connect(key), d
}

func (a *app) status(id string) (s session.Status, i session.Info) {
	for _, p := range a.manager.Projects() {
		for _, t := range p.Terminals {
			if t.ID == id {
				return t.Status, t
			}
		}
	}
	return "", i
}

func (a *app) log() (out []string) {
	a.t.Helper()
	list, err := a.access.Log.Recent(1000)
	if err != nil {
		a.t.Fatal(err)
	}
	for _, e := range slices.Backward(list) {
		out = append(out, strings.TrimRight(fmt.Sprintf("%s=%s %s %s/%s", e.Event, e.Result, e.Device, e.Project, e.Terminal), " /"))
	}
	return out
}

// everything has a request for every operation, with arguments that would work.
func (a *app) everything(project session.Project, terminal string) map[string]any {
	agent := api.AgentArgs{Project: project.Name, Terminal: "a"}
	port := api.PortArgs{ProjectID: project.ID, Port: 5173}
	return map[string]any{
		"port-on": port, "port-off": port, "port-open": api.PortOpenArgs{Stream: 1, PortArgs: port},
		"port-window": api.PortWindowArgs{Stream: 1, Bytes: 1}, "port-close": api.PortStreamArgs{Stream: 1},
		"presence":       api.PresenceArgs{Project: project.ID, Terminal: terminal},
		"control-ask":    api.OfWatch{Watch: 1},
		"control-answer": api.ControlAnswerArgs{Watch: 1, Request: "x", Give: true},
		"draft-open":     api.DraftOpenArgs{Terminal: terminal},
		"draft-push":     api.DraftPushArgs{Terminal: terminal, Draft: "x", Client: "x", Changes: []json.RawMessage{[]byte(`[[0,"x"]]`)}},
		"draft-close":    api.OfTerminal{Terminal: terminal},
		"draft-send":     api.DraftSendArgs{Terminal: terminal, Draft: "x", Text: "x", Empty: true},
		"draft-ask":      api.DraftAskArgs{Terminal: terminal, Draft: "x"},
		"comment-counts": struct{}{}, "comment-list": api.OfTerminal{Terminal: terminal},
		"comment-add":     api.CommentAddArgs{Terminal: terminal, Text: "x"},
		"comment-resolve": api.CommentResolveArgs{Terminal: terminal, Thread: "x", Resolved: true},
		"comment-delete":  api.CommentDeleteArgs{Terminal: terminal, Thread: "x", Comment: "x"},
		"projects":        struct{}{}, "watch": api.WatchArgs{Watch: 1, Terminal: terminal}, "unwatch": api.OfWatch{Watch: 1},
		"input": api.InputArgs{Watch: 1, Data: "x\r"}, "resize": api.SizeArgs{Watch: 1, Cols: 80, Rows: 30},
		"take-control": api.OfWatch{Watch: 1}, "confirm": api.ConfirmArgs{Terminal: terminal, OK: true},
		"start": api.StartArgs{ProjectID: project.ID, Kind: session.Shell}, "open": api.OfTerminal{Terminal: terminal},
		"remove": api.OfTerminal{Terminal: terminal}, "create-project": api.ProjectArgs{Path: a.t.TempDir()},
		"rename-project": api.ProjectArgs{ProjectID: project.ID, Name: "other"},
		"change-folder":  api.ProjectArgs{ProjectID: project.ID, Path: a.t.TempDir()},
		"move-project":   api.MoveArgs{ProjectID: project.ID, Pinned: true},
		"remove-project": api.ProjectArgs{ProjectID: project.ID},
		"models":         api.ModelsArgs{Kind: session.Claude}, "defaults": struct{}{}, "list-folder": api.FolderArgs{},
		"files-list": api.FilesArgs{ProjectID: project.ID}, "files-read": api.ReadFileArgs{ProjectID: project.ID, Path: "a.txt"},
		"files-more": api.MoreArgs{Next: 1}, "files-exist": api.FilesExistArgs{ProjectID: project.ID, Paths: []string{"a.txt"}},
		"agent-list":   struct{}{},
		"agent-start":  delegate.Start{Project: project.Name, Name: "a"},
		"agent-draft":  api.AgentDraftArgs{AgentArgs: agent, Text: "x"},
		"agent-submit": agent,
		"agent-wait":   api.AgentWaitArgs{AgentArgs: agent, Until: session.ForDone, Seconds: 1},
		"agent-read":   api.AgentReadArgs{AgentArgs: agent},
		"agent-stop":   agent,
		"screen-open":  struct{}{}, "screen-close": struct{}{}, "screen-ack": api.AckArgs{Bytes: 1},
		"screen-pointer": api.ScreenPointerArgs{X: 0.5, Y: 0.5}, "screen-control": api.ScreenControlArgs{Take: true},
		"screen-input":      inputs(api.ScreenInputOne{Kind: "move"}),
		"screen-clip-offer": api.ScreenClipArgs{Offer: 1, Kinds: []string{"text"}}, "screen-clip-open": api.ScreenClipOpenArgs{Stream: 1, Offer: 1, Kind: "text"},
		"screen-clip-refuse": api.ScreenClipAskArgs{Ask: 1}, "screen-clip-window": api.PortWindowArgs{Stream: 1, Bytes: 1},
		"screen-clip-close": api.PortStreamArgs{Stream: 1},
	}
}

func (a *app) project() session.Project {
	a.t.Helper()
	p, err := a.manager.CreateProject("work", a.t.TempDir())
	if err != nil {
		a.t.Fatal(err)
	}
	return p
}

func (a *app) terminal(p session.Project, kind session.Kind) session.Info {
	a.t.Helper()
	i, err := a.manager.Start(session.StartOptions{ProjectID: p.ID, Kind: kind})
	if err != nil {
		a.t.Fatal(err)
	}
	return i
}

func TestCallersThatAreRefused(t *testing.T) {
	a := newApp(t)
	p := a.project()
	cli := a.terminal(p, session.Claude)
	eventually(t, "the CLI is ready", func() bool { s, _ := a.status(cli.ID); return s == session.Idle })
	for name, c := range map[string]struct {
		caller api.Caller
		want   api.Status
	}{
		"public address":  {api.Caller{From: "8.8.8.8", To: "192.168.1.1"}, api.Address},
		"open to public":  {api.Caller{From: "192.168.1.2", To: "8.8.8.8"}, api.Address},
		"loopback":        {api.Caller{From: "127.0.0.1", To: "127.0.0.1"}, api.Address},
		"same address":    {api.Caller{From: "100.64.77.1", To: "100.64.77.1"}, api.Address},
		"without ssh":     {api.Caller{}, api.Address},
		"strange address": {api.Caller{From: "x\x1b[2J" + strings.Repeat("y", 500), To: "100.64.77.1"}, api.Address},
		"in a session":    {api.Caller{From: caller.From, To: caller.To, Child: true}, api.InSession},
		"below a session": {api.Caller{From: caller.From, To: caller.To, Pids: agentPids(t, a)}, api.InSession},
	} {
		conn, status := a.begin(c.caller)
		if status != string(c.want) {
			t.Errorf("%s: %s", name, status)
		}
		_ = conn.SetReadDeadline(time.Now().Add(time.Second))
		if _, err := conn.Read(make([]byte, 1)); err != io.EOF {
			t.Errorf("%s: the connection is still open: %v", name, err)
		}
	}
	log := a.log()
	if len(log) != 8 || slices.ContainsFunc(log, func(s string) bool { return !strings.HasPrefix(s, "connect=refused: ") }) {
		t.Errorf("%q", log)
	}
	body, err := os.ReadFile(filepath.Join(a.folder, "access.log"))
	if err != nil || strings.Contains(string(body), `\u001b`) || strings.Contains(string(body), strings.Repeat("y", 100)) {
		t.Error("the log repeats what the caller says", err)
	}

	// What is not one short line with known fields gets no answer at all.
	for _, line := range []string{"\n", "{}x\n", `{"from":"100.64.77.2","to":"100.64.77.1","admin":true}` + "\n", strings.Repeat("x", maxCaller+2)} {
		conn, err := net.Dial("unix", a.socket)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(conn, line)
		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		if n, err := conn.Read(make([]byte, 1)); n > 0 || errors.Is(err, os.ErrDeadlineExceeded) {
			t.Errorf("%.20q: %d %v", line, n, err)
		}
		conn.Close()
	}
}

// Every operation is refused before approval, after a refusal, and after a removal.
func TestNothingWorksWithoutApproval(t *testing.T) {
	a := newApp(t)
	p := a.project()
	shell := a.terminal(p, session.Shell)
	before, _ := json.Marshal(a.manager.Projects())
	all := a.everything(p, shell.ID)
	for name := range ops {
		if _, ok := all[name]; !ok {
			t.Errorf("%s is not tested", name)
		}
	}
	refused := func(d *device, code api.Code) {
		t.Helper()
		for op, args := range all {
			if err := d.call(op, args, nil); err == nil || err.Code != code {
				t.Errorf("%s: %+v", op, err)
			}
		}
		for _, op := range []string{"hook", "show", "in-child", "approve", "", "PROJECTS"} {
			if err := d.call(op, struct{}{}, nil); err == nil || err.Code != code {
				t.Errorf("%q: %+v", op, err)
			}
		}
	}

	key := newKey(t)
	d := a.connect(key)
	refused(d, api.UnknownDevice)
	if err := d.call(api.Enroll, api.EnrollArgs{Name: "Laptop"}, nil); err == nil || err.Code != api.EnrollClosed {
		t.Fatalf("%+v", err)
	}
	refused(d, api.UnknownDevice)

	if err := a.server.OpenEnrolment(); err != nil {
		t.Fatal(err)
	}
	answer := make(chan *api.Error, 1)
	go func() { answer <- d.call(api.Enroll, api.EnrollArgs{Name: "Laptop"}, nil) }()
	eventually(t, "the device asks", func() bool { e := a.server.State().Enrolment; return e != nil && e.Request != nil })
	refused(d, api.UnknownDevice) // while the owner compares the codes
	if err := a.server.Refuse(a.server.State().Enrolment.Request.ID); err != nil {
		t.Fatal(err)
	}
	if err := <-answer; err == nil || err.Code != api.EnrollRefused {
		t.Fatalf("%+v", err)
	}
	refused(d, api.UnknownDevice)
	if n := len(a.access.Devices()); n != 0 {
		t.Fatal(n)
	}
	d.mu.Lock()
	if len(d.events) > 0 || len(d.output) > 0 {
		t.Error("something was sent", d.events, d.output)
	}
	d.mu.Unlock()

	after, _ := json.Marshal(a.manager.Projects())
	if string(before) != string(after) {
		t.Errorf("something has changed:\n%s\n%s", before, after)
	}
}

// A role of a later version can connect, but has no rights here.
func TestRoleWithoutRights(t *testing.T) {
	folder, key := t.TempDir(), newKey(t)
	public := key.Public().(ed25519.PublicKey)
	list := []access.Device{{ID: access.DeviceID(public), Name: "Guest", Role: "viewer", Key: public}}
	if err := os.WriteFile(filepath.Join(folder, "devices.json"), marshal(list), 0o600); err != nil {
		t.Fatal(err)
	}
	a := newAppIn(t, folder)
	p := a.project()
	d := a.connect(key)
	for op, args := range a.everything(p, a.terminal(p, session.Shell).ID) {
		if err := d.call(op, args, nil); err == nil || err.Code != api.NoRight {
			t.Errorf("%s: %+v", op, err)
		}
	}
}

func TestApproval(t *testing.T) {
	a := newApp(t)
	ask := func(name string) (*device, chan *api.Error) {
		d, answer := a.connect(newKey(t)), make(chan *api.Error, 1)
		go func() { answer <- d.call(api.Enroll, api.EnrollArgs{Name: name}, nil) }()
		return d, answer
	}
	pending := func() *EnrolRequest {
		if e := a.server.State().Enrolment; e != nil {
			return e.Request
		}
		return nil
	}
	if err := a.server.OpenEnrolment(); err != nil {
		t.Fatal(err)
	}
	first, answer := ask("Lap\x1b[1mtop")
	eventually(t, "the device asks", func() bool { return pending() != nil })
	r := *pending()
	if r.Name != "Lap[1mtop" || r.Code != first.tls.Code || r.Address != caller.From {
		t.Errorf("%+v", r)
	}
	second, busy := ask("Other")
	if err := <-busy; err == nil || err.Code != api.EnrollBusy {
		t.Fatalf("%+v", err)
	}

	// The first one leaves, and another one asks. The approval of the first must not apply to it.
	first.raw.Close()
	eventually(t, "the request is gone", func() bool { return pending() == nil })
	<-answer
	if err := a.server.Approve(r.ID, "Laptop"); err == nil {
		t.Error("a device was approved that is not there")
	}
	third, answer := ask("Third")
	eventually(t, "the device asks", func() bool { return pending() != nil })
	if err := a.server.Approve(r.ID, "Laptop"); err == nil {
		t.Error("the approval was used for another device")
	}
	if err := a.server.Refuse(r.ID); err == nil {
		t.Error("the refusal was used for another device")
	}
	if err := a.server.Approve(pending().ID, " \n"); err == nil {
		t.Error("a device has no name")
	}
	if err := a.server.Approve(pending().ID, "My laptop"); err != nil {
		t.Fatal(err)
	}
	if err := <-answer; err != nil {
		t.Fatal(err)
	}
	third.must("projects", struct{}{}, nil)
	list := a.access.Devices()
	if len(list) != 1 || list[0].Name != "My laptop" || !list[0].Key.Equal(third.tls.ConnectionState().PeerCertificates[0].PublicKey) && list[0].ID == "" {
		t.Errorf("%+v", list)
	}

	// Only one device, so the next one needs the owner again.
	if a.server.State().Enrolment != nil {
		t.Error("still adding devices")
	}
	if err := second.call(api.Enroll, api.EnrollArgs{Name: "Other"}, nil); err == nil || err.Code != api.EnrollClosed {
		t.Errorf("%+v", err)
	}

	// The time ends while a device waits.
	if err := a.server.OpenEnrolment(); err != nil {
		t.Fatal(err)
	}
	go func() { answer <- second.call(api.Enroll, api.EnrollArgs{Name: "Other"}, nil) }()
	eventually(t, "the device asks", func() bool { return pending() != nil })
	id := pending().ID
	a.server.CloseEnrolment()
	if err := <-answer; err == nil || err.Code != api.EnrollClosed {
		t.Errorf("%+v", err)
	}
	if a.server.Approve(id, "Late") == nil {
		t.Error("approved too late")
	}
}

func TestRemovedDevice(t *testing.T) {
	a := newApp(t)
	p := a.project()
	shell := a.terminal(p, session.Shell)
	key := newKey(t)
	info, err := a.access.Add(key.Public().(ed25519.PublicKey), "Laptop")
	if err != nil {
		t.Fatal(err)
	}
	d, again := a.connect(key), a.connect(key)
	other, _ := a.approved("Desktop")
	d.must("watch", api.WatchArgs{Watch: 1, Terminal: shell.ID}, nil)
	d.must("input", api.InputArgs{Watch: 1, Data: "x"}, nil)
	eventually(t, "the device has control", func() bool { _, i := a.status(shell.ID); return i.Controller != "" })
	if n := len(a.server.State().Connections); n != 3 {
		t.Error(n, "connections")
	}

	if err := a.server.Remove(info.ID); err != nil {
		t.Fatal(err)
	}
	if !d.hasEnded(time.Second) || !again.hasEnded(time.Second) {
		t.Fatal("still connected after a second")
	}
	if other.hasEnded(50 * time.Millisecond) {
		t.Error("another device was disconnected")
	}
	eventually(t, "the window has control", func() bool { _, i := a.status(shell.ID); return i.Controller == "" })

	// It can come back, but only to ask again.
	d = a.connect(key)
	if err := d.call("input", api.InputArgs{Watch: 1, Data: "x\r"}, nil); err == nil || err.Code != api.UnknownDevice {
		t.Errorf("%+v", err)
	}

	if err := a.server.ReplaceKey(); err != nil {
		t.Fatal(err)
	}
	if !d.hasEnded(time.Second) || !other.hasEnded(time.Second) || len(a.access.Devices()) != 0 {
		t.Error("a device is left")
	}
}

// A client that does not read must not delay the removal, or the end of the server.
func TestRemovedWhileBlocked(t *testing.T) {
	endsWhileBlocked(t, func(a *app, id string) error { return a.server.Remove(id) })
}

func TestClosedWhileBlocked(t *testing.T) {
	endsWhileBlocked(t, func(a *app, _ string) error { a.server.Close(); return nil })
}

func endsWhileBlocked(t *testing.T, end func(a *app, id string) error) {
	t.Helper()
	a := newApp(t)
	a.useFakeShell()
	shell := a.terminal(a.project(), session.Shell)
	key := newKey(t)
	info, err := a.access.Add(key.Public().(ed25519.PublicKey), "Laptop")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := a.begin(caller)
	tls, err := wire.Client(t.Context(), raw, key, func(ed25519.PublicKey) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := wire.Greet(tls, api.Hello("x")); err != nil {
		t.Fatal(err)
	}
	w := wire.NewWriter(tls, wire.MaxToHost)
	now := time.Now().UnixMilli()
	_ = w.JSON(api.Request{ID: 1, Op: "watch", Args: marshal(api.WatchArgs{Watch: 1, Terminal: shell.ID})})
	_ = w.JSON(api.Request{Op: api.Ack, Args: marshal(api.AckArgs{Bytes: 1 << 30})})
	_ = w.JSON(api.Request{ID: 2, Op: "input", At: now, Args: marshal(api.InputArgs{Watch: 1, Data: fakecli.Flood})})
	time.Sleep(500 * time.Millisecond)
	start := time.Now()
	if err := end(a, info.ID); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 500*time.Millisecond {
		t.Error("it took", took)
	}
	eventually(t, "the connection is gone", func() bool { a.server.mu.Lock(); defer a.server.mu.Unlock(); return len(a.server.conns) == 0 })
	if took := time.Since(start); took > time.Second {
		t.Error("it took", took)
	}
}

// Both computers see the same after everything that a device does.
func TestOwnerFromElsewhere(t *testing.T) {
	a := newApp(t)
	d, _ := a.approved("Laptop")
	d.must("projects", struct{}{}, nil)
	latest := func() (list []session.Project) {
		d.mu.Lock()
		defer d.mu.Unlock()
		for _, m := range d.events {
			if m.Event == api.Projects {
				list = nil
				if err := json.Unmarshal(m.Data, &list); err != nil {
					t.Fatal(err)
				}
			}
		}
		return list
	}
	same := func(what string) {
		t.Helper()
		eventually(t, "both have the same after "+what, func() bool {
			want := a.manager.Projects()
			for _, p := range want {
				for i := range p.Terminals {
					p.Terminals[i].LastMessage = ""
				}
			}
			return string(marshal(latest())) == string(marshal(want))
		})
	}

	const secret = "correct-horse-battery"
	path := t.TempDir()
	var p session.Project
	d.must("create-project", api.ProjectArgs{Name: "work", Path: path}, &p)
	d.must("rename-project", api.ProjectArgs{ProjectID: p.ID, Name: "far"}, nil)
	d.must("move-project", api.MoveArgs{ProjectID: p.ID, Pinned: true}, nil)
	d.must("change-folder", api.ProjectArgs{ProjectID: p.ID, Path: t.TempDir()}, nil)
	same("changing the project")
	if got := a.manager.Projects(); got[0].Name != "far" || !got[0].Pinned || got[0].Path == path {
		t.Errorf("%+v", got)
	}

	var cli session.Info
	d.must("start", api.StartArgs{ProjectID: p.ID, Kind: session.Claude, PermissionMode: "manual"}, &cli)
	is := func(want session.Status) func() bool {
		return func() bool { s, _ := a.status(cli.ID); return s == want }
	}
	eventually(t, "the CLI is ready", is(session.Idle))
	var w api.WatchResult
	d.must("watch", api.WatchArgs{Watch: 9, Terminal: cli.ID}, &w)
	eventually(t, "the screen arrives", func() bool { return d.shows(9, "FAKE source=startup") })
	if err := d.call("watch", api.WatchArgs{Watch: 9, Terminal: cli.ID}, nil); err == nil {
		t.Error("a number was used twice")
	}

	// A permission dialog is answered by typing.
	d.must("input", api.InputArgs{Watch: 9, Data: "need permission\r"}, nil)
	eventually(t, "the CLI asks", is(session.Permission))
	same("the question")
	eventually(t, "the question is shown", func() bool { return d.shows(9, "Allow rm x?") })
	d.must("input", api.InputArgs{Watch: 9, Data: "y\r"}, nil)
	eventually(t, "the CLI goes on", is(session.Idle))
	same("the answer")

	// Whoever types decides on the size.
	if _, i := a.status(cli.ID); i.Controller != w.Viewer {
		t.Errorf("control is with %q", i.Controller)
	}
	var resized bool
	d.must("resize", api.SizeArgs{Watch: 9, Cols: 91, Rows: 31}, &resized)
	if !resized {
		t.Error("the size was not changed")
	}

	// What the terminal of a device sends by itself is not typing, so it does not take control back.
	window, err := a.manager.Watch(cli.ID, sessions.WatchOptions{Local: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.manager.TakeControl(cli.ID, window.ID()); err != nil {
		t.Fatal(err)
	}
	d.must("input", api.InputArgs{Watch: 9, Data: "\x1b[I"}, nil)
	d.must("input", api.InputArgs{Watch: 9, Data: "\x1b[<35;4;7M\x1b[O"}, nil)
	if _, i := a.status(cli.ID); i.Controller != "" {
		t.Errorf("control is with %q", i.Controller)
	}
	window.Close()

	// An agent that asks to press Enter gets one answer, for the question that was shown.
	if _, err := a.manager.Type("far/claude", secret); err != nil {
		t.Fatal(err)
	}
	go a.manager.Submit(t.Context(), "far/claude")
	eventually(t, "the agent asks", is(session.Confirm))
	_, i := a.status(cli.ID)
	if err := d.call("confirm", api.ConfirmArgs{Terminal: cli.ID, ConfirmID: "old", OK: true}, nil); err == nil || !is(session.Confirm)() {
		t.Error("an old answer was used")
	}
	d.must("confirm", api.ConfirmArgs{Terminal: cli.ID, ConfirmID: i.ConfirmID, OK: true}, nil)
	eventually(t, "the text was sent", func() bool { return d.shows(9, secret) && is(session.Idle)() })

	// The program ends, and the conversation is continued.
	d.must("input", api.InputArgs{Watch: 9, Data: "exit\r"}, nil)
	eventually(t, "the program ended", is(session.Ended))
	ended := func() bool {
		d.mu.Lock()
		defer d.mu.Unlock()
		return slices.ContainsFunc(d.events, func(m api.Message) bool { return m.Event == api.End })
	}
	eventually(t, "the watch ended", ended)
	if err := d.call("input", api.InputArgs{Watch: 9, Data: "x"}, nil); err == nil {
		t.Error("typed into nothing")
	}
	d.must("open", api.OfTerminal{Terminal: cli.ID}, &cli)
	eventually(t, "the CLI is ready", is(session.Idle))
	d.must("remove", api.OfTerminal{Terminal: cli.ID}, nil)
	d.must("start", api.StartArgs{ProjectID: p.ID, Kind: session.Shell, Name: "sh"}, nil)
	same("opening a shell")

	var models []session.Model
	d.must("models", api.ModelsArgs{Kind: session.Claude}, &models)
	var defaults api.Defaults
	d.must("defaults", struct{}{}, &defaults)
	if len(models) != 1 || defaults.Kind != session.Codex || defaults.Claude.Model != "opus" {
		t.Error(models, defaults)
	}
	d.must("remove-project", api.ProjectArgs{ProjectID: p.ID}, nil)
	same("removing the project")
	if n := len(a.manager.Projects()); n != 0 {
		t.Error(n, "projects")
	}

	d.raw.Close()
	eventually(t, "the end is in the log", func() bool { return slices.Contains(a.log(), "disconnect=ok Laptop") })
	log := a.log()
	for _, want := range []string{
		"connect=ok Laptop", "create-project=ok Laptop", "rename-project=ok Laptop work", "start=ok Laptop far",
		"watch=ok Laptop far/claude", "unwatch=ok Laptop far/claude", "confirm=ok Laptop far/claude", "confirm=failed Laptop far/claude",
		"open=ok Laptop far/claude", "remove=ok Laptop far/claude", "remove-project=ok Laptop far",
	} {
		if !slices.Contains(log, want) {
			t.Errorf("%q is not in the log:\n%s", want, strings.Join(log, "\n"))
		}
	}
	body, err := os.ReadFile(filepath.Join(a.folder, "access.log"))
	if err != nil {
		t.Fatal(err)
	}
	key, err := os.ReadFile(filepath.Join(a.folder, "host.key"))
	if err != nil {
		t.Fatal(err)
	}
	for _, hidden := range []string{secret, "need permission", "rm x", "FAKE", d.tls.Code, strings.Split(string(key), "\n")[1]} {
		if strings.Contains(string(body), hidden) {
			t.Errorf("%q is in the log", hidden)
		}
	}
}

func TestLateRequests(t *testing.T) {
	a := newApp(t)
	p := a.project()
	shell := a.terminal(p, session.Shell)
	d, info := a.approved("Laptop")
	a.allow(info, access.AgentsAll)
	var pong api.Pong
	d.must(api.Ping, nil, &pong)
	if off := time.Since(time.UnixMilli(pong.Now)).Abs(); off > time.Second {
		t.Error("the clock is off by", off)
	}
	d.must("watch", api.WatchArgs{Watch: 1, Terminal: shell.ID}, nil)
	all := a.everything(p, shell.ID)
	for name, o := range ops {
		if forScreen(name) {
			continue // see TestLateScreenRequests
		}
		for _, at := range []time.Time{time.Now().Add(-6 * time.Second), time.Now().Add(6 * time.Second), time.UnixMilli(0)} {
			err := d.callAt(at, name, all[name], nil)
			if refused := err != nil && err.Code == api.Stale; refused == o.late {
				t.Errorf("%s: %+v", name, err)
			}
		}
	}
	if s, _ := a.status(shell.ID); s != session.Running || len(a.manager.Projects()) != 1 {
		t.Error("something was done", s)
	}
}

// Output that a device does not read must not keep an answer from arriving.
func TestAnswersComeBeforeOutput(t *testing.T) {
	a := newApp(t)
	a.useFakeShell()
	shell := a.terminal(a.project(), session.Shell)
	d, _ := a.approved("Laptop")
	d.logOutput(1)
	d.must("watch", api.WatchArgs{Watch: 1, Terminal: shell.ID}, nil)
	eventually(t, "the shell is ready", func() bool { return d.shows(1, fakecli.Prompt) })
	d.must("input", api.InputArgs{Watch: 1, Data: fakecli.Flood}, nil)
	arrives(t, 4*window, func() int { return d.received(1) })
	var slowest time.Duration
	for range 100 {
		start := time.Now()
		d.must(api.Ping, nil, nil)
		slowest = max(slowest, time.Since(start))
	}
	if slowest > time.Second {
		t.Error("an answer took", slowest)
	}
	d.must("input", api.InputArgs{Watch: 1, Data: "\x03"}, nil)
	d.must("input", api.InputArgs{Watch: 1, Data: "echo do''ne\r"}, nil)
	eventually(t, "the shell goes on", func() bool { return d.shows(1, "done") })
}

func TestTooManyConnections(t *testing.T) {
	a := newApp(t)
	owner, _ := a.approved("Laptop")
	var strangers []*device
	for range maxStrangers {
		strangers = append(strangers, a.connect(newKey(t)))
	}
	eventually(t, "all are connected", func() bool {
		a.server.mu.Lock()
		defer a.server.mu.Unlock()
		return len(a.server.conns) == 1+maxStrangers
	})
	if !a.connect(newKey(t)).hasEnded(2 * time.Second) {
		t.Error("there is no limit for devices that are not approved")
	}
	more, _ := a.approved("Desktop")
	more.must(api.Ping, nil, nil)
	owner.must("projects", struct{}{}, nil)
	strangers[0].must(api.Ping, nil, nil)

	// A connection that sends nothing, or nothing that makes sense, uses a slot only for a while.
	for range 2 * maxConns {
		if conn, err := net.Dial("unix", a.socket); err == nil {
			defer conn.Close()
		}
	}
	owner.must("projects", struct{}{}, nil)

	if _, err := strangers[0].tls.Write([]byte("\x00\x00\x00\x02\x01hi")); err != nil {
		t.Fatal(err)
	}
	if !strangers[0].hasEnded(2 * time.Second) {
		t.Error("a frame that no client sends was accepted")
	}
	if err := wire.NewWriter(strangers[1].tls, 100).JSON(map[string]any{"id": 1, "op": "ping", "force": true}); err != nil {
		t.Fatal(err)
	}
	if !strangers[1].hasEnded(2 * time.Second) {
		t.Error("an unknown field was accepted")
	}
}

func TestUnknownArguments(t *testing.T) {
	a := newApp(t)
	p := a.project()
	d, _ := a.approved("Laptop")
	for _, args := range []any{
		map[string]any{"projectId": p.ID, "kind": "shell", "cwd": "/"},
		map[string]any{"projectId": p.ID, "kind": "shell", "sandbox": true},
		map[string]any{"kind": "shell"},
		"shell",
	} {
		if err := d.call("start", args, nil); err == nil || err.Code != api.Failed {
			t.Errorf("%v: %+v", args, err)
		}
	}
	if n := len(a.manager.Projects()[0].Terminals); n != 0 {
		t.Error(n, "terminals")
	}
}

func TestVersionsThatDoNotWork(t *testing.T) {
	a := newApp(t)
	raw, _ := a.begin(caller)
	tls, err := wire.Client(t.Context(), raw, newKey(t), func(ed25519.PublicKey) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	later := api.Hello("client-9")
	later.Protocol = wire.Range{Min: 8, Max: 9}
	_, _, err = wire.Greet(tls, later)
	var version *wire.VersionError
	if !errors.As(err, &version) || version.Theirs.App != "host-1" {
		t.Fatal(err)
	}
	if _, err := tls.Read(make([]byte, 1)); err == nil {
		t.Error("still connected")
	}
}

func TestClosedServer(t *testing.T) {
	a := newApp(t)
	d, _ := a.approved("Laptop")
	d.must(api.Ping, nil, nil)
	if err := a.server.OpenEnrolment(); err != nil {
		t.Fatal(err)
	}
	a.server.Close()
	if !d.hasEnded(time.Second) {
		t.Error("still connected after a second")
	}
	if a.server.OpenEnrolment() == nil || a.server.State().Enrolment != nil {
		t.Error("devices can still be added")
	}
}

// Once Close has returned, the log is complete, and nothing uses its folder anymore.
func TestNothingIsLoggedAfterClose(t *testing.T) {
	// Without waiting, some of these rounds miss the end of a connection.
	for range 20 {
		a := newApp(t)
		for _, name := range []string{"Laptop", "Desktop"} {
			d, _ := a.approved(name)
			d.must(api.Ping, nil, nil)
		}
		a.server.Close()
		if log := a.log(); !slices.Contains(log, "disconnect=ok Laptop") || !slices.Contains(log, "disconnect=ok Desktop") {
			t.Fatalf("the end of a connection is not in the log: %q", log)
		}
	}

	// A request that is still running when its connection ends.
	a := newApp(t)
	models := ops["models"]
	defer func() { ops["models"] = models }()
	busy := make(chan struct{})
	ops["models"] = op{late: true, run: func(c *conn, _ api.Request) (any, error) {
		close(busy)
		<-c.done
		time.Sleep(50 * time.Millisecond)
		c.server.cfg.Access.Log.Add(c.event("models", "ok"))
		return nil, nil
	}}
	d, _ := a.approved("Laptop")
	go d.call("models", nil, nil)
	<-busy
	a.server.Close()
	if log := a.log(); !slices.Contains(log, "models=ok Laptop") {
		t.Errorf("the end of a request is not in the log: %q", log)
	}
}

// A request that never ends, and one that closes the server itself, must not keep the app from quitting.
func TestCloseDoesNotHang(t *testing.T) {
	a := newApp(t)
	models := ops["models"]
	defer func() { ops["models"] = models }()
	closing, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	ops["models"] = op{late: true, run: func(c *conn, _ api.Request) (any, error) {
		close(closing)
		c.server.Close()
		<-release
		return nil, nil
	}}
	d, _ := a.approved("Laptop")
	go d.call("models", nil, nil)
	<-closing
	start := time.Now()
	var both sync.WaitGroup
	for range 2 {
		both.Go(a.server.Close)
	}
	if !d.hasEnded(time.Second) {
		t.Error("still connected after a second")
	}
	a.server.State()
	a.server.Changed()
	if took := time.Since(start); took > closeTimeout/2 {
		t.Error("Close blocks the server", took)
	}
	both.Wait()
	if took := time.Since(start); took > closeTimeout+time.Second {
		t.Error("it took", took)
	}
}

// A request that waits its turn must not run once the device was removed.
func TestRemovedWhileWaiting(t *testing.T) {
	a := newApp(t)
	d, info := a.approved("Laptop")
	models := ops["models"]
	release, busy := make(chan struct{}), make(chan struct{}, maxRunning)
	ops["models"] = op{late: true, run: func(*conn, api.Request) (any, error) {
		busy <- struct{}{}
		<-release
		return nil, nil
	}}
	defer func() { ops["models"] = models }()
	for range maxRunning {
		go d.call("models", nil, nil)
	}
	for range maxRunning {
		<-busy
	}
	answer := make(chan *api.Error, 1)
	go func() { answer <- d.call("create-project", api.ProjectArgs{Name: "late", Path: t.TempDir()}, nil) }()
	time.Sleep(200 * time.Millisecond) // until it has arrived
	// Without closing the connection, which would hide this.
	if err := a.access.Remove(info.ID); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-answer; err == nil || err.Code != api.UnknownDevice {
		t.Errorf("%+v", err)
	}
	if n := len(a.manager.Projects()); n != 0 {
		t.Error("it was done", n)
	}
}

func TestAskingAgainAndAgainIsLoggedOnce(t *testing.T) {
	a := newApp(t)
	d := a.connect(newKey(t))
	for range 20 {
		if err := d.call(api.Enroll, api.EnrollArgs{Name: "x"}, nil); err == nil || err.Code != api.EnrollClosed {
			t.Fatalf("%+v", err)
		}
	}
	if log := a.log(); len(log) != 1 {
		t.Errorf("%q", log)
	}
}
