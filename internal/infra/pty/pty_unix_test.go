//go:build !windows

package pty

import (
	"os/exec"
	"testing"
	"time"
)

// Only the shell itself is at the prompt, not a program that it runs, also if that is another shell.
func TestAtPrompt(t *testing.T) {
	sh, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("there is no bash")
	}
	cmd := exec.Command(sh, "--norc", "--noprofile", "-i")
	cmd.Dir = t.TempDir()
	p, err := Start(cmd, 80, 25)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		buf := make([]byte, 4096)
		for {
			if _, err := p.Read(buf); err != nil {
				return
			}
		}
	}()
	until := func(what string, want bool) {
		t.Helper()
		for range 200 {
			if p.AtPrompt() == want {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal(what)
	}
	enter := func(line string) {
		if _, err := p.Write([]byte(line + "\r")); err != nil {
			t.Fatal(err)
		}
	}
	until("the shell has started", true)
	enter("cat")
	until("cat runs", false)
	enter("\x04")
	until("cat has ended", true)
	enter("sh -i")
	until("another shell runs", false)
	enter("exit")
	until("it has ended", true)
	enter("sleep 30 &")
	time.Sleep(200 * time.Millisecond)
	until("a program in the background takes no input", true)
	p.Kill()
	_ = p.Wait()
	_ = p.Close()
	if p.AtPrompt() {
		t.Error("a closed terminal has no prompt")
	}
}
