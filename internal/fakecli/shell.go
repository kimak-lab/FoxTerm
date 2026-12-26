package fakecli

import (
	"bufio"
	"fmt"
	"os"
	"os/signal"
	"strings"
)

const (
	// Shell is a variable for the environment of the sessions. With it, this program acts as a shell if
	// its path is set as the one of the shell. Real shells ignore it.
	Shell = "TEST_SHELL=1"
	// Prompt is what the shell shows when it waits for a command. It knows "echo", which leaves out
	// quotes like real shells, "exit", which fails, and Flood.
	Prompt = "ready>"
	// Flood prints until Ctrl+C. It writes large parts, because a shell that writes every line alone can
	// be very slow on Windows. What is typed right after Ctrl+C is kept. PowerShell seems to throw that
	// away, which no test covers.
	Flood = "flood\r"
)

func fakeShell() {
	interrupted := make(chan os.Signal, 1)
	signal.Notify(interrupted, os.Interrupt)
	prompt := func() { fmt.Print(Prompt, " ") }
	prompt()
	for in := bufio.NewScanner(os.Stdin); in.Scan(); prompt() {
		switch command, text, _ := strings.Cut(in.Text(), " "); command {
		case "echo":
			fmt.Println(strings.ReplaceAll(text, "''", ""))
		case "exit":
			os.Exit(3)
		case strings.TrimSpace(Flood):
			flood(interrupted)
		}
	}
}

// flood does not read input, so what is typed meanwhile is a command for later.
func flood(interrupted <-chan os.Signal) {
	out := bufio.NewWriterSize(os.Stdout, 64<<10)
	defer out.Flush()
	text := strings.Repeat("0123456789", 6)
	for n := 0; ; n++ {
		select {
		case <-interrupted:
			return
		default:
			fmt.Fprintf(out, "%08d %s\n", n, text)
		}
	}
}
