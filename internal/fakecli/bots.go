package fakecli

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"foxterm/internal/infra/procenv"
)

// BotPause is a variable for the environment with how long the fake CLIs of bots pause between two steps, such as "300ms", so
// that the window can be looked at.
const BotPause = "FOXTERM_FAKE_PAUSE"

// What the fake CLIs of bots do for a message. They answer any other one with "echo: " and the message.
const (
	// BotCommand asks for a command, and BotEdit for a change to a file.
	BotCommand = "need permission"
	BotEdit    = "edit a file"
	// BotSilent never ends by itself, and BotDeaf not even when it is told to.
	BotSilent = "take your time"
	BotDeaf   = "do not listen"
	BotCrash  = "crash"
	BotSignIn = "sign in"
	BotLimit  = "limit"
	// BotRole answers with the instructions, and BotProcess with the ID of the process and its environment.
	BotRole    = "who are you?"
	BotProcess = "which process?"
	// BotStrange asks for something that FoxTerm does not know.
	BotStrange = "ask something strange"
	// BotLong uses some tools, and answers with a longer text.
	BotLong = "review"

	BotGone = "gone" // the ID of a conversation that does not exist
)

type object = map[string]any

func say(v any) {
	body, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	stdout.Lock()
	defer stdout.Unlock()
	fmt.Println(string(body))
}

var stdout sync.Mutex

// botTalk is how one CLI tells something.
type botTalk interface {
	write(id, text string)
	wrote(id, text string)
	tool(id, command, output string, state string)
	edit(id, path, before, after string, state string)
	// ask returns false if the user does not allow it, or if the turn was stopped.
	ask(ctx context.Context, id, command string) bool
	askEdit(ctx context.Context, id, path, before, after string) bool
	strange()
	end(failure, info string, stopped bool)
}

// botTurn answers a message.
func botTurn(ctx context.Context, t botTalk, turn int, text, instructions string) {
	pause, _ := time.ParseDuration(os.Getenv(BotPause))
	id := func(n int) string { return fmt.Sprintf("t%d-%d", turn, n) }
	answer := func(n int, text string) {
		for part := range strings.SplitAfterSeq(text, " ") {
			if ctx.Err() != nil {
				return
			}
			t.write(id(n), part)
			time.Sleep(pause / 8)
		}
		t.wrote(id(n), text)
	}
	time.Sleep(pause)
	switch text {
	case BotCommand:
		t.tool(id(1), "rm x", "", "running")
		if t.ask(ctx, id(1), "rm x") {
			t.tool(id(1), "rm x", "removed", "done")
			answer(2, "It is removed.")
		} else if ctx.Err() == nil {
			t.tool(id(1), "rm x", "denied", "failed")
			answer(2, "Then I leave it.")
		}
	case BotEdit:
		t.edit(id(1), "a.txt", "hello\n", "world\n", "running")
		if t.askEdit(ctx, id(1), "a.txt", "hello\n", "world\n") {
			t.edit(id(1), "a.txt", "hello\n", "world\n", "done")
			answer(2, "It says world now.")
		} else if ctx.Err() == nil {
			t.edit(id(1), "a.txt", "hello\n", "world\n", "failed")
			answer(2, "Then it stays.")
		}
	case BotSilent:
		t.write(id(1), "Hm")
		<-ctx.Done()
	case BotDeaf:
		t.write(id(1), "No")
		time.Sleep(time.Minute)
	case BotCrash:
		fmt.Fprintln(os.Stderr, "first line\nit broke")
		os.Exit(3)
	case BotSignIn:
		t.end("Not logged in · Please run /login", "unauthorized", false)
		return
	case BotLimit:
		t.end("You've hit your session limit · resets 3pm", "usageLimitExceeded", false)
		return
	case BotRole:
		answer(1, instructions)
	case BotProcess:
		folder, _ := os.Getwd()
		answer(1, fmt.Sprintf("pid=%d child=%s nested=%q folder=%s", os.Getpid(), os.Getenv(procenv.ChildMarker), os.Getenv("CLAUDECODE"), folder))
	case BotStrange:
		t.strange()
		answer(1, "Never mind.")
	case BotLong:
		answer(1, "I look at the changes first.")
		for n, command := range []string{"git diff --stat", "cat auth.go", "go test ./auth"} {
			if ctx.Err() == nil {
				t.tool(id(2+n), command, "", "running")
				time.Sleep(pause)
				t.tool(id(2+n), command, "ok\n"+command, "done")
			}
		}
		answer(9, longAnswer)
	case "in session?":
		exe, _ := os.Executable()
		out, err := exec.Command(exe, "in-session", os.Getenv("FOXTERM_FAKE_SOCKET")).CombinedOutput()
		answer(1, fmt.Sprintf("in session: %s %v", out, err))
	default:
		answer(1, "echo: "+text)
	}
	t.end("", "", ctx.Err() != nil)
}

