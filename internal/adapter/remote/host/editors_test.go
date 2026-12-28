package host

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/wire"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/editor"
)

// fakeEditorHost has programs that write back what they read, until the input ends or "exit" arrives.
type fakeEditorHost struct {
	mu   sync.Mutex
	runs []string
	open int
}

type fakeProcess struct {
	host     *fakeEditorHost
	in       *io.PipeReader
	inW      *io.PipeWriter
	out      *io.PipeReader
	outW     *io.PipeWriter
	terminal bool
	ended    chan struct{}
	close    sync.Once
	size     string
}

func (h *fakeEditorHost) Run(command string, t editor.Terminal) (editor.Process, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.runs = append(h.runs, command+"|"+t.Name)
	if command == "broken" {
		return nil, errors.New("It does not start.")
	}
	h.open++
	p := &fakeProcess{host: h, terminal: t.Name != "", ended: make(chan struct{})}
	p.in, p.inW = io.Pipe()
	p.out, p.outW = io.Pipe()
	go func() {
		_, _ = io.Copy(p.outW, p.in)
		_ = p.outW.Close()
		close(p.ended)
	}()
	return p, nil
}

func (h *fakeEditorHost) running() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.open
}

func (h *fakeEditorHost) Files(conn io.ReadWriteCloser) error {
	_, err := io.Copy(conn, conn)
	return err
}

func (p *fakeProcess) Stdin() io.WriteCloser { return p.inW }
func (p *fakeProcess) Stdout() io.Reader     { return p.out }
func (p *fakeProcess) Stderr() io.Reader {
	if p.terminal {
		return nil
	}
	return strings.NewReader("warning")
}
func (p *fakeProcess) Resize(cols, rows int) error { return nil }
func (p *fakeProcess) Wait() int                   { <-p.ended; return 7 }
func (p *fakeProcess) Close() {
	p.close.Do(func() {
		_, _ = p.inW.Close(), p.out.Close()
		p.host.mu.Lock()
		p.host.open--
		p.host.mu.Unlock()
	})
}

// editorDevice is a device whose editors may be used, if allowed.
func (a *app) editorDevice(allowed bool) (ed25519.PrivateKey, access.Device) {
	a.t.Helper()
	key := newKey(a.t)
	d, err := a.access.Add(key.Public().(ed25519.PublicKey), "Laptop")
	if err != nil {
		a.t.Fatal(err)
	}
	if allowed {
		if err := a.server.SetEditors(d.ID, true); err != nil {
			a.t.Fatal(err)
		}
	}
	return key, d
}

func (a *app) editorConn(key ed25519.PrivateKey) *device {
	a.t.Helper()
	d := a.connectAs(key, api.EditorHello("client-1"))
	d.withStreams(api.EditorWindow, api.EditorClose)
	return d
}

func (d *device) editorStream(args api.EditorOpenArgs) (*net.TCPConn, *api.Error) {
	d.t.Helper()
	near, far, err := tcpPair()
	if err != nil {
		d.t.Fatal(err)
	}
	d.t.Cleanup(func() { near.Close(); far.Close() })
	var answer <-chan api.Message
	mux := d.mux.Load()
	id, err := mux.Open(func(id uint32) (err error) {
		args.Stream = id
		answer, err = d.send(time.Now(), api.EditorOpen, args)
		return err
	})
	if err != nil {
		return nil, &api.Error{Code: "test", Message: err.Error()}
	}
	select {
	case m := <-answer:
		if m.Error != nil {
			_ = mux.Drop(id)
			return nil, m.Error
		}
	case <-d.ended:
		return nil, &api.Error{Code: "ended"}
	case <-time.After(20 * time.Second):
		d.t.Fatal("no answer to editor-open")
	}
	mux.Start(id, far)
	_ = near.SetDeadline(time.Now().Add(20 * time.Second))
	return near, nil
}

