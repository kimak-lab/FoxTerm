//go:build !windows

package editorgate_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"foxterm/internal/adapter/editorgate"
	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/client"
	"foxterm/internal/adapter/remote/h3"
	"foxterm/internal/adapter/remote/host"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/editor"
	"foxterm/internal/infra/agentcli"
	localgate "foxterm/internal/infra/editorgate"
	"foxterm/internal/infra/editorhost"
	"foxterm/internal/infra/files"
	"foxterm/internal/infra/hostkeys"
	"foxterm/internal/infra/local"
	"foxterm/internal/infra/procenv"
	"foxterm/internal/usecase/devices"
	"foxterm/internal/usecase/sessions"
)

// TestMain also lets the test binary be FoxTerm for ssh, and an editor that starts ssh.
func TestMain(m *testing.M) {
	if len(os.Args) == 4 && os.Args[1] == localgate.ProxyCommand {
		if err := localgate.RunProxy(os.Args[2], os.Args[3], os.Stdin, os.Stdout); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	if len(os.Args) > 2 && os.Args[1] == "run-as-editor" {
		cmd := exec.Command(os.Args[2], os.Args[3:]...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			os.Exit(max(cmd.ProcessState.ExitCode(), 1))
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

type world struct {
	t      *testing.T
	gate   *editorgate.Gate
	host   *host.Server
	device string
	config string // of ssh
	code   string // the program of the editor
	home   string // on the host
	log    chan access.Event
}

// newWorld has two computers with the real parts, connected over HTTP/3, and the real ssh.
func newWorld(t *testing.T) *world {
	if _, err := exec.LookPath("ssh"); err != nil {
		t.Skip(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	// Short, because the path of a socket is limited.
	dir, err := os.MkdirTemp("", "gate")
	must(err)
	dir, err = filepath.EvalSymlinks(dir)
	must(err)
	t.Cleanup(func() { os.RemoveAll(dir) })
	w := &world{t: t, home: filepath.Join(dir, "home"), log: make(chan access.Event, 100)}
	must(os.Mkdir(w.home, 0o700))
	t.Setenv("HOME", w.home)

	store, err := devices.Open(hostkeys.Vault(filepath.Join(dir, "host")))
	must(err)
	manager, err := sessions.NewManager(sessions.Config{Ports: local.Ports(agentcli.Config{})})
	must(err)
	env := []string{"HOME=" + w.home, "PATH=/usr/local/bin:/usr/bin:/bin", "SHELL=/bin/sh"}
	w.host = host.New(host.Config{Manager: manager, Access: store, Files: files.System{}, Addrs: local.Addrs, App: "host",
		Editors: editorhost.System{Env: env}, Defaults: func() api.Defaults { return api.Defaults{} }})
	listener, err := h3.Listen(h3.Options{Address: "127.0.0.1:0", Knock: func(netip.Addr) bool { return true }, Admit: func(netip.Addr, netip.Addr) error { return nil }})
	must(err)
	go w.host.Serve(listener)

	folder := hostkeys.Vault(filepath.Join(dir, "client"))
	key, err := folder.DeviceKey()
	must(err)
	device, err := store.Add(key.Public().(ed25519.PublicKey), "Laptop")
	must(err)
	w.device = device.ID
	hosts, err := client.OpenHosts(folder)
	must(err)
	must(hosts.Put(client.Host{ID: "k7", Name: "Desktop", Address: "desktop", Key: store.Key().Public().(ed25519.PublicKey)}))
	computers := client.NewComputers(client.ComputersConfig{Folder: folder, App: "client", OnChange: func() {},
		Open: func(ctx context.Context, _ string) (net.Conn, error) {
			return h3.Dial(ctx, listener.Addr().(*net.UDPAddr))
		}})
	must(computers.Start())

	// The editor is a copy, so that its path differs from the one of FoxTerm.
	exe, err := os.Executable()
	must(err)
	exe, err = filepath.EvalSymlinks(exe)
	must(err)
	w.code = filepath.Join(dir, "apps", "code", "code")
	must(os.MkdirAll(filepath.Dir(w.code), 0o700))
	body, err := os.ReadFile(exe)
	must(err)
	must(os.WriteFile(w.code, body, 0o700))

	w.config = filepath.Join(dir, "ssh_config")
	socket := filepath.Join(dir, "s")
	settings := localgate.SSHConfig{Folder: filepath.Join(dir, "ssh"), User: w.config, Program: exe, Socket: socket}
	w.gate, err = editorgate.New(editorgate.Config{
		Listen: func() (net.Listener, error) { return localgate.Listen(socket) },
		Origin: func(c net.Conn) (editor.Origin, string, error) {
			chain, err := localgate.Chain(c, func(int) bool { return false })
			if err != nil {
				return editor.Origin{}, "", err
			}
			// What has started the tests does not count: it can be a session of an AI CLI.
			if i := slices.IndexFunc(chain, func(p editor.Program) bool { return p.PID == os.Getpid() }); i >= 0 {
				chain = chain[:i]
			}
			o, err := editor.FindOrigin(chain, filepath.ToSlash(exe), localgate.Roots([]editor.Editor{{ID: editor.VSCode, Path: w.code}}))
			return o, "", err
		},
		Connect: func(ctx context.Context, computer string, id editor.ID, again bool) (editorgate.Link, error) {
			c, err := computers.Get(computer)
			if err != nil {
				return nil, err
			}
			link, err := c.OpenEditor(ctx, id, again)
			if client.IsEditorStopped(err) {
				return nil, editorgate.ErrStopped
			} else if err != nil {
				return nil, err
			}
			return link, nil
		},
		Settings: settings.Set, Name: computers.Name, Log: func(e access.Event) { w.log <- e }, OnChange: func() {},
	})
	must(err)
	must(w.gate.SetComputers([]string{"k7"}))
	t.Cleanup(func() {
		if t.Failed() {
			for len(w.log) > 0 {
				t.Logf("%+v", <-w.log)
			}
		}
	})
	t.Cleanup(func() { w.gate.Close(); computers.Close(); w.host.Close(); listener.Close(); manager.Shutdown() })
	return w
}

// ssh returns a command that runs a program of ssh, from the editor or from somewhere else.
func (w *world) ssh(fromEditor bool, program string, args ...string) *exec.Cmd {
	if program != "sh" {
		args = append([]string{"-F", w.config, "-o", "BatchMode=yes"}, args...)
	}
	cmd := exec.Command(program, args...)
	if fromEditor {
		cmd = exec.Command(w.code, append([]string{"run-as-editor", program}, args...)...)
	}
	cmd.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, procenv.ChildMarker+"=") })
	return cmd
}

func (w *world) click() {
	w.t.Helper()
	if _, err := w.gate.Allow("k7", editor.VSCode); err != nil {
		w.t.Fatal(err)
	}
}

func TestEditorOverHTTP3(t *testing.T) {
	w := newWorld(t)
	name := editor.Alias("k7")

	// The owner of the host has not allowed it yet.
	w.click()
	if out, err := w.ssh(true, "ssh", name, "true").CombinedOutput(); err == nil {
		t.Errorf("it works without the permission of the host: %s", out)
	}
	if err := w.host.SetEditors(w.device, true); err != nil {
		t.Fatal(err)
	}

	w.click()
	cmd := w.ssh(true, "ssh", name, `cat; echo "$HOME"; echo wrong >&2; exit 7`)
	cmd.Stdin = strings.NewReader("typed ")
	var out, wrong bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &wrong
	_ = cmd.Run()
	if cmd.ProcessState.ExitCode() != 7 || out.String() != "typed "+w.home+"\n" || wrong.String() != "wrong\n" {
		t.Errorf("%d %q %q", cmd.ProcessState.ExitCode(), &out, &wrong)
	}

	// A lot of data in both directions, over the windows of the streams.
	w.click()
	large := bytes.Repeat([]byte("0123456789abcde\n"), 1<<19)
	cmd = w.ssh(true, "ssh", name, "cat")
	cmd.Stdin = bytes.NewReader(large)
	start := time.Now()
	if got, err := cmd.Output(); err != nil || !bytes.Equal(got, large) {
		t.Errorf("%d of %d bytes came back: %v", len(got), len(large), err)
	}
	t.Logf("%d MB there and back in %v", len(large)>>20, time.Since(start).Round(time.Millisecond))

	w.click()
	if got, err := w.ssh(true, "ssh", "-tt", name, "tty; echo $TERM").CombinedOutput(); err != nil || !strings.Contains(string(got), "/dev/") {
		t.Errorf("%q %v", got, err)
	}

	if _, err := exec.LookPath("sftp"); err == nil {
		file := filepath.Join(t.TempDir(), "local.txt")
		_ = os.WriteFile(file, []byte("text"), 0o600)
		w.click()
		cmd = w.ssh(true, "sftp", "-b", "-", name)
		cmd.Stdin = strings.NewReader("put " + file + " there.txt\n")
		got, err := cmd.CombinedOutput()
		if body, _ := os.ReadFile(filepath.Join(w.home, "there.txt")); string(body) != "text" {
			t.Errorf("%q %v: %s", body, err, got)
		}
	}

	web := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(rw, "page") }))
	defer web.Close()
	u, _ := url.Parse(web.URL)
	w.click()
	cmd = w.ssh(true, "ssh", "-W", u.Host, name)
	cmd.Stdin = strings.NewReader("GET / HTTP/1.0\r\n\r\n")
	if got, err := cmd.Output(); !strings.HasSuffix(string(got), "page") {
		t.Errorf("%q %v", got, err)
	}
}

