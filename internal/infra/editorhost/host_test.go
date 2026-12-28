//go:build !windows

package editorhost

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pkg/sftp"

	"foxterm/internal/domain/editor"
)

func system(t *testing.T) (System, string) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	return System{Env: []string{"HOME=" + home, "PATH=/usr/local/bin:/usr/bin:/bin", "SHELL=/bin/sh", "CLAUDECODE=1"}}, home
}

func TestRun(t *testing.T) {
	s, home := system(t)
	p, err := s.Run(`pwd; echo "[$CLAUDECODE]"; cat; echo wrong >&2; exit 3`, editor.Terminal{})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	_, _ = io.WriteString(p.Stdin(), "typed\n")
	p.Stdin().Close()
	out, _ := io.ReadAll(p.Stdout())
	wrong, _ := io.ReadAll(p.Stderr())
	if string(out) != home+"\n[]\ntyped\n" || string(wrong) != "wrong\n" || p.Wait() != 3 {
		t.Errorf("%q %q", out, wrong)
	}
}

// A program in the background must not keep the end of the command from being told.
func TestBackground(t *testing.T) {
	s, _ := system(t)
	p, err := s.Run(`sleep 30 & echo $!`, editor.Terminal{})
	if err != nil {
		t.Fatal(err)
	}
	ended := make(chan int, 1)
	go func() { ended <- p.Wait() }()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Error("it waits for the background")
	}
	buf := make([]byte, 20)
	n, _ := p.Stdout().Read(buf)
	p.Close()
	kill, err := s.Run("kill "+string(buf[:n]), editor.Terminal{})
	if err != nil {
		t.Fatal(err)
	}
	kill.Wait()
	kill.Close()
}

func TestInTerminal(t *testing.T) {
	s, _ := system(t)
	p, err := s.Run("tty; stty size; echo $TERM", editor.Terminal{Name: "xterm", Cols: 100, Rows: 40})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	out, _ := io.ReadAll(p.Stdout()) // the end is an error on Linux
	if !strings.Contains(string(out), "/dev/") || !strings.Contains(string(out), "40 100") || !strings.Contains(string(out), "xterm\r\n") || p.Wait() != 0 {
		t.Errorf("%q", out)
	}
}

func TestLoginShell(t *testing.T) {
	s, _ := system(t)
	p, err := s.Run("", editor.Terminal{})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	_, _ = io.WriteString(p.Stdin(), "echo $0\n")
	p.Stdin().Close()
	if out, _ := io.ReadAll(p.Stdout()); strings.TrimSpace(string(out)) != "-sh" || p.Wait() != 0 {
		t.Errorf("%q", out)
	}
}

type both struct {
	io.Reader
	io.WriteCloser
}

func TestFiles(t *testing.T) {
	s, home := system(t)
	toServer, fromClient := io.Pipe()
	toClient, fromServer := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- s.Files(both{toServer, fromServer}); fromServer.Close() }()
	c, err := sftp.NewClientPipe(toClient, fromClient)
	if err != nil {
		t.Fatal(err)
	}
	f, err := c.Create("new.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.Write([]byte("text"))
	f.Close()
	if body, err := os.ReadFile(filepath.Join(home, "new.txt")); string(body) != "text" {
		t.Errorf("%q %v", body, err)
	}
	c.Close()
	if err := <-done; err != nil {
		t.Error(err)
	}
}
