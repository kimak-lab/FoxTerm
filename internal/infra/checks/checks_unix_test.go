//go:build !windows

package checks

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type output struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (o *output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.b.Write(p)
}

func (o *output) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.b.String()
}

var system = System{Env: []string{"PATH=" + os.Getenv("PATH"), "SHELL=/bin/sh", "CLAUDECODE=1", "WORD=here"}}

func TestRun(t *testing.T) {
	folder, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		command, want string
		code          int
	}{
		{"pwd", folder + "\n", 0},
		{"echo out; echo err >&2; exit 3", "out\nerr\n", 3},
		{`echo "$WORD$CLAUDECODE" && false`, "here\n", 1},
		{"cat", "", 0}, // nothing to read, so it does not wait for the user
		{"foxterm-does-not-exist", "", 127},
		{"kill -9 $$", "", -1},
	} {
		var out output
		p, err := system.Start(folder, c.command, &out)
		if err != nil {
			t.Fatal(err)
		}
		if code, err := p.Wait(); err != nil || code != c.code || c.want != "" && out.String() != c.want {
			t.Errorf("%s: %d, %v, %q", c.command, code, err, out.String())
		}
	}
	if _, err := system.Start(filepath.Join(folder, "gone"), "true", &output{}); err == nil {
		t.Error("started in a folder that does not exist")
	}
}

// A program in the background neither delays the result nor changes it.
func TestBackground(t *testing.T) {
	p, err := system.Start(t.TempDir(), "sleep 20 & echo started", &output{})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if code, err := p.Wait(); code != 0 || err != nil {
		t.Errorf("%d, %v", code, err)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("took %s", took)
	}
}

func TestKill(t *testing.T) {
	folder := t.TempDir()
	var out output
	// The child would write the file if it were still there.
	p, err := system.Start(folder, "(sleep 1; touch survived) & echo started; wait", &out)
	if err != nil {
		t.Fatal(err)
	}
	for !strings.Contains(out.String(), "started") {
		time.Sleep(10 * time.Millisecond)
	}
	p.Kill()
	if code, _ := p.Wait(); code == 0 {
		t.Error("a command that was killed counts as good")
	}
	p.Kill() // does nothing anymore
	time.Sleep(1500 * time.Millisecond)
	if _, err := os.Stat(filepath.Join(folder, "survived")); err == nil {
		t.Error("the child of the command was still running")
	}
}
