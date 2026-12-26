package ssh

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"foxterm/internal/adapter/remote/api"
	"foxterm/internal/adapter/remote/client"
	"foxterm/internal/adapter/remote/connect"
	"foxterm/internal/adapter/remote/host"
	"foxterm/internal/domain/session"
	"foxterm/internal/infra/agentcli"
	"foxterm/internal/infra/hostkeys"
	"foxterm/internal/infra/local"
	"foxterm/internal/usecase/devices"
	"foxterm/internal/usecase/sessions"
)

// This test binary also acts as ssh.
func TestMain(m *testing.M) {
	if log := os.Getenv("TEST_SSH_LOG"); log != "" && len(os.Args) > 1 && os.Args[1] == "-T" {
		fakeSSH(log)
		return
	}
	os.Exit(m.Run())
}

// fakeSSH does what the name of the host says.
func fakeSSH(log string) {
	f, err := os.OpenFile(log, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		panic(err)
	}
	line, _ := json.Marshal(os.Args[1:])
	fmt.Fprintln(f, string(line))
	f.Close()
	fail := func(code int, message string) {
		fmt.Fprintln(os.Stderr, message)
		os.Exit(code)
	}
	command := os.Args[len(os.Args)-1]
	switch host := os.Args[len(os.Args)-2]; host {
	case "unreachable":
		fail(255, "ssh: connect to host unreachable port 22: No route to host")
	case "denied":
		fail(255, "me@denied: Permission denied (publickey).\r")
	case "changed":
		fail(255, "@ WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED! @\x1b[31m\nHost key verification failed.")
	case "nothing":
		fail(127, "bash: line 1: foxterm: command not found")
	case "old":
		fail(1, "foxterm: usage: foxterm [mcp]")
	case "talkative":
		_, _ = io.Copy(os.Stdout, strings.NewReader(strings.Repeat("welcome\n", maxGreeting)))
	case "strange":
		fmt.Println("FOXTERM-CONNECT 1 maybe")
	case "silent":
		_, _ = io.Copy(io.Discard, os.Stdin)
	case "public":
		run("8.8.8.8 1 192.168.1.1 22")
	case "off", "stopped":
		run("100.64.77.2 1 100.64.77.1 22")
	default:
		if want := os.Getenv("TEST_SSH_COMMAND"); command != want {
			fail(127, "command not found")
		}
		fmt.Print("Welcome to the host.\n$ ") // from .bashrc, without a line break
		run("100.64.77.2 1 100.64.77.1 22")
	}
}

func run(ssh string) {
	if err := connect.Run(os.Stdin, os.Stdout, connect.Options{App: os.Getenv("TEST_APP"), Remote: os.Getenv("TEST_REMOTE"), SSH: ssh}); err != nil {
		panic(err)
	}
}

func testSSH(t *testing.T, env ...string) (s SSH, calls func() [][]string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "log")
	s = SSH{Program: exe, Env: append(append(os.Environ(), "TEST_SSH_LOG="+log), env...)}
	return s, func() (out [][]string) {
		body, _ := os.ReadFile(log)
		for line := range strings.Lines(string(body)) {
			var args []string
			if err := json.Unmarshal([]byte(line), &args); err != nil {
				t.Fatal(err)
			}
			out = append(out, args)
		}
		return out
	}
}

// app is a host without terminals.
type app struct {
	access *devices.Store
	socket string
}

func newApp(t *testing.T) *app {
	t.Helper()
	// Short, because the path of a socket is limited to about 104 bytes.
	dir, err := os.MkdirTemp("", "aci")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	a := &app{socket: filepath.Join(dir, "r")}
	if a.access, err = devices.Open(hostkeys.Vault(filepath.Join(t.TempDir(), "remote"))); err != nil {
		t.Fatal(err)
	}
	manager, err := sessions.NewManager(sessions.Config{Ports: local.Ports(agentcli.Config{Socket: filepath.Join(dir, "s")})})
	if err != nil {
		t.Fatal(err)
	}
	server := host.New(host.Config{Manager: manager, Access: a.access, App: "host", Addrs: local.Addrs,
		Defaults: func() api.Defaults { return api.Defaults{Kind: session.Codex} }})
	l, err := host.Listen(a.socket)
	if err != nil {
		t.Fatal(err)
	}
	go server.Serve(l)
	t.Cleanup(func() { l.Close(); server.Close(); manager.Shutdown() })
	return a
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("did not happen: %s", what)
		}
	}
}

