package pty

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"sync"
	"testing"
	"time"
)

// This test binary is also the program in the terminal.
func TestMain(m *testing.M) {
	mode := ""
	if len(os.Args) == 2 {
		mode = os.Args[1]
	}
	switch mode {
	case "size": // prints the size of the terminal for every line of input
		fmt.Printf("env=%s\n", os.Getenv("PTY_TEST"))
		for in := bufio.NewScanner(os.Stdin); in.Scan(); {
			if in.Text() == "exit" {
				fmt.Println("bye")
				os.Exit(3)
			}
			cols, rows := terminalSize()
			fmt.Printf("size=%dx%d\n", cols, rows)
		}
	case "tree", "tree at start": // the second does not wait until the child runs
		cmd := exec.Command(os.Args[0], "sleep")
		out, err := cmd.StdoutPipe()
		if err != nil {
			panic(err)
		}
		if err := cmd.Start(); err != nil {
			panic(err)
		}
		if mode == "tree" {
			_, _ = out.Read(make([]byte, 1))
		}
		fmt.Printf("child=%d.\n", cmd.Process.Pid)
		time.Sleep(time.Minute)
	case "sleep":
		fmt.Println("running")
		time.Sleep(time.Minute)
	default:
		os.Exit(m.Run())
	}
}

type terminal struct {
	t *testing.T
	*PTY
	mu     sync.Mutex
	output bytes.Buffer
	ended  chan struct{}
	exited chan error
}

func start(t *testing.T, mode string) *terminal {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, mode)
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(), "PTY_TEST=a b=ü", "GORACE=atexit_sleep_ms=0")
	p, err := Start(cmd, 90, 30)
	if err != nil {
		t.Fatal(err)
	}
	x := &terminal{t: t, PTY: p, ended: make(chan struct{}), exited: make(chan error, 1)}
	go func() {
		defer close(x.ended)
		buf := make([]byte, 4096)
		for {
			n, err := p.Read(buf)
			x.mu.Lock()
			x.output.Write(buf[:n])
			x.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	go func() { x.exited <- p.Wait() }()
	return x
}

// find waits for output and returns what the group in the pattern matches.
func (x *terminal) find(pattern string) string {
	x.t.Helper()
	re := regexp.MustCompile(pattern)
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		x.mu.Lock()
		m := re.FindSubmatch(x.output.Bytes())
		x.mu.Unlock()
		if m != nil {
			return string(m[1])
		}
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	x.t.Fatalf("no %s in %q", pattern, x.output.String())
	return ""
}

func (x *terminal) finish() error {
	x.t.Helper()
	return x.finishWithin(10*time.Second, true)
}

// finishWithin waits for the program, and then until the output ends or the time is up.
func (x *terminal) finishWithin(limit time.Duration, mustEnd bool) error {
	x.t.Helper()
	select {
	case err := <-x.exited:
		select {
		case <-x.ended:
		case <-time.After(limit):
			if mustEnd {
				x.t.Error("the output does not end")
			}
		}
		_ = x.Close()
		return err
	case <-time.After(10 * time.Second):
		x.t.Fatal("the program does not exit")
		return nil
	}
}

func stopped(t *testing.T, pid int) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); running(pid); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("process %d is still running", pid)
		}
	}
}

func TestTerminal(t *testing.T) {
	x := start(t, "size")
	x.find("(env=a b=ü)")
	if !running(x.Pid()) {
		t.Error("wrong process ID")
	}
	ask := func(line string) {
		if _, err := x.Write([]byte(line + "\r")); err != nil {
			t.Fatal(err)
		}
	}
	ask("")
	x.find("(size=90x30)")
	if err := x.Resize(120, 40); err != nil {
		t.Fatal(err)
	}
	ask("")
	x.find("(size=120x40)")
	ask("exit")
	if err := x.finish(); err == nil {
		t.Error("no error for a program that failed")
	}
	x.find("(bye)") // the last output is not lost
}

func TestStop(t *testing.T) {
	for name, stop := range map[string]func(*PTY){"hangup": (*PTY).Hangup, "kill": (*PTY).Kill} {
		t.Run(name, func(t *testing.T) {
			x := start(t, "tree")
			child, _ := strconv.Atoi(x.find(`child=(\d+)\.`))
			if !running(child) {
				t.Fatal("the child is not running")
			}
			stop(x.PTY)
			_ = x.finish()
			stopped(t, child)
		})
	}
}

// The child may not notice the hangup yet, but must not keep running once the terminal is closed.
func TestHangupAtStart(t *testing.T) {
	for range 5 {
		x := start(t, "tree at start")
		child, _ := strconv.Atoi(x.find(`child=(\d+)\.`))
		x.Hangup()
		_ = x.finishWithin(500*time.Millisecond, false)
		stopped(t, child)
	}
}

func TestMissingProgram(t *testing.T) {
	if _, err := Start(exec.Command("does-not-exist-anywhere"), 80, 25); err == nil {
		t.Error("no error")
	}
}

func TestStartTree(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, byContext := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		cmd := exec.CommandContext(ctx, exe, "tree")
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		kill, err := StartTree(cmd)
		if err != nil {
			t.Fatal(err)
		}
		var child int
		if _, err := fmt.Fscanf(out, "child=%d.", &child); err != nil {
			t.Fatal(err)
		}
		if byContext {
			cancel()
		} else {
			kill()
		}
		if err := cmd.Wait(); err == nil {
			t.Error("no error for a program that was killed")
		}
		stopped(t, child)
	}
}