const longAnswer = "## Two problems\n\n" +
	"1. **The token is never checked.** `Verify` returns `nil` when the header is missing, so anyone can sign in.\n" +
	"2. The error of `Close` is dropped.\n\n" +
	"```go\nif header == \"\" {\n\treturn ErrNoToken\n}\n```\n\n" +
	"| File | Line |\n|---|---|\n| auth.go | 42 |\n| store.go | 7 |\n\n" +
	"The [documentation](https://go.dev/doc/) says more. Should I fix the first one?\n"

// botTurns runs one turn at a time, and stops it.
type botTurns struct {
	talk   botTalk
	n      int
	cancel context.CancelFunc
}

func (b *botTurns) begin(text, instructions string) {
	ctx, cancel := context.WithCancel(context.Background())
	b.cancel = cancel
	b.n++
	go botTurn(ctx, b.talk, b.n, text, instructions)
}

func (b *botTurns) stop() {
	if b.cancel != nil {
		b.cancel()
	}
}

func eachMessage(f func(raw []byte)) {
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(nil, 1<<20)
	for in.Scan() {
		f(in.Bytes())
	}
}

// waits are the questions that are open.
type waits struct {
	sync.Mutex
	open map[string]chan bool
}

// question asks one, and waits for the answer, which can come at once.
func (w *waits) question(ctx context.Context, id string, question object) bool {
	ch := make(chan bool, 1)
	w.Lock()
	w.open[id] = ch
	w.Unlock()
	say(question)
	select {
	case ok := <-ch:
		return ok
	case <-ctx.Done():
		return false
	}
}

func (w *waits) answer(id string, ok bool) {
	w.Lock()
	defer w.Unlock()
	if ch := w.open[id]; ch != nil {
		delete(w.open, id)
		ch <- ok
	}
}

type claudeTalk struct{ waits }

func (t *claudeTalk) event(e object) {
	say(object{"type": "stream_event", "event": e, "parent_tool_use_id": nil})
}
func (t *claudeTalk) message(role, id string, content object) {
	say(object{"type": role, "message": object{"id": id, "role": role, "model": "fake", "content": []any{content}}, "parent_tool_use_id": nil})
}

func (t *claudeTalk) write(id, text string) {
	t.event(object{"type": "message_start", "message": object{"id": id}})
	t.event(object{"type": "content_block_delta", "index": 0, "delta": object{"type": "text_delta", "text": text}})
}

func (t *claudeTalk) wrote(id, text string) {
	t.message("assistant", id, object{"type": "text", "text": text})
}

func (t *claudeTalk) use(id, name string, input object, output, state string) {
	if state == "running" {
		t.message("assistant", "m-"+id, object{"type": "tool_use", "id": id, "name": name, "input": input})
		return
	}
	t.message("user", "", object{"type": "tool_result", "tool_use_id": id, "content": output, "is_error": state == "failed"})
}

func (t *claudeTalk) tool(id, command, output, state string) {
	t.use(id, "Bash", object{"command": command}, output, state)
}

func (t *claudeTalk) edit(id, path, before, after, state string) {
	t.use(id, "Edit", object{"file_path": path, "old_string": before, "new_string": after}, "edited", state)
}

func (t *claudeTalk) request(ctx context.Context, id, name string, input object) bool {
	return t.question(ctx, "r-"+id, object{"type": "control_request", "request_id": "r-" + id, "request": object{
		"subtype": "can_use_tool", "tool_name": name, "input": input, "tool_use_id": id,
	}})
}

func (t *claudeTalk) ask(ctx context.Context, id, command string) bool {
	return t.request(ctx, id, "Bash", object{"command": command, "description": "Clean up"})
}

func (t *claudeTalk) askEdit(ctx context.Context, id, path, before, after string) bool {
	return t.request(ctx, id, "Edit", object{"file_path": path, "old_string": before, "new_string": after})
}

func (t *claudeTalk) strange() {
	say(object{"type": "control_request", "request_id": "strange", "request": object{"subtype": "new_thing"}})
}

func (t *claudeTalk) end(failure, _ string, stopped bool) {
	r := object{"type": "result", "subtype": "success", "is_error": failure != "", "result": failure}
	if stopped {
		r = object{"type": "result", "subtype": "error_during_execution", "is_error": true, "terminal_reason": "aborted_streaming"}
	}
	say(r)
}

func fakeClaudeBot() {
	conversation := "bot-sid"
	if id := flagValue("--resume"); id == BotGone {
		fmt.Fprintln(os.Stderr, "No conversation found with session ID: "+id)
		os.Exit(1)
	} else if id != "" {
		conversation = id
	}
	talk := &claudeTalk{waits{open: map[string]chan bool{}}}
	turns := botTurns{talk: talk}
	eachMessage(func(raw []byte) {
		var m struct {
			Type    string
			ID      string `json:"request_id"`
			Request struct{ Subtype string }
			Message struct{ Content string }
			Back    struct {
				ID     string                    `json:"request_id"`
				Answer struct{ Behavior string } `json:"response"`
			} `json:"response"`
		}
		if err := json.Unmarshal(raw, &m); err != nil {
			panic(err)
		}
		switch m.Type {
		case "control_request":
			if m.Request.Subtype == "interrupt" {
				turns.stop()
			}
			say(object{"type": "control_response", "response": object{"subtype": "success", "request_id": m.ID}})
		case "control_response":
			talk.answer(m.Back.ID, m.Back.Answer.Behavior == "allow")
		case "user":
			say(object{"type": "system", "subtype": "init", "session_id": conversation})
			turns.begin(m.Message.Content, flagValue("--append-system-prompt"))
		}
	})
}

