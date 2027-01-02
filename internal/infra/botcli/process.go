// Package botcli runs Claude Code and Codex for bots: without a terminal, and with what they tell as data. Both have a protocol
// of their own, which this package turns into the events of package bot.
//
// The programs are the ones of the user, with the login, the settings, and the MCP servers that they have there. FoxTerm never
// reads the login.
package botcli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"foxterm/internal/domain/bot"
	"foxterm/internal/domain/session"
	"foxterm/internal/infra/agentcli"
	"foxterm/internal/infra/procenv"
	"foxterm/internal/infra/pty"
)

const (
	// outputDelay is how long the output is still read after the program has exited.
	outputDelay = time.Second
	// closeDelay is how long a program gets to end by itself.
	closeDelay = 2 * time.Second
	// maxLine is far more than a program sends at once. One that sends more is ended, before it fills the memory.
	maxLine = 64 << 20
	// maxComplaint is how many bytes of the end of the error output are kept.
	maxComplaint = 4 << 10
)

// System is this computer. Env is the environment of the app.
type System struct{ Env []string }

// protocol is how an AI CLI is talked to. Its methods are called one at a time, and none of them waits.
type protocol interface {
	// begin is called once, before everything else.
	begin()
	read(line []byte) []bot.Event
	send(text string)
	answer(id string, allow bool)
	interrupt()
	// why makes a failure from what the program has complained about.
	why(complaint string) *bot.Failure
}

type process struct {
	cmd    *exec.Cmd
	cancel context.CancelFunc
	tell   func(bot.Event)
	// in has the lines for the program, and ending is closed once it should end.
	in     chan []byte
	ending chan struct{}
	end    func()

	mu sync.Mutex
	protocol
}

func (s System) Start(l bot.Launch, tell func(bot.Event)) (bot.Process, error) {
	var args []string
	p := &process{tell: tell, in: make(chan []byte, 256), ending: make(chan struct{})}
	p.end = sync.OnceFunc(func() { close(p.ending) })
	switch l.Kind {
	case session.Claude:
		args, p.protocol = claudeArgs(l), newClaude(l, p.write)
	case session.Codex:
		args, p.protocol = []string{"app-server"}, newCodex(l, p.write)
	default:
		return nil, session.ErrUnknownKind(l.Kind)
	}
	path, args, err := agentcli.Unwrap(l.Program, args)
	if err != nil {
		return nil, failedStart(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel
	p.cmd = exec.CommandContext(ctx, path, args...)
	p.cmd.Dir, p.cmd.Env, p.cmd.WaitDelay = l.Folder, procenv.ChildEnv(s.Env), outputDelay
	if runtime.GOOS != "windows" {
		p.cmd.Env = append(p.cmd.Env, "PWD="+l.Folder)
	}
	complaint := &tail{}
	p.cmd.Stdout, p.cmd.Stderr = &lines{take: p.take, stop: p.Kill}, complaint
	stdin, err := p.cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, failedStart(err)
	}
	// What the program tells is taken only after begin.
	p.mu.Lock()
	kill, err := pty.StartTree(p.cmd)
	if err != nil {
		p.mu.Unlock()
		cancel()
		return nil, failedStart(err)
	}
	go p.feed(stdin)
	p.begin()
	p.mu.Unlock()
	go p.wait(kill, complaint)
	return p, nil
}

// Installed returns why a program cannot be started, or nil.
func (s System) Installed(program string) error {
	path, _, err := agentcli.Unwrap(program, nil)
	if err == nil {
		_, err = exec.LookPath(path)
	}
	return err
}

func failedStart(err error) *bot.Failure {
	if errors.Is(err, exec.ErrNotFound) || errors.Is(err, fs.ErrNotExist) {
		return &bot.Failure{Reason: bot.ReasonMissing, Text: err.Error()}
	}
	return &bot.Failure{Reason: bot.ReasonOther, Text: err.Error()}
}

func (p *process) take(line []byte) {
	p.mu.Lock()
	events := p.read(line)
	p.mu.Unlock()
	// Not while mu is held: who gets them may be about to call a method of p.
	for _, e := range events {
		p.tell(e)
	}
}

// write queues a line for the program.
func (p *process) write(message any) {
	line, err := json.Marshal(message)
	if err != nil {
		log.Printf("cannot write to a bot: %v", err)
		return
	}
	select {
	case p.in <- append(line, '\n'):
	default:
		p.cancel() // it has stopped reading
	}
}

func (p *process) feed(stdin io.WriteCloser) {
	defer stdin.Close()
	for {
		select {
		case line := <-p.in:
			if _, err := stdin.Write(line); err != nil {
				return // it has exited, which wait notices
			}
		case <-p.ending:
			return
		}
	}
}

func (p *process) wait(kill func(), complaint *tail) {
	err := p.cmd.Wait()
	// A program that it has left running would hold the folder, and could go on with what the user has stopped.
	kill()
	p.cancel()
	var why *bot.Failure
	select {
	case <-p.ending:
	default:
		text := complaint.last()
		if text == "" && err != nil {
			text = err.Error()
		}
		p.mu.Lock()
		why = p.why(text)
		p.mu.Unlock()
		p.end()
	}
	p.tell(bot.Exited{Why: why})
}

func (p *process) Pid() int { return p.cmd.Process.Pid }

func (p *process) Send(text string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.send(text)
}

func (p *process) Answer(id string, allow bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.answer(id, allow)
}

func (p *process) Interrupt() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.interrupt()
}

