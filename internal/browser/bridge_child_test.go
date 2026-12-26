package browser

import (
	"bufio"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// bridgeChild is this test program as a FoxTerm of its own.
type bridgeChild struct {
	cmd *exec.Cmd
	out *bufio.Reader
}

func startChild(t *testing.T, folder string) *bridgeChild {
	t.Helper()
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(program)
	cmd.Env = append(os.Environ(), bridgeChildEnv+"="+folder)
	// It ends when this pipe does, also if the test does not get to kill it.
	if _, err := cmd.StdinPipe(); err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	c := &bridgeChild{cmd: cmd, out: bufio.NewReader(out)}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	return c
}

func (c *bridgeChild) line(t *testing.T) string {
	t.Helper()
	line, err := c.out.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(line)
}

// kill ends it at once, as a crash would.
func (c *bridgeChild) kill(t *testing.T) {
	t.Helper()
	if err := c.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = c.cmd.Wait()
}
