package mcpserver

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"foxterm/internal/control"
	"foxterm/internal/session"
)

// This test binary also acts as the hook and as a fake Claude and Codex, so that no
// quota is used.
func TestMain(m *testing.M) {
	switch name := strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe"); {
	case name == "my-shell": // see program
		if err := os.WriteFile("used", nil, 0o600); err != nil {
			panic(err)
		}
		time.Sleep(5 * time.Minute)
	case name == "old-cli":
		fmt.Fprintln(os.Stderr, "unknown option")
		os.Exit(1)
	case len(os.Args) == 3 && os.Args[1] == "linger":
		if err := os.WriteFile(os.Args[2], []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
			panic(err)
		}
		time.Sleep(5 * time.Minute)
	case len(os.Args) == 3 && os.Args[1] == "in-session":
		fmt.Print(control.NewClient(os.Args[2]).InChild(context.Background(), session.Ancestors()))
	case len(os.Args) > 1 && os.Args[1] == "hook":
		target := []string{os.Getenv(session.HookSocketEnv), os.Getenv(session.HookIDEnv)}
		if len(os.Args) == 4 {
			target = os.Args[2:]
		}
		e, err := session.ParseHook(os.Stdin)
		if err == nil {
			err = control.NewClient(target[0]).Hook(context.Background(), target[1], e)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case slices.Contains(os.Args, "--safe-mode"):
		fakeModels(`{"type":"control_response","response":{"subtype":"success","response":{"models":[
			{"value":"default","displayName":"Default"},
			{"value":"opus","displayName":"Opus","description":"Big"},
			{"value":"--bad","displayName":"Bad"}]}}}`)
	case len(os.Args) == 2 && os.Args[1] == "app-server":
		fakeModels(`{"id":0,"result":{}}`, `{"method":"note"}`, `{"id":1,"result":{"data":[
			{"id":"x","model":"gpt-x","displayName":"GPT-X","description":"New","hidden":false},
			{"id":"y","model":"gpt-y","displayName":"GPT-Y","hidden":true}]}}`)
	case slices.Contains(os.Args, "--settings"):
		fakeClaude()
	case slices.Contains(os.Args, "--no-daemon"):
		fakeCodex()
	case len(os.Args) == 2 && os.Args[1] == "in-child":
		fmt.Print(session.InChild())
	default:
		os.Exit(m.Run())
	}
}

// flagValue returns the argument after flag, or "" without the flag.
func flagValue(flag string) string {
	if i := slices.Index(os.Args, flag); i >= 0 {
		return os.Args[i+1]
	}
	return ""
}

// fakeModels answers a request for the models, then waits for more input like the real CLIs.
func fakeModels(answers ...string) {
	in := bufio.NewScanner(os.Stdin)
	in.Scan()
	fmt.Println("not JSON")
	for _, a := range answers {
		fmt.Println(strings.ReplaceAll(a, "\n", ""))
	}
	for in.Scan() {
	}
	time.Sleep(time.Minute)
}

func fakeClaude() {
	var settings struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Command string
				Args    []string
			}
		}
	}
	if err := json.Unmarshal([]byte(os.Args[slices.Index(os.Args, "--settings")+1]), &settings); err != nil {
		panic(err)
	}
	fire := func(event string, extra map[string]any) {
		in := map[string]any{"session_id": "sid", "hook_event_name": event}
		for k, v := range extra {
			in[k] = v
		}
		body, _ := json.Marshal(in)
		h := settings.Hooks[event][0].Hooks[0]
		cmd := exec.Command(h.Command, h.Args...)
		cmd.Stdin = strings.NewReader(string(body))
		if out, err := cmd.CombinedOutput(); err != nil {
			fmt.Println(err, string(out))
		}
	}
	permission := map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": "rm x"}}

	source := "startup"
	if i := slices.Index(os.Args, "--resume"); i >= 0 {
		if os.Args[i+1] != "sid" {
			fmt.Println("No conversation found with session ID: " + os.Args[i+1])
			os.Exit(1)
		}
		source = "resume"
	}
	fmt.Printf("FAKE source=%s model=%v ", source, slices.Contains(os.Args, "--model"))
	fmt.Printf("nested=%q child=%s ", os.Getenv("CLAUDECODE"), os.Getenv(session.ChildMarker))
	fmt.Printf("mode=%s using=%s\n", flagValue("--permission-mode"), flagValue("--model"))
	if cwd, _ := os.Getwd(); strings.HasSuffix(cwd, "untrusted") {
		fmt.Println("Trust this repository?")
	} else {
		fire("SessionStart", map[string]any{"source": source})
	}
	waiting := false
	for in := bufio.NewScanner(os.Stdin); in.Scan(); {
		line := in.Text()
		if waiting {
			waiting = false
			fire("PostToolUse", permission)
			fire("Stop", map[string]any{"last_assistant_message": "permission answered"})
			continue
		}
		fire("UserPromptSubmit", nil)
		switch line {
		case "need permission":
			waiting = true
			fire("PermissionRequest", permission)
			fmt.Println("Allow rm x?")
		case "exit":
			os.Exit(3)
		case "in session?":
			exe, _ := os.Executable()
			socket := settings.Hooks["Stop"][0].Hooks[0].Args[1]
			out, err := exec.Command(exe, "in-session", socket).CombinedOutput()
			fire("Stop", map[string]any{"last_assistant_message": fmt.Sprintf("in session: %s %v", out, err)})
		default:
			time.Sleep(300 * time.Millisecond)
			fire("Stop", map[string]any{"last_assistant_message": "echo: " + line})
		}
	}
}