// Close ends the input, which both programs take as the end.
func (p *process) Close() {
	p.end()
	time.AfterFunc(closeDelay, p.cancel)
}

func (p *process) Kill() {
	p.end()
	p.cancel()
}

// lines calls take for each line that is written to it.
type lines struct {
	part []byte
	take func([]byte)
	stop func()
}

func (l *lines) Write(b []byte) (int, error) {
	n := len(b)
	for {
		i := bytes.IndexByte(b, '\n')
		if i < 0 {
			break
		}
		l.take(append(l.part, b[:i]...))
		l.part, b = nil, b[i+1:]
	}
	if l.part = append(l.part, b...); len(l.part) > maxLine {
		l.stop()
		return 0, errors.New("a line of the program is too long")
	}
	return n, nil
}

// tail keeps the end of what is written to it.
type tail struct{ body []byte }

func (t *tail) Write(b []byte) (int, error) {
	t.body = append(t.body, b...)
	if extra := len(t.body) - maxComplaint; extra > 0 {
		t.body = append([]byte(nil), t.body[extra:]...)
	}
	return len(b), nil
}

// last returns the last line with something in it. It must not be called while the program runs.
func (t *tail) last() string {
	list := strings.Split(strings.TrimSpace(string(t.body)), "\n")
	return strings.TrimSpace(list[len(list)-1])
}

// texts joins the parts of an answer of a tool that are text.
func texts(content json.RawMessage) string {
	var one string
	if json.Unmarshal(content, &one) == nil {
		return one
	}
	var parts []struct{ Type, Text string }
	_ = json.Unmarshal(content, &parts)
	var out []string
	for _, p := range parts {
		if p.Type == "text" {
			out = append(out, p.Text)
		}
	}
	return strings.Join(out, "\n")
}

// indented is JSON that is easy to read. Characters that it has escaped stay so.
func indented(raw json.RawMessage) string {
	var out bytes.Buffer
	if json.Indent(&out, raw, "", "  ") != nil {
		return string(raw)
	}
	return out.String()
}

// compact is JSON in one line, for a list of tools.
func compact(raw json.RawMessage) string {
	const most = 200
	var out bytes.Buffer
	if json.Compact(&out, raw) != nil || out.String() == "{}" || out.String() == "null" {
		return ""
	}
	if text := []rune(out.String()); len(text) > most {
		return string(text[:most]) + "…"
	}
	return out.String()
}

// The MCP server of FoxTerm, under the name that the README tells the user to give it, and its tool for messages.
const (
	ownServer = "foxterm"
	sendTool  = "send_message"
)

// messageOf returns what the tool for messages is given. ok is false for anything else, and if there is more to it.
func messageOf(server, tool string, raw json.RawMessage) (to, text string, ok bool) {
	var given map[string]string
	if server != ownServer || tool != sendTool || json.Unmarshal(raw, &given) != nil {
		return "", "", false
	}
	to, text = given["to"], given["message"]
	return to, text, len(given) == 2 && to != "" && text != ""
}

// toolName is the name of a tool of an MCP server for the user.
func toolName(server, tool string) string { return server + ": " + tool }