func withEditors(t *testing.T) (*app, *fakeEditorHost) {
	a, h := newApp(t), &fakeEditorHost{}
	a.server.cfg.Editors = h
	return a, h
}

// Without the permission of the owner, an editor gets nothing. It is off for a device that was just approved.
func TestEditorRights(t *testing.T) {
	a, h := withEditors(t)
	key, info := a.editorDevice(false)
	ops := []string{api.EditorCheck, api.EditorOn, api.EditorOpen, api.EditorWindow, api.EditorClose}
	all := a.everything(a.project(), "")
	usual, own := a.connect(key), a.editorConn(key)
	for _, op := range ops {
		for _, d := range []*device{usual, own} {
			if op == api.EditorCheck && d == own {
				continue
			}
			if err := d.call(op, all[op], nil); err == nil || err.Code != api.EditorsOff {
				t.Errorf("%s: %+v", op, err)
			}
		}
	}
	if err := a.server.SetEditors(info.ID, true); err != nil {
		t.Fatal(err)
	}
	usual.must(api.EditorCheck, struct{}{}, nil)
	// Only on a connection of its own, on which nothing else works.
	for _, op := range ops[1:] {
		if err := usual.call(op, all[op], nil); err == nil || err.Code != api.NoRight {
			t.Errorf("%s on the usual connection: %+v", op, err)
		}
	}
	for op, args := range all {
		if forEditor(op) {
			continue
		}
		if err := own.call(op, args, nil); err == nil || err.Code != api.NoRight {
			t.Errorf("%s on the connection of an editor: %+v", op, err)
		}
	}
	// editor-on comes first, and must not be late.
	if _, err := own.editorStream(api.EditorOpenArgs{Use: api.EditorRun}); err == nil {
		t.Error("a program runs before editor-on")
	}
	if err := own.callAt(time.Now().Add(-6*time.Second), api.EditorOn, all[api.EditorOn], nil); err == nil || err.Code != api.Stale {
		t.Errorf("%+v", err)
	}
	if err := own.call(api.EditorOn, api.EditorOnArgs{Editor: "/bin/sh"}, nil); err == nil {
		t.Error("an unknown editor is taken")
	}
	if len(h.runs) > 0 {
		t.Error("something ran", h.runs)
	}
	// Agents have no operation for this.
	for _, op := range access.Owner.Operations() {
		if strings.HasPrefix(op, access.AgentPrefix) && strings.Contains(op, "editor") {
			t.Errorf("agents have an operation for editors: %q", op)
		}
	}
}

