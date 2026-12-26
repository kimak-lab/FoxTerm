package connect

import (
	"bufio"
	"bytes"
	"crypto/ed25519"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/host"
	"foxterm/internal/adapter/remote/wire"
	"foxterm/internal/infra/agentcli"
	localfiles "foxterm/internal/infra/files"
	"foxterm/internal/infra/hostkeys"
	"foxterm/internal/infra/local"
	"foxterm/internal/infra/procenv"
	"foxterm/internal/infra/socket"
	"foxterm/internal/usecase/devices"
	"foxterm/internal/usecase/sessions"
)

// This test binary also acts as "foxterm connect".
func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == "connect" {
		app, remote, err := socket.Find()
		if err == nil {
			err = Run(os.Stdin, os.Stdout, Options{App: app, Remote: remote, SSH: os.Getenv("SSH_CONNECTION"),
				// Not InChild, because the tests can run in a session too.
				Child: os.Getenv(procenv.ChildMarker) != ""})
		}
		if err != nil {
			panic(err)
		}
		return
	}
	os.Exit(m.Run())
}

const (
	ssh   = "100.64.77.2 50000 100.64.77.1 22"
	greet = "hello from the client"
)

// where sets up empty folders, and returns the environment that leads to them.
func where(t *testing.T) (env []string, folder string) {
	t.Helper()
	// Short, because the path of a socket is limited to about 104 bytes.
	base, err := os.MkdirTemp("", "aci")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(base) })
	t.Setenv("XDG_RUNTIME_DIR", base)
	t.Setenv("FOXTERM_SOCKET", "f")
	t.Setenv(procenv.ChildMarker, "")
	return append(os.Environ(), "GORACE=atexit_sleep_ms=0"), filepath.Join(base, "f")
}

func command(t *testing.T, env []string, ssh string) *exec.Cmd {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "connect")
	cmd.Env = append(env, "SSH_CONNECTION="+ssh)
	return cmd
}

// status runs the command until it ends by itself.
func status(t *testing.T, env []string, ssh string) string {
	t.Helper()
	cmd := command(t, env, ssh)
	in, err := cmd.StdinPipe() // stays open, as it does with ssh
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, os.Stderr
	start := time.Now()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stop := time.AfterFunc(10*time.Second, func() { _ = cmd.Process.Kill() })
	defer stop.Stop()
	if err := cmd.Wait(); err != nil {
		t.Error(err)
	}
	if took := time.Since(start); took > 4*time.Second {
		t.Error("it took", took)
	}
	return out.String()
}

func listen(t *testing.T, path string) net.Listener {
	t.Helper()
	l, err := host.Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return l
}

func want(t *testing.T, got string, status api.Status) {
	t.Helper()
	if got != "FOXTERM-CONNECT 1 "+string(status)+"\n" {
		t.Errorf("got %q, want %s", got, status)
	}
}

func TestWithoutTheApp(t *testing.T) {
	env, folder := where(t)
	want(t, status(t, env, ssh), api.NotRunning)
	if _, err := os.Stat(folder); !os.IsNotExist(err) {
		t.Error("a folder was created", err)
	}

	// Sockets of an app that was killed.
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"control.sock", "remote.sock"} {
		l := listen(t, filepath.Join(folder, name))
		l.(*net.UnixListener).SetUnlinkOnClose(false)
		l.Close()
	}
	want(t, status(t, env, ssh), api.NotRunning)
	if list, err := os.ReadDir(folder); err != nil || len(list) != 2 {
		t.Error("something was created", list, err)
	}
}

func TestWhileOff(t *testing.T) {
	env, folder := where(t)
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	listen(t, filepath.Join(folder, "control.sock"))
	want(t, status(t, env, ssh), api.Off)
}

// An app that hangs, or that is something else, must not keep the client waiting.
func TestStrangeApp(t *testing.T) {
	env, folder := where(t)
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	l := listen(t, filepath.Join(folder, "remote.sock"))
	want(t, status(t, env, ssh), api.NotRunning)
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			_, _ = io.WriteString(conn, strings.Repeat("x", 100))
		}
	}()
	want(t, status(t, env, ssh), api.NotRunning)
}

func TestWithTheApp(t *testing.T) {
	env, folder := where(t)
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	manager, err := sessions.NewManager(sessions.Config{Ports: local.Ports(agentcli.Config{})})
	if err != nil {
		t.Fatal(err)
	}
	devices, err := devices.Open(hostkeys.Vault(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	server := host.New(host.Config{Manager: manager, Access: devices, App: "host", Files: localfiles.System{}, Addrs: local.Addrs})
	go server.Serve(listen(t, filepath.Join(folder, "remote.sock")))

	for _, ssh := range []string{"", "8.8.8.8 1 192.168.1.1 22", "127.0.0.1 1 127.0.0.1 22", "::1 1 ::1 22", "192.168.1.9 1 192.168.1.9 22", "100.64.77.2", "x x x x"} {
		want(t, status(t, env, ssh), api.Address)
	}
	want(t, status(t, append(env, procenv.ChildMarker+"=1"), ssh), api.InSession)

	// Bytes pass in both directions, so both ends agree on a key.
	cmd := command(t, env, ssh)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	r := bufio.NewReader(out)
	line, err := r.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	want(t, line, api.OK)
	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := wire.Client(t.Context(), wire.Stdio(io.NopCloser(r), in), key, wire.Pin(devices.Key().Public().(ed25519.PublicKey)))
	if err != nil {
		t.Fatal(err)
	}
	if _, hello, err := wire.Greet(conn, api.Hello("x")); err != nil || hello.App != "host" {
		t.Error(hello, err)
	}

	// The command ends when the app ends the connection.
	server.Close()
	if err := cmd.Wait(); err != nil {
		t.Error(err)
	}
}

// The command ends when ssh ends, so that nothing is left on the host.
func TestEndOfInput(t *testing.T) {
	env, folder := where(t)
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	l := listen(t, filepath.Join(folder, "remote.sock"))
	got := make(chan string, 1)
	go func() {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		r := bufio.NewReader(conn)
		_, _ = r.ReadString('\n')
		_, _ = io.WriteString(conn, "ok\n")
		body, _ := io.ReadAll(r)
		got <- string(body)
	}()
	cmd := command(t, env, ssh)
	cmd.Stdin = strings.NewReader(greet)
	if _, err := cmd.Output(); err != nil {
		t.Fatal(err)
	}
	if s := <-got; s != greet {
		t.Errorf("%q", s)
	}
}

// goroutines notes which goroutines write to it.
type goroutines []string

func (g *goroutines) Write(p []byte) (int, error) {
	stack := make([]byte, 64)
	id, _, _ := strings.Cut(string(stack[:runtime.Stack(stack, false)]), " [")
	*g = append(*g, id)
	return len(p), nil
}

// The real program locks the goroutine that calls Run to its thread, which makes copying on it slow.
func TestCopiesOnAnotherGoroutine(t *testing.T) {
	_, folder := where(t)
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	l := listen(t, filepath.Join(folder, "remote.sock"))
	go func() {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_, _ = bufio.NewReader(conn).ReadString('\n')
		_, _ = io.WriteString(conn, "ok\nfrom the app")
	}()
	in, end := io.Pipe() // stays open, as it does with ssh
	defer end.Close()
	var out goroutines
	if err := Run(in, &out, Options{Remote: filepath.Join(folder, "remote.sock"), SSH: ssh}); err != nil {
		t.Fatal(err)
	}
	// The first write is the status.
	if len(out) < 2 || out[1] == out[0] {
		t.Error("the bytes of the app were written by", out)
	}
}