type codexTalk struct {
	waits
	instructions string
}

func (t *codexTalk) note(method string, params object) {
	params["threadId"] = "bot-tid"
	say(object{"method": method, "params": params})
}

func (t *codexTalk) item(state string, item object) {
	method := "item/completed"
	if state == "running" {
		method = "item/started"
	}
	if item["type"] != "agentMessage" {
		item["status"] = map[string]string{"running": "inProgress", "done": "completed", "failed": "declined"}[state]
	}
	t.note(method, object{"item": item})
}

func (t *codexTalk) write(id, text string) {
	t.note("item/agentMessage/delta", object{"itemId": id, "delta": text})
}

func (t *codexTalk) wrote(id, text string) {
	t.item("done", object{"type": "agentMessage", "id": id, "text": text})
}

func (t *codexTalk) tool(id, command, output, state string) {
	t.item(state, object{"type": "commandExecution", "id": id, "command": "/bin/bash -lc '" + command + "'", "aggregatedOutput": output})
}

func (t *codexTalk) edit(id, path, before, after, state string) {
	diff := "@@ -1 +1 @@\n-" + before + "+" + after
	t.item(state, object{"type": "fileChange", "id": id, "changes": []any{object{"path": path, "kind": object{"type": "update"}, "diff": diff}}})
}

func (t *codexTalk) request(ctx context.Context, id, method string, params object) bool {
	params["threadId"], params["itemId"] = "bot-tid", id
	return t.question(ctx, "r-"+id, object{"id": "r-" + id, "method": method, "params": params})
}

func (t *codexTalk) ask(ctx context.Context, id, command string) bool {
	folder, _ := os.Getwd()
	return t.request(ctx, id, "item/commandExecution/requestApproval", object{
		"kind": "command", "command": "/bin/bash -lc '" + command + "'", "cwd": folder, "reason": "Clean up",
	})
}

func (t *codexTalk) askEdit(ctx context.Context, id, _, _, _ string) bool {
	return t.request(ctx, id, "item/fileChange/requestApproval", object{})
}

func (t *codexTalk) strange() {
	say(object{"id": "strange", "method": "item/tool/requestUserInput", "params": object{}})
}

func (t *codexTalk) end(failure, info string, stopped bool) {
	turn := object{"id": "turn", "status": "completed", "error": nil}
	if failure != "" {
		turn["status"], turn["error"] = "failed", object{"message": failure, "codexErrorInfo": info}
	}
	if stopped {
		turn["status"] = "interrupted"
	}
	t.note("turn/completed", object{"turn": turn})
}

// fakeCodexServer also has the models, which FoxTerm asks the same program for.
func fakeCodexServer() {
	talk := &codexTalk{waits: waits{open: map[string]chan bool{}}}
	turns := botTurns{talk: talk}
	fmt.Println("not JSON")
	eachMessage(func(raw []byte) {
		var m struct {
			ID     any
			Method string
			Params struct {
				Instructions string `json:"developerInstructions"`
				Thread       string `json:"threadId"`
				Input        []struct{ Text string }
				Items        []struct{ Content []struct{ Text string } }
			}
			Result struct{ Decision string }
		}
		if err := json.Unmarshal(raw, &m); err != nil {
			panic(err)
		}
		reply := func(result any) { say(object{"id": m.ID, "result": result}) }
		switch m.Method {
		case "":
			if id, ok := m.ID.(string); ok {
				talk.answer(id, m.Result.Decision == "accept")
			}
		case "initialize":
			reply(object{})
			say(object{"method": "note"})
		case "model/list":
			reply(object{"data": []any{
				object{"id": "x", "model": "gpt-x", "displayName": "GPT-X", "description": "New", "hidden": false},
				object{"id": "y", "model": "gpt-y", "displayName": "GPT-Y", "hidden": true},
			}})
		case "thread/resume":
			if m.Params.Thread == BotGone {
				say(object{"id": m.ID, "error": object{"code": -32600, "message": "no rollout found for thread id " + BotGone}})
				return
			}
			// Like the real one, it does not take the new instructions.
			talk.instructions = "old instructions"
			reply(object{"thread": object{"id": "bot-tid"}})
		case "thread/start":
			talk.instructions = m.Params.Instructions
			reply(object{"thread": object{"id": "bot-tid"}})
		case "thread/inject_items":
			talk.instructions = m.Params.Items[0].Content[0].Text
			reply(object{})
		case "turn/start":
			reply(object{"turn": object{"id": "turn"}})
			talk.note("turn/started", object{"turn": object{"id": "turn"}})
			turns.begin(m.Params.Input[0].Text, talk.instructions)
		case "turn/interrupt":
			turns.stop()
			reply(object{})
		}
	})
}