func TestEditorStreams(t *testing.T) {
	a, h := withEditors(t)
	key, info := a.editorDevice(true)
	d := a.editorConn(key)
	d.must(api.EditorOn, api.EditorOnArgs{Editor: editor.Zed}, nil)
	if list := a.server.State().Editors; len(list) != 1 || list[0].DeviceID != info.ID || list[0].Editor != editor.Zed.Name() {
		t.Errorf("%+v", list)
	}

	conn, refused := d.editorStream(api.EditorOpenArgs{Use: api.EditorRun, Command: "secret command"})
	if refused != nil {
		t.Fatal(refused)
	}
	parts, sent := wire.NewParts(conn), bytes.Repeat([]byte("0123456789abcdef"), 1<<17)
	go func() {
		_ = parts.Size(100, 30)
		_ = parts.Copy(wire.PartInput, bytes.NewReader(sent))
		_ = parts.Write(wire.PartInputEnd, nil)
	}()
	var got, warnings []byte
	code := -1
	for code < 0 {
		kind, data, err := wire.ReadPart(conn)
		if err != nil {
			t.Fatal(err)
		}
		switch kind {
		case wire.PartOutput:
			got = append(got, data...)
		case wire.PartError:
			warnings = append(warnings, data...)
		case wire.PartExit:
			code = int(data[0])
		}
	}
	for {
		_, data, err := wire.ReadPart(conn)
		if err != nil {
			break
		}
		got = append(got, data...)
	}
	if code != 7 || !bytes.Equal(got, sent) || string(warnings) != "warning" {
		t.Errorf("%d, %d of %d bytes, %q", code, len(got), len(sent), warnings)
	}
	conn.Close()

	// The program loses its input and output when the editor is gone.
	conn, refused = d.editorStream(api.EditorOpenArgs{Use: api.EditorRun, Terminal: editor.Terminal{Name: "xterm"}})
	if refused != nil {
		t.Fatal(refused)
	}
	eventually(t, "one program", func() bool { return h.running() == 1 })
	conn.Close()
	eventually(t, "no program", func() bool { return h.running() == 0 })

	conn, refused = d.editorStream(api.EditorOpenArgs{Use: api.EditorFiles})
	if refused != nil {
		t.Fatal(refused)
	}
	_, _ = conn.Write([]byte("files"))
	_ = conn.CloseWrite()
	if body, err := io.ReadAll(conn); err != nil || string(body) != "files" {
		t.Errorf("%q %v", body, err)
	}

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		if c, err := l.Accept(); err == nil {
			_, _ = c.Write([]byte("port"))
			c.Close()
		}
	}()
	conn, refused = d.editorStream(api.EditorOpenArgs{Use: api.EditorDial, Port: l.Addr().(*net.TCPAddr).Port})
	if refused != nil {
		t.Fatal(refused)
	}
	if body, err := io.ReadAll(conn); err != nil || string(body) != "port" {
		t.Errorf("%q %v", body, err)
	}
	for _, args := range []api.EditorOpenArgs{{Use: "x"}, {Use: api.EditorDial}, {Use: api.EditorDial, Port: 70000}, {Use: api.EditorRun, Command: "broken"}} {
		if _, err := d.editorStream(args); err == nil {
			t.Errorf("%+v works", args)
		}
	}
	for _, line := range a.log() {
		if strings.Contains(line, "secret") {
			t.Error("the log has a command:", line)
		}
	}
	if !slices.ContainsFunc(a.log(), func(line string) bool { return strings.HasPrefix(line, "editor=ok") }) {
		t.Error(a.log())
	}
}

// The owner can stop them, and then they cannot come back by themselves.
func TestStopEditors(t *testing.T) {
	a, h := withEditors(t)
	key, info := a.editorDevice(true)
	on := func(again bool) (*device, *api.Error) {
		d := a.editorConn(key)
		return d, d.call(api.EditorOn, api.EditorOnArgs{Editor: editor.VSCode, Again: again}, nil)
	}
	start := func() *device {
		t.Helper()
		d, err := on(false)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := d.editorStream(api.EditorOpenArgs{Use: api.EditorRun}); err != nil {
			t.Fatal(err)
		}
		return d
	}
	usual := a.connect(key)
	for name, stop := range map[string]func(){
		"stop":  func() { a.server.StopEditors(info.ID) },
		"right": func() { _ = a.server.SetEditors(info.ID, false) },
	} {
		if err := a.server.SetEditors(info.ID, true); err != nil {
			t.Fatal(err)
		}
		d := start()
		stop()
		select {
		case <-d.ended:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: it goes on", name)
		}
		if !d.lastEvent(api.EditorStopped, &struct{}{}) {
			t.Errorf("%s: the device was not told", name)
		}
		eventually(t, "the program is gone", func() bool { return h.running() == 0 })
		if _, err := on(true); err == nil {
			t.Errorf("%s: it came back", name)
		}
	}
	usual.must("projects", struct{}{}, nil) // the rest of the device goes on
	if err := a.server.SetEditors(info.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := on(true); err == nil || err.Code != api.EditorTurnedOff {
		t.Errorf("%+v", err)
	}
	start()
	if _, err := on(true); err != nil {
		t.Errorf("not again after the user has opened a project: %+v", err)
	}

	// A device that is removed loses its editors at once.
	d := start()
	if err := a.server.Remove(info.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case <-d.ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the editor of a removed device goes on")
	}
}
