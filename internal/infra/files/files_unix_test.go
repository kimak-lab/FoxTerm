//go:build !windows

package files

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"foxterm/internal/domain/files"
)

// quickly fails the test if f waits, for example for the other end of a pipe.
func quickly(t *testing.T, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("waited for more than a second")
	}
}

// refusedAsFile checks that name in dir is not read as a file or folder, also if it replaced a
// regular file right before it was opened.
func refusedAsFile(t *testing.T, dir, name string) {
	t.Helper()
	quickly(t, func() {
		if f, err := Read(dir, name, true); !errors.Is(err, files.ErrNotFile) {
			t.Errorf("read %s: %+v %v", name, f, err)
		}
		if l, err := List(dir, name); !errors.Is(err, files.ErrNotFolder) {
			t.Errorf("list %s: %q %v", name, names(l.Entries), err)
		}
		folder, err := os.Open(dir)
		if err != nil {
			t.Error(err)
			return
		}
		defer folder.Close()
		for _, asDir := range []bool{false, true} {
			if f, _, err := openChecked(int(folder.Fd()), name, asDir); err == nil {
				f.Close()
				t.Errorf("opened %s", name)
			}
		}
	})
}

// A link that appears after the path was checked must not be followed.
func TestOpenFollowsNoLinks(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, ".env", "secret")
	write(t, dir, ".ssh/work", "secret")
	write(t, dir, "pub/sub/a.txt", "x")
	link(t, dir, "notes.txt", ".env")
	link(t, dir, "folder", ".ssh")
	link(t, dir, "pub/sub/up", "../../.ssh")
	root, err := openRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, c := range []struct {
		name string
		dir  bool
	}{{"notes.txt", false}, {"folder", true}, {"folder/work", false}, {"pub/sub/up", true}, {"pub/sub/up/work", false}} {
		if f, _, err := openResolved(root, c.name, c.dir); err == nil {
			f.Close()
			t.Errorf("opened %s through a link", c.name)
		}
	}
	for _, c := range []struct {
		name string
		dir  bool
	}{{".", true}, {"pub", true}, {"pub/sub/a.txt", false}, {".ssh/work", false}} {
		f, _, err := openResolved(root, c.name, c.dir)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		f.Close()
	}
}

// A file or folder keeps changing into a link to a secret one while it is read.
func TestSwappedForLinks(t *testing.T) {
	const secret = "TOKEN=do-not-show"
	dir := t.TempDir()
	write(t, dir, ".env", secret)
	write(t, dir, ".ssh/work", secret)
	write(t, dir, "notes.txt", "ok")
	write(t, dir, "pub/work", "ok")

	p := func(name string) string { return filepath.Join(dir, name) }
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-stop:
				return
			default:
			}
			// The file: a link and a regular file take turns.
			os.Symlink(".env", p("tmp"))
			os.Rename(p("tmp"), p("notes.txt"))
			os.WriteFile(p("tmp"), []byte("ok"), 0o600)
			os.Rename(p("tmp"), p("notes.txt"))
			// The folder.
			os.Rename(p("pub"), p("hold"))
			os.Symlink(".ssh", p("pub"))
			os.Remove(p("pub"))
			os.Rename(p("hold"), p("pub"))
		}
	}()
	defer func() {
		close(stop)
		<-stopped
	}()

	leaks, reads := 0, 0
	for start := time.Now(); time.Since(start) < 2*time.Second; {
		for _, name := range []string{"notes.txt", "pub/work"} {
			f, err := Read(dir, name, false)
			if err != nil {
				continue // It changed just then.
			}
			reads++
			if f.Text == secret {
				leaks++
			}
		}
	}
	if leaks > 0 || reads == 0 {
		t.Errorf("%d secrets in %d reads", leaks, reads)
	}
}

// Links whose targets are long take long to follow, one by one.
func TestSlowLinks(t *testing.T) {
	dir := t.TempDir()
	deep := strings.Repeat("d/", 400)
	if err := os.MkdirAll(filepath.Join(dir, deep), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "links"), 0o700); err != nil {
		t.Fatal(err)
	}
	const links = 5000
	for i := range links {
		link(t, dir, fmt.Sprintf("links/%05d", i), "../"+deep)
	}
	// Without the limit, this takes many seconds.
	start := time.Now()
	l, err := List(dir, "links")
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("took %v", took)
	}
	if err != nil || len(l.Entries) != links || !l.Entries[0].Dir || l.Entries[links-1].Dir {
		t.Errorf("%d %v", len(l.Entries), err)
	}
}

// Opening a pipe that has no writer waits for one, also if it is where the project folder should be.
func TestPipeAsProjectFolder(t *testing.T) {
	pipe := filepath.Join(t.TempDir(), "project")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	quickly(t, func() {
		if _, err := List(pipe, ""); !errors.Is(err, syscall.ENOTDIR) {
			t.Error(err)
		}
		if _, err := Read(pipe, "a", false); !errors.Is(err, syscall.ENOTDIR) {
			t.Error(err)
		}
	})
	if _, err := List("", ""); err == nil {
		t.Error("listed a project without a folder")
	}
}

func TestPipes(t *testing.T) {
	dir := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	refusedAsFile(t, dir, "pipe")
	link(t, dir, "to-pipe", "pipe")
	refusedAsFile(t, dir, "to-pipe")
	if l, err := List(dir, ""); err != nil || !slices.Equal(names(l.Entries), []string{"pipe", "to-pipe"}) {
		t.Errorf("%q %v", names(l.Entries), err)
	}
}

func TestSockets(t *testing.T) {
	// The path of a socket is limited to about 100 bytes, which t.TempDir can exceed.
	dir, err := os.MkdirTemp("", "f")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	l, err := net.Listen("unix", filepath.Join(dir, "s"))
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	quickly(t, func() {
		if _, err := Read(dir, "s", false); !errors.Is(err, files.ErrNotFile) {
			t.Error(err)
		}
	})
}

// Only the administrator can create devices, so the folder of the system stands in for a project with
// devices. Nothing is read from them.
func TestDevices(t *testing.T) {
	for _, name := range []string{"zero", "null"} {
		refusedAsFile(t, "/dev", name)
	}
	dir := t.TempDir()
	link(t, dir, "absolute", "/dev/zero")
	up, err := filepath.Rel(dir, "/dev/zero")
	if err != nil {
		t.Fatal(err)
	}
	link(t, dir, "relative", up)
	for _, name := range []string{"absolute", "relative"} {
		quickly(t, func() {
			if _, err := Read(dir, name, true); !errors.Is(err, files.ErrPath) {
				t.Errorf("%s: %v", name, err)
			}
		})
	}
}

// Backslashes and colons are ordinary characters here.
func TestUnusualNames(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{`a\..\b`, "c:d", "NUL", "trailing.", "<b>"} {
		write(t, dir, name, "x")
		if f := read(t, dir, name, false); f.Text != "x" {
			t.Errorf("%s: %+v", name, f)
		}
	}
	// A name that is not UTF-8 is left out, and that is said.
	write(t, dir, "bad\xff", "x")
	l, err := List(dir, "")
	if err != nil || len(l.Entries) != 5 || !l.Truncated {
		t.Errorf("%q %v %v", names(l.Entries), l.Truncated, err)
	}
}
