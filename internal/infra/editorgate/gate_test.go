package editorgate

import (
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"foxterm/internal/domain/editor"
	"foxterm/internal/infra/procenv"
)

func TestMain(m *testing.M) {
	if len(os.Args) == 4 && os.Args[1] == ProxyCommand {
		if err := RunProxy(os.Args[2], os.Args[3], os.Stdin, os.Stdout); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestChain(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s")
	l, err := Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if info, err := os.Stat(path); runtime.GOOS != "windows" && (err != nil || info.Mode().Perm() != 0o600) {
		t.Error(info.Mode(), err)
	}
	exe, _ := os.Executable()
	exe, _ = filepath.EvalSymlinks(exe)
	for _, agent := range []bool{false, true} {
		cmd := exec.Command(exe, ProxyCommand, path, "k7")
		cmd.Stdin = strings.NewReader("in")
		cmd.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, procenv.ChildMarker+"=") })
		if agent {
			cmd.Env = append(cmd.Env, procenv.ChildMarker+"=1")
		}
		type result struct {
			chain []editor.Program
			err   error
			line  string
		}
		got := make(chan result, 1)
		go func() {
			c, err := l.Accept()
			if err != nil {
				got <- result{err: err}
				return
			}
			defer c.Close()
			chain, err := Chain(c, func(pid int) bool { return false })
			line, _ := io.ReadAll(c)
			_, _ = io.WriteString(c, "out")
			got <- result{chain, err, string(line)}
		}()
		out, err := cmd.Output()
		r := <-got
		if err != nil || string(out) != "out" || r.err != nil || r.line != "k7\nin" {
			t.Fatalf("%q %v %+v", out, err, r)
		}
		if len(r.chain) < 2 || r.chain[0].Path != filepath.ToSlash(exe) || r.chain[1].PID != os.Getpid() || r.chain[0].Started.IsZero() {
			t.Errorf("%+v", r.chain)
		}
		if runtime.GOOS == "linux" && r.chain[0].Agent != agent {
			t.Errorf("agent %v: %+v", agent, r.chain[0])
		}
	}
	if _, err := Chain(&net.TCPConn{}, nil); err == nil {
		t.Error("a connection of the network has a chain")
	}
}

func TestSSHConfig(t *testing.T) {
	for name, before := range map[string]string{
		"nothing": "", "settings": "Host *\n  ControlMaster auto\n", "no end": "Host x\n  User y", "Windows": "Host x\r\n  User y\r\n",
	} {
		home := t.TempDir()
		c := SSHConfig{Folder: filepath.Join(home, "with space", "ssh"), User: filepath.Join(home, ".ssh", "config"), Program: "/opt/Fox Term/foxterm", Socket: "/run/u%1/s"}
		if before != "" {
			_ = os.MkdirAll(filepath.Dir(c.User), 0o700)
			if err := os.WriteFile(c.User, []byte(before), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		for range 2 { // the second time changes nothing
			if err := c.Set([]string{"k7", "k8"}, "ssh-ed25519 AAAA"); err != nil {
				t.Fatal(err)
			}
		}
		body, _ := os.ReadFile(c.User)
		if string(body) != c.include()+"\n"+before {
			t.Errorf("%s: %q", name, body)
		}
		if ssh, err := exec.LookPath("ssh"); err == nil && runtime.GOOS != "windows" {
			out, err := exec.Command(ssh, "-F", c.User, "-G", editor.Alias("k8")).CombinedOutput()
			for _, want := range []string{"user foxterm\n", "controlmaster false\n", "stricthostkeychecking true\n", "forwardagent no\n",
				"proxycommand '/opt/Fox Term/foxterm' editor-proxy '/run/u%%1/s' k8\n", "userknownhostsfile " + c.known() + "\n"} {
				if err != nil || !strings.Contains(string(out), want) {
					t.Errorf("%s: no %q (%v) in %s", name, want, err, out)
				}
			}
		}
		if err := c.Set(nil, ""); err != nil {
			t.Fatal(err)
		}
		body, err := os.ReadFile(c.User)
		if string(body) != before || (before == "") != os.IsNotExist(err) {
			t.Errorf("%s: %q %v", name, body, err)
		}
		if _, err := os.Stat(c.Folder); !os.IsNotExist(err) {
			t.Error("the files are still there", err)
		}
	}
}

func TestRoots(t *testing.T) {
	dir := t.TempDir()
	dir, _ = filepath.EvalSymlinks(dir)
	real := filepath.Join(dir, "share", "code", "bin", "code")
	_ = os.MkdirAll(filepath.Dir(real), 0o755)
	_ = os.WriteFile(real, nil, 0o755)
	link := filepath.Join(dir, "code")
	if err := os.Symlink(real, link); err != nil {
		t.Skip(err)
	}
	got := Roots([]editor.Editor{{ID: editor.VSCode, Path: link}, {ID: editor.Zed}})
	if want := filepath.ToSlash(filepath.Join(dir, "share", "code")); len(got) != 1 || len(got[editor.VSCode]) != 1 || got[editor.VSCode][0] != want {
		t.Errorf("%v, want %s", got, want)
	}
}