func TestSSHErrors(t *testing.T) {
	a := newApp(t)
	s, calls := testSSH(t, "TEST_REMOTE="+a.socket, "TEST_APP="+a.socket)
	for host, want := range map[string]struct {
		message          string
		permanent, login bool
	}{
		"unreachable": {"No route to host", false, false},
		"denied":      {"Permission denied (publickey).", true, true},
		"changed":     {"HAS CHANGED! @[31m\nHost key verification failed.", true, true},
		"nothing":     {"was not found on the other computer", true, false},
		"old":         {"too old", true, false},
		"strange":     {"does not understand", true, false},
		"public":      {"must be in the same VPN", true, false},
		"-oX":         {"Enter an address", true, false},
	} {
		start := time.Now()
		_, _, err := s.Open(t.Context(), host, "")
		var e *client.Error
		if !errors.As(err, &e) || !strings.Contains(e.Message, want.message) || e.Permanent != want.permanent || e.Login != want.login {
			t.Errorf("%s: %+v", host, err)
		}
		if took := time.Since(start); took > 5*time.Second {
			t.Errorf("%s took %v", host, took)
		}
		if host == "public" && !strings.Contains(e.Message, Guide) {
			t.Error("there is no link to the guide")
		}
	}
	if _, _, err := s.Open(t.Context(), "talkative", ""); err == nil {
		t.Error("an endless greeting was accepted")
	}

	for _, args := range calls() {
		if want := []string{"-T", "-o", "BatchMode=yes", "-o", "ClearAllForwardings=yes", "-a", "-x", "-o", "ConnectTimeout=10",
			"-o", "ServerAliveInterval=5", "-o", "ServerAliveCountMax=3", "--"}; !slices.Equal(args[:len(args)-2], want) {
			t.Errorf("%q", args)
		}
		if s := strings.ToLower(strings.Join(args, " ")); strings.Contains(s, "hostkey") || strings.Contains(s, "knownhosts") {
			t.Errorf("the check of the host key is changed: %q", args)
		}
	}

	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	if _, _, err := s.Open(ctx, "silent", ""); !errors.Is(err, context.DeadlineExceeded) {
		t.Error(err)
	}
}

// The user learns within 5 seconds that the app is not open.
func TestAppIsNotRunning(t *testing.T) {
	folder := t.TempDir()
	s, _ := testSSH(t, "TEST_REMOTE="+filepath.Join(folder, "r"), "TEST_APP="+filepath.Join(folder, "s"))
	start := time.Now()
	_, _, err := s.Open(t.Context(), "stopped", "")
	if err == nil || !strings.Contains(err.Error(), "not running") || time.Since(start) > 5*time.Second {
		t.Error(err, time.Since(start))
	}
}

func TestSSHFindsTheCommand(t *testing.T) {
	a := newApp(t)
	const installed = "~/.local/bin/foxterm connect"
	s, calls := testSSH(t, "TEST_REMOTE="+a.socket, "TEST_APP="+a.socket, "TEST_SSH_COMMAND="+installed)
	var command atomic.Value
	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.access.Add(key.Public().(ed25519.PublicKey), "Laptop"); err != nil {
		t.Fatal(err)
	}
	c := client.Start(client.Config{
		Host: client.Host{ID: "h1", Name: "Desktop", Address: "desktop", Key: a.access.Key().Public().(ed25519.PublicKey)},
		Key:  key, App: "client", Open: s.Open, OnOutput: func(session.Output) {}, OnChange: func() {},
		OnCommand: func(used string) { command.Store(used) },
	})
	t.Cleanup(c.Close)
	isOnline := func() bool { return c.State().Status == client.Online }
	eventually(t, "online", isOnline)
	eventually(t, "the command is kept", func() bool { return command.Load() == installed })
	if len(calls()) != 2 {
		t.Error(calls())
	}

	// The next connection starts with the command that worked.
	c.Retry()
	eventually(t, "connected again", func() bool { return len(calls()) == 3 && isOnline() })
	if last := calls()[2]; last[len(last)-1] != installed {
		t.Error(last)
	}
}

// The connection for ports does not share the TCP connection of ssh with the one for terminals. If
// logging in fails like that, it does.
func TestSSHForPorts(t *testing.T) {
	a := newApp(t)
	s, calls := testSSH(t, "TEST_REMOTE="+a.socket, "TEST_APP="+a.socket, "TEST_SSH_COMMAND=foxterm connect")
	ctx := client.WithOwnConnection(t.Context(), api.PortsHello("near"))
	conn, _, err := s.Open(ctx, "desktop", "")
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()
	if got := calls(); len(got) != 1 || !slices.Equal(got[0][:3], []string{"-T", "-o", "ControlPath=none"}) || !slices.Contains(got[0], "ClearAllForwardings=yes") {
		t.Errorf("%q", got)
	}
	if _, _, err := s.Open(ctx, "denied", ""); err == nil {
		t.Fatal("logged in")
	}
	if got := calls(); len(got) != 3 || !slices.Contains(got[1], "ControlPath=none") || slices.Contains(got[2], "ControlPath=none") {
		t.Errorf("%q", got)
	}
}