// fakeCodex shows its state in the terminal title. A folder named "nohooks" stands for a user
// who has not approved the hooks.
func fakeCodex() {
	cwd, _ := os.Getwd()
	title := func(s string) { fmt.Printf("\x1b]0;%s\a", s) }
	fire := func(event string, extra map[string]any) {
		in := map[string]any{"session_id": "cid", "hook_event_name": event}
		for k, v := range extra {
			in[k] = v
		}
		body, _ := json.Marshal(in)
		re := regexp.MustCompile("^hooks." + event + `=.*command=("(?:[^"\\]|\\.)*")`)
		for _, a := range os.Args {
			if m := re.FindStringSubmatch(a); m != nil && !strings.HasSuffix(cwd, "nohooks") {
				var command string
				if err := json.Unmarshal([]byte(m[1]), &command); err != nil {
					panic(err)
				}
				cmd := hookShell(command)
				cmd.Stdin = strings.NewReader(string(body))
				if out, err := cmd.CombinedOutput(); err != nil || len(out) > 0 {
					fmt.Println(err, string(out))
				}
			}
		}
	}

	source := "startup"
	if os.Args[1] == "resume" {
		if os.Args[2] != "cid" {
			fmt.Println("ERROR: No saved session found with ID " + os.Args[2])
			os.Exit(1)
		}
		source = "resume"
	}
	fmt.Printf("CODEX source=%s model=%v child=%s\n", source, slices.Contains(os.Args, "-m"), os.Getenv(session.ChildMarker))
	fmt.Printf("using=%s sandbox=%s\n", flagValue("-m"), flagValue("-s"))
	title("Ready")
	title("⠋ Starting")
	time.Sleep(700 * time.Millisecond)
	title("Ready")
	asking := false
	for in := bufio.NewScanner(os.Stdin); in.Scan(); {
		line := in.Text()
		if asking {
			asking = false
			title("⠋ Working")
			fire("Stop", map[string]any{"last_assistant_message": "permission answered"})
			title("Ready")
			continue
		}
		fire("UserPromptSubmit", nil)
		title("⠋ Working")
		if line == "need permission" {
			asking = true
			fire("PermissionRequest", map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": "rm x", "description": "why"}})
			title("[ ! ] Action Required")
			fmt.Println("Allow rm x?")
			continue
		}
		time.Sleep(300 * time.Millisecond)
		fire("Stop", map[string]any{"last_assistant_message": "echo: " + line})
		title("Ready")
	}
}

type harness struct {
	t       *testing.T
	manager *session.Manager
	client  *control.Client
	mcp     *mcp.ClientSession
}

// fastExit keeps the race detector from delaying the exit of every hook and fake CLI by a second.
// It does not affect the test process.
const fastExit = "GORACE=atexit_sleep_ms=0"

func newHarness(t *testing.T) *harness {
	t.Helper()
	return openHarness(t, filepath.Join(t.TempDir(), "projects.json"))
}

func openHarness(t *testing.T, store string) *harness {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// Unix socket paths are limited to about 104 bytes, so t.TempDir can be too long.
	dir, err := os.MkdirTemp("", "aci")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s")
	l, ok, err := control.Listen(socket)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	m, err := session.NewManager(session.Config{
		Options: session.Options{Claude: exe, Codex: exe},
		Hook:    []string{exe, "hook"}, Socket: socket, Env: append(os.Environ(), "CLAUDECODE=1", "SHELL=/bin/bash", fastExit),
		Store: store, StartTimeout: 3 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	go control.Serve(l, m, func() {})
	t.Cleanup(func() { m.Shutdown(); l.Close() })
	c := control.NewClient(socket)
	return &harness{t: t, manager: m, client: c, mcp: connect(t, c, false)}
}

func connect(t *testing.T, c *control.Client, child bool) *mcp.ClientSession {
	t.Helper()
	a, b := mcp.NewInMemoryTransports()
	server := New("test", c, func(context.Context) error { return nil }, child)
	if _, err := server.Connect(t.Context(), a, nil); err != nil {
		t.Fatal(err)
	}
	s, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(t.Context(), b, nil)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (h *harness) call(tool string, args map[string]any) (string, bool) {
	h.t.Helper()
	r, err := h.mcp.CallTool(h.t.Context(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		h.t.Fatalf("%s: %v", tool, err)
	}
	return r.Content[0].(*mcp.TextContent).Text, r.IsError
}

func (h *harness) want(pattern, tool string, args map[string]any) {
	h.t.Helper()
	text, isErr := h.call(tool, args)
	if isErr || !regexp.MustCompile("(?s)"+pattern).MatchString(text) {
		h.t.Fatalf("%s: does not match %q:\n%s", tool, pattern, text)
	}
}

func (h *harness) deny(tool string, args map[string]any) {
	h.t.Helper()
	if text, isErr := h.call(tool, args); !isErr {
		h.t.Fatalf("%s should be rejected:\n%s", tool, text)
	}
}

// answer confirms or declines sending as the user would, once the session asks for it.
func (h *harness) answer(name string, ok bool) {
	h.t.Helper()
	h.eventually("confirmation of "+name, func() bool {
		return slices.ContainsFunc(h.manager.List(), func(i session.Info) bool {
			return i.Address() == name && i.Status == session.Confirm && h.manager.Confirm(i.ID, i.ConfirmID, ok) == nil
		})
	})
}

// send types text and submits it, with the user's confirmation.
func (h *harness) send(pattern, name, text string) {
	h.t.Helper()
	h.want(`not submitted`, "input_prompt", args{"name": name, "text": text})
	type result struct {
		text  string
		isErr bool
	}
	done := make(chan result, 1)
	go func() {
		r, err := h.mcp.CallTool(h.t.Context(), &mcp.CallToolParams{Name: "send", Arguments: args{"name": name}})
		if err != nil {
			done <- result{err.Error(), true}
			return
		}
		done <- result{r.Content[0].(*mcp.TextContent).Text, r.IsError}
	}()
	h.answer(name, true)
	if r := <-done; r.isErr || !regexp.MustCompile("(?s)"+pattern).MatchString(r.text) {
		h.t.Fatalf("send: does not match %q:\n%s", pattern, r.text)
	}
}

func (h *harness) eventually(what string, ok func() bool) {
	h.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			h.t.Fatalf("did not happen: %s", what)
		}
	}
}

// leave ends the program of a terminal on Windows, where a folder cannot be moved or deleted while a
// program runs in it. It returns the status that the terminal has from then on.
func (h *harness) leave(id string) session.Status {
	h.t.Helper()
	status := func() session.Status {
		for _, p := range h.manager.Projects() {
			for _, i := range p.Terminals {
				if i.ID == id {
					return i.Status
				}
			}
		}
		return ""
	}
	if runtime.GOOS == "windows" {
		if err := h.manager.Input(id, "exit\r", ""); err != nil {
			h.t.Fatal(err)
		}
		h.eventually("program ended", func() bool { return status() == session.Ended })
	}
	return status()
}

// folder creates a project folder with the given name.
func folder(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

// program copies this test binary to a program with another name, by which TestMain knows what to do.
// A script would not run on Windows.
func program(t *testing.T, dir, name string) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if runtime.GOOS == "windows" {
		path += ".exe"
	}
	if err := os.WriteFile(path, body, 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

type args = map[string]any

func TestConversation(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	cwd := folder(t, "shop")
	h.want(`session: shop/a\n.*status: idle.*nested="" child=1`, "start", args{"name": "a", "cwd": cwd})
	h.deny("start", args{"name": "a", "cwd": cwd})

	h.send(`status:`, "shop/a", "hello; world;")
	h.want(`status: idle.*echo: hello; world;`, "wait", args{"name": "shop/a", "timeout_seconds": 10})
	h.want(`status: idle`, "key", args{"name": "shop/a", "keys": []string{"Shift+Tab"}})
	// The fake CLI reads the bytes of the key as part of the next line. Windows passes on a tab.
	h.send(`status:`, "shop/a", "again")
	h.want(`status: idle.*echo: [^\n]*(\[Z|\t)again`, "wait", args{"name": "shop/a", "timeout_seconds": 10})

	h.send(`status:`, "shop/a", "need permission")
	h.want(`status: permission.*Bash rm x.*window`, "wait", args{"name": "shop/a", "timeout_seconds": 10})
	h.eventually("dialog shown", func() bool {
		text, _ := h.call("screen", args{"name": "shop/a", "history": 10})
		return strings.Contains(text, "Allow rm x?")
	})
	h.deny("key", args{"name": "shop/a", "keys": []string{"Enter"}})
	h.deny("key", args{"name": "shop/a", "keys": []string{"Shift+Tab"}})
	h.deny("input_prompt", args{"name": "shop/a", "text": "yes"})
	h.want(`^shop/a\tpermission\t`, "list", nil)

	// The user answers from the UI.
	if err := h.manager.Input(h.manager.List()[0].ID, "\r", ""); err != nil {
		t.Fatal(err)
	}
	h.eventually("permission answered", func() bool {
		i := h.manager.List()[0]
		return i.LastMessage == "permission answered" && i.Status == session.Idle
	})
	h.want(`claude --resume sid`, "stop", args{"name": "shop/a"})
	h.want(`No sessions`, "list", nil)
}

// Nothing is submitted over MCP until the user agrees.
func TestSendNeedsConfirmation(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.want(`status: idle`, "start", args{"name": "a", "cwd": folder(t, "shop")})
	id := h.manager.List()[0].ID
	status := func() session.Status { return h.manager.List()[0].Status }
	ask := func() {
		t.Helper()
		// The agent stops waiting, but the question stays open.
		ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
		defer cancel()
		_, _ = h.client.Submit(ctx, "shop/a")
		if status() != session.Confirm {
			t.Fatal(status())
		}
	}

	if h.manager.Confirm(id, "", true) == nil {
		t.Fatal("confirmed without a question")
	}
	h.want(`status: idle\nThe text is not submitted`, "input_prompt", args{"name": "shop/a", "text": "one"})
	h.deny("input_prompt", args{"name": "shop/a", "text": "two\nlines"})
	h.deny("key", args{"name": "shop/a", "keys": []string{"Enter"}})
	h.deny("send", args{"name": "shop/a", "text": "one"})

	ask()
	h.deny("input_prompt", args{"name": "shop/a", "text": "x"})
	h.deny("key", args{"name": "shop/a", "keys": []string{"Escape"}})
	h.deny("send", args{"name": "shop/a"})
	h.want(`status: confirm.*has not confirmed`, "wait", args{"name": "shop/a", "timeout_seconds": 1})
	h.answer("shop/a", false)
	h.want(`status: idle\n.*declined to send`, "wait", args{"name": "shop/a", "timeout_seconds": 5})

	// The declined text is still there. wait covers both the confirmation and the turn.
	h.want(`status: idle`, "input_prompt", args{"name": "shop/a", "text": "two"})
	ask()
	go h.answer("shop/a", true)
	h.want(`status: idle.*echo: onetwo$`, "wait", args{"name": "shop/a", "timeout_seconds": 10})

	// Pressing Enter in the terminal counts as a confirmation and submits only once.
	h.want(`status: idle`, "input_prompt", args{"name": "shop/a", "text": "three"})
	ask()
	question := h.manager.List()[0].ConfirmID
	if err := h.manager.Input(id, "\r", question); err != nil {
		t.Fatal(err)
	}
	h.want(`status: idle.*echo: three$`, "wait", args{"name": "shop/a", "timeout_seconds": 10})
	if h.manager.Confirm(id, question, true) == nil {
		t.Fatal("confirmed twice")
	}
}

// An answer that arrives late, for example over a slow network, must not answer the next question.
func TestLateAnswers(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.want(`status: idle`, "start", args{"name": "a", "cwd": folder(t, "shop")})
	id := h.manager.List()[0].ID
	ask := func(text string) (confirmID string) {
		t.Helper()
		h.want(`status: idle`, "input_prompt", args{"name": "shop/a", "text": text})
		ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
		defer cancel()
		_, _ = h.client.Submit(ctx, "shop/a")
		i := h.manager.List()[0]
		if i.Status != session.Confirm || i.ConfirmID == "" {
			t.Fatalf("%+v", i)
		}
		return i.ConfirmID
	}
	open := func(confirmID string) {
		t.Helper()
		if i := h.manager.List()[0]; i.Status != session.Confirm || i.ConfirmID != confirmID {
			t.Fatalf("the question is not open anymore: %+v", i)
		}
	}

	first := ask("one")
	if err := h.manager.Confirm(id, first, false); err != nil {
		t.Fatal(err)
	}
	if i := h.manager.List()[0]; i.ConfirmID != "" {
		t.Errorf("a declined question has the ID %q", i.ConfirmID)
	}
	// Enter was meant for the question, not for the text without one.
	if h.manager.Input(id, "\r", first) == nil {
		t.Error("Enter was pressed after the question was declined")
	}
	second := ask("two")
	if second == first {
		t.Fatal("the ID was used again")
	}
	for _, old := range []string{first, ""} {
		if h.manager.Confirm(id, old, true) == nil || h.manager.Confirm(id, old, false) == nil {
			t.Errorf("the answer for %q was accepted", old)
		}
		for _, data := range []string{"\r", "y\r"} {
			if h.manager.Input(id, data, old) == nil {
				t.Errorf("%q for %q was accepted", data, old)
			}
		}
	}
	open(second)

	// Other keys leave the question open.
	if err := h.manager.Input(id, "x", ""); err != nil {
		t.Fatal(err)
	}
	open(second)
	// The window sends keys together that are pressed during a call.
	if err := h.manager.Input(id, "y\r", second); err != nil {
		t.Fatal(err)
	}
	if i := h.manager.List()[0]; i.Status == session.Confirm {
		t.Fatal("Enter with other keys did not answer the question")
	}
	h.want(`status: idle`, "wait", args{"name": "shop/a", "timeout_seconds": 10})
	if last := h.manager.List()[0].LastMessage; last != "echo: onetwoxy" {
		t.Errorf("the program got %q", last)
	}
}

// The user can turn off confirming in the settings, also while sessions are open.
func TestSendWithoutConfirmation(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.want(`status: idle`, "start", args{"name": "a", "cwd": folder(t, "shop")})
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	h.manager.Configure(session.Options{Claude: exe, Codex: exe, SkipConfirm: true})
	h.want(`not submitted`, "input_prompt", args{"name": "shop/a", "text": "hello"})
	h.want(`status: working`, "send", args{"name": "shop/a"})
	h.want(`status: idle.*echo: hello$`, "wait", args{"name": "shop/a", "timeout_seconds": 10})
	// Nobody would see which command is chosen from the list.
	h.deny("input_prompt", args{"name": "shop/a", "text": "/"})
	h.deny("key", args{"name": "shop/a", "keys": []string{"Enter"}})

	// Permission dialogs are still only for the user.
	h.want(`not submitted`, "input_prompt", args{"name": "shop/a", "text": "need permission"})
	h.want(`status: working`, "send", args{"name": "shop/a"})
	h.want(`status: permission`, "wait", args{"name": "shop/a", "timeout_seconds": 10})
	h.deny("send", args{"name": "shop/a"})
}

func TestCodexConversation(t *testing.T) {
	t.Parallel()
	store := filepath.Join(t.TempDir(), "projects.json")
	h := openHarness(t, store)
	cwd := folder(t, "shop")
	h.deny("start", args{"agent": "codex", "name": "a", "cwd": cwd, "permission_mode": "plan"})
	h.deny("start", args{"agent": "shell", "name": "a", "cwd": cwd})
	// Ready is shown for a moment before the MCP servers start, and must not count.
	h.want(`session: shop/a\n.*status: idle.*source=startup model=true child=1`, "start", args{"agent": "codex", "name": "a", "cwd": cwd, "model": "m"})
	h.want(`^shop/a\tidle\t[^\t]*\tcodex$`, "list", nil)

	h.send(`status:`, "shop/a", "hello")
	h.want(`status: idle.*echo: hello`, "wait", args{"name": "shop/a", "timeout_seconds": 10})
	h.deny("input_prompt", args{"name": "shop/a", "text": "/permissions"})
	h.deny("key", args{"name": "shop/a", "keys": []string{"Left"}})

	h.send(`status:`, "shop/a", "need permission")
	h.eventually("permission", func() bool { return h.manager.List()[0].Status == session.Permission })
	h.want(`status: permission.*Bash rm x.*window`, "wait", args{"name": "shop/a", "timeout_seconds": 10})
	h.deny("key", args{"name": "shop/a", "keys": []string{"Enter"}})
	h.deny("input_prompt", args{"name": "shop/a", "text": "yes"})
	if err := h.manager.Input(h.manager.List()[0].ID, "\r", ""); err != nil {
		t.Fatal(err)
	}
	h.eventually("permission answered", func() bool {
		i := h.manager.List()[0]
		return i.LastMessage == "permission answered" && i.Status == session.Idle
	})
	h.manager.Shutdown()

	h = openHarness(t, store)
	h.want(`^shop/a\tsaved\t`, "list", nil)
	h.want(`status: idle.*source=resume model=false`, "resume", args{"name": "shop/a"})
	h.send(`status:`, "shop/a", "again")
	h.want(`echo: again`, "wait", args{"name": "shop/a", "timeout_seconds": 10})
	h.want(`codex resume cid`, "stop", args{"name": "shop/a"})
}

// Without the hooks, the status still works and the user is told what is missing.
func TestCodexWithoutHooks(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.want(`status: idle`, "start", args{"agent": "codex", "name": "a", "cwd": folder(t, "nohooks")})
	h.send(`status: working`, "nohooks/a", "hello")
	h.want(`status: idle.*error: .*/hooks`, "wait", args{"name": "nohooks/a", "timeout_seconds": 10})
	if h.manager.List()[0].Resumable {
		t.Fatal("there is no conversation ID to resume")
	}
}

func TestCodexLostConversationStartsOver(t *testing.T) {
	t.Parallel()
	store := filepath.Join(t.TempDir(), "projects.json")
	body := fmt.Sprintf(`{"projects":[{"name":"shop","path":%q,"terminals":[{"kind":"codex","name":"a","cwd":%[1]q,"permissionMode":"manual","conversation":"gone"}]}]}`, t.TempDir())
	if err := os.WriteFile(store, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	h := openHarness(t, store)
	h.want(`status: ended.*No saved session found`, "resume", args{"name": "shop/a"})
	h.want(`status: idle.*source=startup`, "resume", args{"name": "shop/a"})
}

// Codex does not pass the marker on to its MCP servers, so the app is asked about their parents.
func TestSessionIsFoundThroughParents(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.want(`status: idle`, "start", args{"name": "a", "cwd": folder(t, "shop")})
	h.send(`status:`, "shop/a", "in session?")
	h.want(`status: idle.*in session: true <nil>`, "wait", args{"name": "shop/a", "timeout_seconds": 10})
	if h.client.InChild(t.Context(), session.Ancestors()) {
		t.Error("the test does not run in a session")
	}
	h.manager.Shutdown()
	if h.client.InChild(t.Context(), []int{os.Getpid()}) {
		t.Error("the app does not run in a session")
	}
}

func TestTrustDialogNeedsHuman(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.want(`status: starting.*window.*Trust this`, "start", args{"name": "b", "cwd": folder(t, "untrusted")})
	h.deny("key", args{"name": "untrusted/b", "keys": []string{"Enter"}})
}

func TestExitedProcess(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.want(`status: idle`, "start", args{"name": "c", "cwd": folder(t, "shop")})
	h.send(`status`, "shop/c", "exit")
	h.want(`status: ended.*FAKE`, "wait", args{"name": "shop/c", "timeout_seconds": 5})
	h.want(`status: idle.*source=resume`, "resume", args{"name": "shop/c"})
	h.want(`Session closed`, "stop", args{"name": "shop/c"})
}

func TestInvalidArguments(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.deny("start", args{"name": "d", "cwd": "relative"})
	h.deny("start", args{"name": "Bad Name", "cwd": t.TempDir()})
	h.deny("start", args{"name": "d", "cwd": t.TempDir(), "permission_mode": "bypassPermissions"})
	h.deny("start", args{"name": "d", "cwd": t.TempDir(), "model": "--dangerously-skip-permissions"})
	h.deny("screen", args{"name": "does-not/exist"})
	h.deny("screen", args{"name": "no-project"})
	h.deny("key", args{"name": "x/d", "keys": []string{"Ctrl+Z"}})
}

// Starting in auto mode is for the UI only, even if the MCP schema is bypassed, and it survives reopening the session.
func TestAutoModeIsOnlyForUI(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	cwd := folder(t, "shop")
	h.deny("start", args{"name": "a", "cwd": cwd, "permission_mode": session.AutoMode})
	if _, err := h.client.Start(t.Context(), session.StartOptions{Name: "a", Cwd: cwd, PermissionMode: session.AutoMode}); err == nil {
		t.Fatal("the socket accepted auto mode")
	}
	if p := h.manager.Projects(); len(p) != 0 {
		t.Fatalf("%+v", p)
	}
	if _, err := h.manager.Start(session.StartOptions{Name: "a", Cwd: cwd, PermissionMode: session.AutoMode}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.manager.WaitReady(t.Context(), "shop/a"); err != nil {
		t.Fatal(err)
	}
	h.send(`status: working`, "shop/a", "exit")
	h.want(`status: ended.*mode=auto`, "wait", args{"name": "shop/a", "timeout_seconds": 5})
	h.want(`status: idle.*source=resume.*mode=auto`, "resume", args{"name": "shop/a"})
}

// Without a model or permission mode, a session opened over MCP gets those of the settings, auto
// included.
func TestStartUsesSettings(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	h.manager.Configure(session.Options{Claude: exe, Codex: exe, Presets: map[session.Kind]session.Preset{
		session.Claude: {Model: "opus", PermissionMode: session.AutoMode},
		session.Codex:  {Model: "gpt-x", PermissionMode: "acceptEdits"},
	}})
	cwd := folder(t, "shop")
	h.want(`mode=auto using=opus\b`, "start", args{"name": "a", "cwd": cwd})
	h.want(`mode=plan using=sonnet\b`, "start", args{"name": "b", "cwd": cwd, "model": "sonnet", "permission_mode": "plan"})
	h.want(`mode=manual using=opus\b`, "start", args{"name": "c", "cwd": cwd, "permission_mode": "manual"})
	h.want(`using=gpt-x sandbox=workspace-write`, "start", args{"agent": "codex", "name": "d", "cwd": cwd})
	h.want(`using=m sandbox=read-only`, "start", args{"agent": "codex", "name": "e", "cwd": cwd, "model": "m", "permission_mode": "manual"})
	// The settings may choose auto, but an agent may still not ask for it.
	h.deny("start", args{"name": "f", "cwd": cwd, "permission_mode": session.AutoMode})
}

// The default mode passes no flag, also when resuming. An agent may not ask for it, but a session
// opened over MCP gets it if the settings say so.
func TestDefaultModeSendsNoFlag(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	cwd := folder(t, "shop")
	h.deny("start", args{"name": "a", "cwd": cwd, "permission_mode": session.DefaultMode})
	if _, err := h.client.Start(t.Context(), session.StartOptions{Name: "a", Cwd: cwd, PermissionMode: session.DefaultMode}); err == nil {
		t.Fatal("the socket accepted the default mode")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	h.manager.Configure(session.Options{Claude: exe, Codex: exe, Presets: map[session.Kind]session.Preset{
		session.Claude: {PermissionMode: session.DefaultMode},
		session.Codex:  {PermissionMode: session.DefaultMode},
	}})
	h.want(`mode= using=`, "start", args{"name": "a", "cwd": cwd})
	h.send(`status: working`, "shop/a", "exit")
	h.want(`status: ended`, "wait", args{"name": "shop/a", "timeout_seconds": 5})
	h.want(`status: idle.*source=resume.*mode= using=`, "resume", args{"name": "shop/a"})
	h.want(`using= sandbox=(\s|$)`, "start", args{"agent": "codex", "name": "b", "cwd": cwd})
}

func TestInvalidStartLeavesNoProject(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.deny("start", args{"name": "d", "cwd": t.TempDir(), "model": "--x"})
	if p := h.manager.Projects(); len(p) != 0 {
		t.Fatalf("leftover project: %+v", p)
	}
}

func TestProjects(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	shop := folder(t, "Online Shop")
	sub := filepath.Join(shop, "api")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	p, err := h.manager.CreateProject("", shop+"/")
	if err != nil || p.Name != "online-shop" || p.Path != shop {
		t.Fatal(p, err)
	}
	if _, err := h.manager.CreateProject("other", shop); err == nil {
		t.Fatal("the same folder was accepted twice")
	}
	if _, err := h.manager.CreateProject("online-shop", t.TempDir()); err == nil {
		t.Fatal("the same name was accepted twice")
	}

	// A subfolder joins the project that contains it; a sibling folder with the same prefix does not.
	h.want(`session: online-shop/a\n`, "start", args{"name": "a", "cwd": sub})
	sibling := shop + " 2"
	if err := os.Mkdir(sibling, 0o700); err != nil {
		t.Fatal(err)
	}
	h.want(`session: online-shop-2/a\n`, "start", args{"name": "a", "cwd": sibling})

	for _, want := range []string{"claude", "claude-2"} {
		if i, err := h.manager.Start(session.StartOptions{ProjectID: p.ID}); err != nil || i.Name != want || i.Cwd != shop {
			t.Fatal(i, err)
		}
	}
	if err := h.manager.RemoveProject(p.ID); err != nil {
		t.Fatal(err)
	}
	h.want(`^online-shop-2/a\t[^\n]*$`, "list", nil)
	if _, err := os.Stat(sub); err != nil {
		t.Fatal("the project folder was deleted too")
	}
}

func TestCreateProject(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	shop := folder(t, "Online Shop")
	sub := filepath.Join(shop, "api")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	h.want(`^project: online-shop\npath: `+regexp.QuoteMeta(shop)+`\n`, "create_project", args{"path": shop + "/"})
	h.want(`No sessions`, "list", nil)
	// Unlike with start, a subfolder can become a project of its own.
	h.want(`^project: backend\n`, "create_project", args{"path": sub, "name": "backend"})
	h.want(`session: backend/a\n`, "start", args{"name": "a", "cwd": sub})

	h.deny("create_project", args{})
	h.deny("create_project", args{"path": "relative"})
	h.deny("create_project", args{"path": filepath.Join(shop, "missing")})
	h.deny("create_project", args{"path": t.TempDir(), "name": "Bad Name"})
	h.deny("create_project", args{"path": t.TempDir(), "name": "backend"})
	h.deny("create_project", args{"path": shop, "name": "other"})
	if p := h.manager.Projects(); len(p) != 2 {
		t.Fatalf("%+v", p)
	}
}

func TestListProjects(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.want(`^No projects\.$`, "list_projects", nil)
	shop, blog := folder(t, "shop"), folder(t, "blog")
	h.want(`^project: shop\n`, "create_project", args{"path": shop})
	h.want(`^session: blog/a\n`, "start", args{"name": "a", "cwd": blog})
	h.want(`^shop\t`+regexp.QuoteMeta(shop)+`\nblog\t`+regexp.QuoteMeta(blog)+`$`, "list_projects", nil)
}

func TestUpdateProject(t *testing.T) {
	t.Parallel()
	store := filepath.Join(t.TempDir(), "projects.json")
	h := openHarness(t, store)
	shop, moved, blog := folder(t, "shop"), folder(t, "moved"), folder(t, "blog")
	h.want(`status: idle`, "start", args{"name": "a", "cwd": shop})
	h.want(`^project: blog\n`, "create_project", args{"path": blog})

	// A running session keeps running under its new full name.
	h.want(`^project: store\npath: `+regexp.QuoteMeta(shop)+`$`, "update_project", args{"name": "shop", "new_name": "store"})
	h.deny("input_prompt", args{"name": "shop/a", "text": "hello"})
	h.send(`status:`, "store/a", "hello")
	h.want(`status: idle.*echo: hello`, "wait", args{"name": "store/a", "timeout_seconds": 10})

	h.want(`^project: store\npath: `+regexp.QuoteMeta(moved)+`$`, "update_project", args{"name": "store", "path": moved + "/"})
	h.want(`^store/a\tidle\t`+regexp.QuoteMeta(shop)+`\t`, "list", nil)
	h.want(`^session: store/b\n`, "start", args{"name": "b", "cwd": moved})
	// The current values are not a conflict with the project itself.
	h.want(`^project: store\n`, "update_project", args{"name": "store", "new_name": "store", "path": moved})

	h.deny("update_project", args{"name": "store"})
	h.deny("update_project", args{"name": "shop", "new_name": "other"})
	h.deny("update_project", args{"name": "store", "new_name": "Bad Name"})
	h.deny("update_project", args{"name": "store", "new_name": "blog"})
	h.deny("update_project", args{"name": "store", "path": blog})
	// One invalid value means that the other is not applied either.
	h.deny("update_project", args{"name": "store", "new_name": "other", "path": filepath.Join(shop, "missing")})
	h.deny("update_project", args{"name": "store", "new_name": "other", "path": "relative"})
	h.deny("update_project", args{"name": "store", "new_name": "blog", "path": shop})

	// Unlike in the UI, sessions keep their folder even if it is gone.
	b := h.manager.List()[1]
	if b.Address() != "store/b" {
		t.Fatal(b.Address())
	}
	status := h.leave(b.ID)
	if err := errors.Join(os.Remove(moved), os.Mkdir(moved+"-2", 0o700)); err != nil {
		t.Fatal(err)
	}
	h.want(`^project: store\n`, "update_project", args{"name": "store", "path": moved + "-2"})
	h.want(`(^|\n)store/b\t`+string(status)+`\t`+regexp.QuoteMeta(moved)+`\t`, "list", nil)
	moved += "-2"
	h.manager.Shutdown()

	h = openHarness(t, store)
	h.want(`^store\t`+regexp.QuoteMeta(moved)+`\nblog\t`+regexp.QuoteMeta(blog)+`$`, "list_projects", nil)
	h.want(`^store/a\tsaved\t`, "list", nil)
}

func TestRenameProject(t *testing.T) {
	t.Parallel()
	store := filepath.Join(t.TempDir(), "projects.json")
	h := openHarness(t, store)
	h.want(`status: idle`, "start", args{"name": "a", "cwd": folder(t, "shop")})
	h.want(`^project: blog\n`, "create_project", args{"path": folder(t, "blog")})
	id := h.manager.Projects()[0].ID

	p, err := h.manager.RenameProject(id, "store")
	if err != nil || p.ID != id || p.Name != "store" || len(p.Terminals) != 1 || p.Terminals[0].Status != session.Idle {
		t.Fatal(p, err)
	}
	h.deny("screen", args{"name": "shop/a"})
	h.send(`status:`, "store/a", "hello")
	h.want(`status: idle.*echo: hello`, "wait", args{"name": "store/a", "timeout_seconds": 10})
	// The current name is not a conflict with the project itself.
	if _, err := h.manager.RenameProject(id, "store"); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"", "Bad Name", "blog"} {
		if _, err := h.manager.RenameProject(id, name); err == nil {
			t.Errorf("%q was accepted", name)
		}
	}
	if _, err := h.manager.RenameProject("missing", "other"); err == nil {
		t.Error("an unknown project was renamed")
	}
	h.manager.Shutdown()

	h = openHarness(t, store)
	h.want(`^store/a\tsaved\t`, "list", nil)
}

func TestChangeProjectFolder(t *testing.T) {
	t.Parallel()
	store := filepath.Join(t.TempDir(), "projects.json")
	h := openHarness(t, store)
	shop, other, blog := folder(t, "shop"), folder(t, "other"), folder(t, "blog")
	for _, sub := range []string{"api", "old"} {
		if err := os.Mkdir(filepath.Join(shop, sub), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	h.want(`status: idle`, "start", args{"name": "a", "cwd": shop})
	h.send(`status:`, "shop/a", "hello")
	h.want(`echo: hello`, "wait", args{"name": "shop/a", "timeout_seconds": 10})
	h.want(`status: idle`, "start", args{"name": "api", "cwd": filepath.Join(shop, "api")})
	h.want(`status: idle`, "start", args{"name": "old", "cwd": filepath.Join(shop, "old")})
	h.manager.Shutdown()

	h = openHarness(t, store)
	h.want(`^project: blog\n`, "create_project", args{"path": blog})
	id := h.manager.Projects()[0].ID
	ended, err := h.manager.Start(session.StartOptions{ProjectID: id, Name: "ended"})
	if err != nil {
		t.Fatal(err)
	}
	h.eventually("ready", func() bool { return h.manager.Projects()[0].Terminals[3].Status == session.Idle })
	if err := h.manager.Input(ended.ID, "exit\r", ""); err != nil {
		t.Fatal(err)
	}
	h.eventually("ended", func() bool { return h.manager.Projects()[0].Terminals[3].Status == session.Ended })
	shell, err := h.manager.Start(session.StartOptions{ProjectID: id, Kind: session.Shell})
	if err != nil {
		t.Fatal(err)
	}
	// check compares the folders of all terminals.
	check := func(path string, want map[string]string) {
		t.Helper()
		p := h.manager.Projects()[0]
		got := map[string]string{}
		for _, i := range p.Terminals {
			got[i.Name] = i.Cwd
		}
		if p.ID != id || p.Path != path || !reflect.DeepEqual(got, want) {
			t.Fatalf("path %s, terminals %v, want %s, %v", p.Path, got, path, want)
		}
	}
	change := func(path string) {
		t.Helper()
		if p, err := h.manager.ChangeProjectFolder(id, path); err != nil || p.Path != filepath.Clean(path) {
			t.Fatal(p, err)
		}
	}
	in := func(root string) map[string]string {
		return map[string]string{
			"a": root, "ended": root, "shell": root,
			"api": filepath.Join(root, "api"), "old": filepath.Join(shop, "old"),
		}
	}

	// Terminals stay in a folder that still exists.
	change(other + "/")
	check(other, in(shop))
	change(shop)

	status := h.leave(shell.ID)
	moved := filepath.Join(t.TempDir(), "moved")
	if err := errors.Join(os.Rename(shop, moved), os.Remove(filepath.Join(moved, "old"))); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{blog, shop, "relative", ""} {
		if _, err := h.manager.ChangeProjectFolder(id, path); err == nil {
			t.Errorf("%q was accepted", path)
		}
	}
	if _, err := h.manager.ChangeProjectFolder("missing", moved); err == nil {
		t.Error("the folder of an unknown project was changed")
	}
	check(shop, in(shop))

	change(moved)
	check(moved, in(moved))
	if s := h.manager.Projects()[0].Terminals[4].Status; s != status {
		t.Errorf("the shell is %s", s)
	}
	h.manager.Shutdown()

	h = openHarness(t, store)
	id = h.manager.Projects()[0].ID
	check(moved, in(moved))
	h.want(`status: idle.*source=resume`, "resume", args{"name": "shop/a"})
	h.want(`status: idle`, "resume", args{"name": "shop/api"})
	h.deny("resume", args{"name": "shop/old"})
}

func TestMoveProject(t *testing.T) {
	t.Parallel()
	store := filepath.Join(t.TempDir(), "projects.json")
	h := openHarness(t, store)
	id := map[string]string{"": "", "missing": "missing"}
	for _, name := range []string{"a", "b", "c", "d"} {
		p, err := h.manager.CreateProject(name, folder(t, name))
		if err != nil {
			t.Fatal(err)
		}
		id[name] = p.ID
	}
	// check compares the order of the projects.
	check := func(want string) {
		t.Helper()
		if got := order(h.manager); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
	for _, c := range []struct {
		name, before string
		pinned       bool
		want         string
	}{
		{"c", "a", false, "c a b d"},
		{"c", "d", false, "a b c d"},
		{"a", "", false, "b c d a"},
		{"d", "", true, "*d b c a"},
		{"a", "", true, "*d *a b c"},
		{"c", "d", true, "*c *d *a b"},
		{"d", "", true, "*c *a *d b"},
		{"a", "b", false, "*c *d a b"},
		// A place that is gone, or in the other group.
		{"a", "missing", false, "*c *d b a"},
		{"c", "missing", true, "*d *c b a"},
		{"a", "d", false, "*d *c b a"},
		{"b", "a", true, "*d *c *b a"},
	} {
		if err := h.manager.MoveProject(id[c.name], id[c.before], c.pinned); err != nil {
			t.Fatal(err)
		}
		check(c.want)
	}
	if err := h.manager.MoveProject("missing", id["a"], true); err == nil {
		t.Error("an unknown project was moved")
	}
	check("*d *c *b a")

	if _, err := h.manager.CreateProject("e", folder(t, "e")); err != nil {
		t.Fatal(err)
	}
	check("*d *c *b a e")
	if p, err := h.manager.RenameProject(id["c"], "x"); err != nil || !p.Pinned {
		t.Fatal(p, err)
	}
	if p, err := h.manager.ChangeProjectFolder(id["c"], folder(t, "x")); err != nil || !p.Pinned {
		t.Fatal(p, err)
	}
	h.want(`^d\t[^\t\n]+\nx\t[^\t\n]+\nb\t[^\t\n]+\na\t[^\t\n]+\ne\t[^\t\n]+$`, "list_projects", nil)
	h.manager.Shutdown()

	h = openHarness(t, store)
	check("*d *x *b a e")
}

// order returns the names of all projects. Pinned projects have an asterisk.
func order(m *session.Manager) string {
	var names []string
	for _, p := range m.Projects() {
		if p.Pinned {
			p.Name = "*" + p.Name
		}
		names = append(names, p.Name)
	}
	return strings.Join(names, " ")
}

func TestPinnedProjectsComeFirst(t *testing.T) {
	t.Parallel()
	for body, want := range map[string]string{
		// Written before projects could be pinned.
		`{"projects":[{"name":"b","path":"/b","terminals":[]},{"name":"a","path":"/a","terminals":[]}]}`:                                                 "b a",
		`{"projects":[{"name":"a","path":"/a"},{"name":"b","path":"/b","pinned":true},{"name":"c","path":"/c"},{"name":"d","path":"/d","pinned":true}]}`: "*b *d a c",
	} {
		store := filepath.Join(t.TempDir(), "projects.json")
		if err := os.WriteFile(store, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := order(openHarness(t, store).manager); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestProjectFolder(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	shop := folder(t, "shop")
	p, err := h.manager.CreateProject("", shop)
	if err != nil {
		t.Fatal(err)
	}
	if path, err := h.manager.ProjectFolder(p.ID); err != nil || path != shop {
		t.Fatal(path, err)
	}
	if err := os.Remove(shop); err != nil {
		t.Fatal(err)
	}
	if _, err := h.manager.ProjectFolder(p.ID); err == nil || !strings.Contains(err.Error(), shop) {
		t.Error(err)
	}
	if _, err := h.manager.ProjectFolder("missing"); err == nil {
		t.Error("an unknown project has a folder")
	}
}

func TestDeleteProject(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	shop := folder(t, "shop")
	h.want(`status: idle`, "start", args{"name": "a", "cwd": shop})
	shell, err := h.manager.Start(session.StartOptions{ProjectID: h.manager.Projects()[0].ID, Kind: session.Shell})
	if err != nil {
		t.Fatal(err)
	}
	h.deny("delete_project", args{"name": "shop"})
	h.want(`Session closed`, "stop", args{"name": "shop/a"})
	// The shell belongs to the user, so it must survive.
	if text, isErr := h.call("delete_project", args{"name": "shop"}); !isErr || !strings.Contains(text, "app window") {
		t.Fatal(text)
	}
	if p := h.manager.Projects(); len(p) != 1 || len(p[0].Terminals) != 1 || p[0].Terminals[0].Status != session.Running {
		t.Fatalf("%+v", p)
	}
	if err := h.manager.Remove(shell.ID); err != nil {
		t.Fatal(err)
	}

	h.want(`^Project removed`, "delete_project", args{"name": "shop"})
	h.want(`^No projects`, "list_projects", nil)
	h.deny("delete_project", args{"name": "shop"})
	if _, err := os.Stat(shop); err != nil {
		t.Fatal("the project folder was deleted too")
	}
}

func TestRename(t *testing.T) {
	t.Parallel()
	store := filepath.Join(t.TempDir(), "projects.json")
	h := openHarness(t, store)
	cwd := folder(t, "shop")
	h.want(`status: idle`, "start", args{"name": "a", "cwd": cwd})
	h.want(`status: idle`, "start", args{"name": "b", "cwd": cwd})
	p := h.manager.Projects()[0]
	if _, err := h.manager.Start(session.StartOptions{ProjectID: p.ID, Kind: session.Shell}); err != nil {
		t.Fatal(err)
	}
	// "api" is left over from a closed terminal.
	layout := []session.Row{
		{Height: 70, Tiles: []session.Tile{{Name: "b", Width: 30}, {Name: "a", Width: 70}}},
		{Height: 30, Tiles: []session.Tile{{Name: "api", Width: 50}, {Name: "shell", Width: 50}}},
	}
	if err := h.manager.SetLayout(p.ID, layout); err != nil {
		t.Fatal(err)
	}

	h.send(`status: working`, "shop/a", "hello")
	h.want(`^session: shop/api\nstatus: \w+$`, "rename", args{"name": "shop/a", "new_name": "api"})
	h.want(`^session: shop/api\n.*status: idle.*echo: hello`, "wait", args{"name": "shop/api", "timeout_seconds": 10})
	h.deny("screen", args{"name": "shop/a"})
	h.want(`^session: shop/api\n`, "rename", args{"name": "shop/api", "new_name": "api"})
	want := []session.Row{
		{Height: 70, Tiles: []session.Tile{{Name: "b", Width: 30}, {Name: "api", Width: 70}}},
		{Height: 30, Tiles: []session.Tile{{Name: "shell", Width: 50}}},
	}
	if got := h.manager.Projects()[0].Layout; !reflect.DeepEqual(got, want) {
		t.Errorf("%+v", got)
	}
	if layout[0].Tiles[1].Name != "a" {
		t.Error("the old layout was changed in place")
	}

	h.deny("rename", args{"name": "shop/api"})
	h.deny("rename", args{"name": "shop/api", "new_name": "b"})
	h.deny("rename", args{"name": "shop/api", "new_name": "shell"})
	h.deny("rename", args{"name": "shop/api", "new_name": "other/api"})
	h.deny("rename", args{"name": "shop/missing", "new_name": "c"})
	h.deny("rename", args{"name": "shop/shell", "new_name": "c"})
	h.manager.Shutdown()

	h = openHarness(t, store)
	h.want(`^session: shop/web\nstatus: saved$`, "rename", args{"name": "shop/api", "new_name": "web"})
	h.want(`^session: shop/web\n.*source=resume`, "resume", args{"name": "shop/web"})
	h.want(`Session closed`, "stop", args{"name": "shop/web"})
}

func TestToolsNeedTheApp(t *testing.T) {
	t.Parallel()
	c := control.NewClient(filepath.Join(t.TempDir(), "s"))
	h := &harness{t: t, client: c, mcp: connect(t, c, false)}
	for tool, a := range map[string]args{
		"list_projects": {}, "update_project": {"name": "shop", "new_name": "store"}, "delete_project": {"name": "shop"},
		"rename": {"name": "shop/a", "new_name": "b"},
	} {
		if text, isErr := h.call(tool, a); !isErr || !strings.Contains(text, "not running") {
			t.Errorf("%s: %s", tool, text)
		}
	}
}

// After an update, the MCP server can be newer than the app that is still running.
func TestToolsInOlderApp(t *testing.T) {
	t.Parallel()
	dir, err := os.MkdirTemp("", "aci")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	l, err := net.Listen("unix", filepath.Join(dir, "s"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go http.Serve(l, http.NewServeMux())
	c := control.NewClient(l.Addr().String())
	_, create := c.CreateProject(t.Context(), "", dir)
	_, list := c.Projects(t.Context())
	_, update := c.UpdateProject(t.Context(), "shop", "store", "")
	_, rename := c.Rename(t.Context(), "shop/a", "b")
	for _, err := range []error{create, list, update, rename, c.DeleteProject(t.Context(), "shop")} {
		if err == nil || !strings.Contains(err.Error(), "older version") {
			t.Error(err)
		}
	}
}

func TestShellIsOnlyForTheUser(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	p, err := h.manager.CreateProject("shop", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	i, err := h.manager.Start(session.StartOptions{ProjectID: p.ID, Kind: session.Shell})
	if err != nil || i.Name != "shell" || i.Status != session.Running {
		t.Fatal(i, err)
	}
	h.want(`No sessions`, "list", nil)
	for tool, a := range map[string]args{
		"input_prompt": {"text": "ls"}, "send": {}, "key": {"keys": []string{"Enter"}}, "screen": {}, "wait": {}, "stop": {}, "resume": {},
	} {
		a["name"] = "shop/shell"
		h.deny(tool, a)
	}

	// The foreground program stops too when the terminal is closed.
	pidFile := filepath.Join(p.Path, "pid")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := h.manager.Input(i.ID, shellInput(exe), ""); err != nil {
		t.Fatal(err)
	}
	var pid int
	h.eventually("program running", func() bool {
		b, _ := os.ReadFile(pidFile)
		pid, _ = strconv.Atoi(string(b))
		return pid != 0
	})
	if h.client.InChild(t.Context(), []int{pid}) || h.manager.HasAgent([]int{pid}) {
		t.Error("a shell is not a session")
	}
	if env, _ := os.ReadFile(filepath.Join(p.Path, "env")); strings.TrimSpace(string(env)) != "marker=[]" {
		t.Fatalf("shell env: %s", env)
	}
	if err := h.manager.Remove(i.ID); err != nil {
		t.Fatal(err)
	}
	h.eventually("program stopped", func() bool { return !running(pid) })
}

func TestModels(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	for kind, want := range map[session.Kind]session.Model{
		session.Claude: {ID: "opus", Label: "Opus", Description: "Big"},
		session.Codex:  {ID: "gpt-x", Label: "GPT-X", Description: "New"},
	} {
		if got, err := h.manager.Models(t.Context(), kind); err != nil || !slices.Equal(got, []session.Model{want}) {
			t.Errorf("%s: %+v %v", kind, got, err)
		}
	}
	if _, err := h.manager.Models(t.Context(), session.Shell); err == nil {
		t.Error("a shell has no models")
	}

	// A CLI that is too old says why on stderr. One that is missing must not hang either.
	old := program(t, t.TempDir(), "old-cli")
	h.manager.Configure(session.Options{Claude: old, Codex: old + "x"})
	if _, err := h.manager.Models(t.Context(), session.Claude); err == nil || !strings.Contains(err.Error(), "unknown option") {
		t.Error(err)
	}
	if _, err := h.manager.Models(t.Context(), session.Codex); err == nil {
		t.Error("a missing program gave models")
	}
}

// Options can change while terminals are running, ended, or not reopened yet.
func TestConfigure(t *testing.T) {
	t.Parallel()
	store := filepath.Join(t.TempDir(), "projects.json")
	first := openHarness(t, store)
	p, err := first.manager.CreateProject("shop", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := first.manager.Start(session.StartOptions{ProjectID: p.ID, Kind: session.Shell, Name: "saved"}); err != nil {
		t.Fatal(err)
	}
	first.manager.Shutdown()

	h := openHarness(t, store)
	start := func(name string) session.Info {
		i, err := h.manager.Start(session.StartOptions{ProjectID: h.manager.Projects()[0].ID, Kind: session.Shell, Name: name})
		if err != nil {
			t.Fatal(err)
		}
		return i
	}
	status := func(name string) session.Status {
		for _, i := range h.manager.Projects()[0].Terminals {
			if i.Name == name {
				return i.Status
			}
		}
		return ""
	}
	ended := start("ended")
	if err := h.manager.Input(ended.ID, printAndExit, ""); err != nil {
		t.Fatal(err)
	}
	h.eventually("shell ended", func() bool { return status("ended") == session.Ended })
	start("running")
	if got := status("saved"); got != session.Saved {
		t.Fatal(got)
	}

	shell := program(t, p.Path, "my-shell")
	done := make(chan struct{})
	go func() {
		for i := range 4 {
			h.manager.Configure(session.Options{Shell: shell, Scrollback: 1000 + i, Light: i%2 == 0})
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Configure hangs")
	}
	if got := status("running"); got != session.Running {
		t.Fatal(got)
	}
	start("next")
	h.eventually("the new shell is used", func() bool {
		_, err := os.Stat(filepath.Join(p.Path, "used"))
		return err == nil
	})
}

func TestTerminalsSurviveRestart(t *testing.T) {
	t.Parallel()
	store := filepath.Join(t.TempDir(), "conf", "projects.json")
	h := openHarness(t, store)
	cwd := folder(t, "shop")
	h.want(`source=startup model=true`, "start", args{"name": "old", "cwd": cwd, "model": "sonnet", "permission_mode": "plan"})
	h.send(`status`, "shop/old", "hello")
	h.want(`echo: hello`, "wait", args{"name": "shop/old", "timeout_seconds": 10})
	h.want(`status: idle`, "start", args{"name": "empty", "cwd": cwd})
	p := h.manager.Projects()[0]
	if _, err := h.manager.Start(session.StartOptions{ProjectID: p.ID, Kind: session.Shell}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.manager.CreateProject("no-terminals", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	layout := []session.Row{{Height: 70, Tiles: []session.Tile{{Name: "empty", Width: 30}, {Name: "old", Width: 70}}}}
	if err := h.manager.SetLayout(p.ID, layout); err != nil {
		t.Fatal(err)
	}
	h.manager.Shutdown()
	if h.manager.Busy() {
		t.Fatal("a process is still running after Shutdown")
	}
	if _, err := h.manager.Start(session.StartOptions{ProjectID: p.ID}); err == nil {
		t.Fatal("a new terminal was accepted after Shutdown")
	}

	h = openHarness(t, store)
	all := h.manager.Projects()
	if len(all) != 2 || len(all[0].Terminals) != 3 || all[1].Name != "no-terminals" || h.manager.Busy() {
		t.Fatalf("%+v", all)
	}
	if !reflect.DeepEqual(all[0].Layout, layout) {
		t.Errorf("layout changed: %+v", all[0].Layout)
	}
	for _, i := range all[0].Terminals {
		if i.Status != session.Saved || i.Resumable != (i.Name == "old") {
			t.Errorf("%+v", i)
		}
		if _, err := h.manager.Watch(i.ID, session.WatchOptions{}); err == nil {
			t.Error("a saved terminal can be watched")
		}
	}
	h.deny("input_prompt", args{"name": "shop/old", "text": "hello"})
	h.want(`status: idle.*source=resume model=false`, "resume", args{"name": "shop/old"})
	h.deny("resume", args{"name": "shop/old"})
	h.want(`status: idle.*source=startup`, "resume", args{"name": "shop/empty"})
	if i, err := h.manager.Open(all[0].Terminals[2].ID); err != nil || i.Status != session.Running {
		t.Fatal(i, err)
	}
}

// Claude deletes old conversations. The terminal must still be usable afterwards.
func TestLostConversationStartsOver(t *testing.T) {
	t.Parallel()
	store := filepath.Join(t.TempDir(), "projects.json")
	body := fmt.Sprintf(`{"projects":[{"name":"shop","path":%q,"terminals":[{"kind":"claude","name":"a","cwd":%[1]q,"permissionMode":"manual","conversation":"gone"}]}]}`, t.TempDir())
	if err := os.WriteFile(store, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	h := openHarness(t, store)
	h.want(`status: ended.*No conversation found`, "resume", args{"name": "shop/a"})
	h.want(`status: idle.*source=startup`, "resume", args{"name": "shop/a"})
}

func TestBrokenStoreIsKept(t *testing.T) {
	t.Parallel()
	store := filepath.Join(t.TempDir(), "projects.json")
	if err := os.WriteFile(store, []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := openHarness(t, store)
	if _, err := h.manager.CreateProject("a", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(store + ".corrupt"); string(b) != "{corrupt" {
		t.Fatal(string(b), err)
	}
}

func TestChildSessionHasNoTools(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	r, err := connect(t, h.client, true).ListTools(t.Context(), nil)
	if err == nil && len(r.Tools) > 0 {
		t.Fatalf("the child session got %d tools", len(r.Tools))
	}
}

func TestSingleInstance(t *testing.T) {
	t.Parallel()
	dir, err := os.MkdirTemp("", "aci") // short, as in openHarness
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "s")
	l, ok, err := control.Listen(path)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	defer l.Close()
	if _, ok, err := control.Listen(path); ok || err != nil {
		t.Fatalf("second instance: ok=%v err=%v", ok, err)
	}
}