func TestWhoGetsIn(t *testing.T) {
	w := newWorld(t)
	name := editor.Alias("k7")
	if err := w.host.SetEditors(w.device, true); err != nil {
		t.Fatal(err)
	}
	w.click()
	if out, err := w.ssh(true, "ssh", name, "true").CombinedOutput(); err != nil {
		t.Fatalf("the editor does not get in: %v %s", err, out)
	}
	<-w.log
	refused := func(what string, cmd *exec.Cmd, why error) {
		t.Helper()
		w.click()
		if out, err := cmd.CombinedOutput(); err == nil {
			t.Errorf("%s got in: %s", what, out)
		}
		select {
		case e := <-w.log:
			if !strings.HasPrefix(e.Result, "refused: "+why.Error()) {
				t.Errorf("%s: %s", what, e.Result)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("%s is not in the log", what)
		}
	}
	refused("a script", w.ssh(false, "ssh", name, "true"), editor.ErrNotEditor)
	refused("a shell", w.ssh(false, "sh", "-c", "ssh -F '"+w.config+"' "+name+" true; exit $?"), editor.ErrNotEditor)
	agent := w.ssh(true, "ssh", name, "true")
	agent.Env = append(agent.Env, procenv.ChildMarker+"=1")
	if procenv.Marked(os.Getpid()) || markable(t) {
		refused("an agent", agent, editor.ErrFromAgent)
	}
}

// markable reports whether this system tells the environment of other programs.
func markable(t *testing.T) bool {
	t.Helper()
	cmd := exec.Command("sleep", "5")
	cmd.Env = append(os.Environ(), procenv.ChildMarker+"=1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	time.Sleep(50 * time.Millisecond)
	return procenv.Marked(cmd.Process.Pid)
}

// Either user can stop it, at once.
func TestStopOnBothComputers(t *testing.T) {
	w := newWorld(t)
	name := editor.Alias("k7")
	if err := w.host.SetEditors(w.device, true); err != nil {
		t.Fatal(err)
	}
	for who, stop := range map[string]func(){
		"here":  func() { w.gate.Stop("k7") },
		"there": func() { w.host.StopEditors(w.device) },
		"right": func() { _ = w.host.SetEditors(w.device, false) },
	} {
		if err := w.host.SetEditors(w.device, true); err != nil {
			t.Fatal(err)
		}
		w.click()
		cmd := w.ssh(true, "ssh", name, "echo ready; cat")
		in, _ := cmd.StdinPipe()
		out, _ := cmd.StdoutPipe()
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		ready := make([]byte, 6)
		if _, err := io.ReadFull(out, ready); err != nil {
			t.Fatalf("%s: %v", who, err)
		}
		if n := len(w.host.State().Editors); n != 1 {
			t.Errorf("%s: the host shows %d editors", who, n)
		}
		start := time.Now()
		stop()
		_, _ = io.Copy(io.Discard, out)
		if _ = cmd.Wait(); time.Since(start) > 2*time.Second {
			t.Errorf("%s: it took %v", who, time.Since(start))
		}
		in.Close()
		for end := time.Now().Add(2 * time.Second); len(w.gate.State().Connections)+len(w.host.State().Editors) > 0; time.Sleep(10 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%s: it is still shown", who)
			}
		}
		if out, err := w.ssh(true, "ssh", name, "true").CombinedOutput(); err == nil {
			t.Errorf("%s: it connects again: %s", who, out)
		}
	}
}
