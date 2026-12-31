// Package fakecli stands in for Claude Code and Codex in tests, so that no quota is used, and for a
// shell where the speed of a real one must not matter. It is not part of the app.
package fakecli

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"

	"foxterm/internal/adapter/control"
	"foxterm/internal/domain/session"
	"foxterm/internal/infra/procenv"
)

// FastExit is a variable for the environment that keeps the race detector from delaying the exit of
// every hook and fake CLI by a second. It does not affect the test process.
const FastExit = "GORACE=atexit_sleep_ms=0"

// Run acts as the hook, or as one of the CLIs, if this process was started as one. A test binary
// calls it in TestMain, and gives its own path as the path of the CLIs. It returns false if this
// process has to run the tests.
func Run() bool {
	switch {
	case len(os.Args) > 1 && os.Args[1] == "hook":
		target := []string{os.Getenv(procenv.HookSocketEnv), os.Getenv(procenv.HookIDEnv)}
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
	case slices.Contains(os.Environ(), Shell) && (len(os.Args) == 1 || os.Args[1] == "-l"): // see session.shellArgs
		fakeShell()
	default:
		return false
	}
	return true
}

// Pastes is the end of the name of a folder where the fake CLIs tell pasted text apart, like the real
// ones.
const Pastes = "pastes"

// prompts reads what is submitted: a line, or several if they are pasted.
type prompts struct {
	*bufio.Scanner
	text string
}

func newPrompts() *prompts {
	in := bufio.NewScanner(os.Stdin)
	if cwd, _ := os.Getwd(); strings.HasSuffix(cwd, Pastes) {
		readPastes(in)
		fmt.Print("\x1b[?2004h")
	}
	return &prompts{Scanner: in}
}

func (p *prompts) Scan() bool {
	const start, end = "\x1b[200~", "\x1b[201~"
	if !p.Scanner.Scan() {
		return false
	}
	p.text = p.Scanner.Text()
	for strings.LastIndex(p.text, start) > strings.LastIndex(p.text, end) && p.Scanner.Scan() {
		p.text += "\n" + p.Scanner.Text()
	}
	p.text = strings.NewReplacer(start, "", end, "").Replace(p.text)
	return true
}

func (p *prompts) Text() string { return p.text }

// flagValue returns the argument after flag, or "" without the flag.
func flagValue(flag string) string {
	if i := slices.Index(os.Args, flag); i >= 0 {
		return os.Args[i+1]
	}
	return ""
}

// MCPQuestion is a prompt that the fake CLIs answer with what they were given about MCP servers, as
// JSON. It is empty without any.
const MCPQuestion = "which mcp servers?"

// MCPServers is that answer.
type MCPServers struct {
	// Claude Code reads Servers from the file of --mcp-config, and Allow from the permissions of
	// --settings. Strict is whether it was told to leave out the servers of the user.
	Servers map[string]struct {
		Command string
		Args    []string
		Env     map[string]string
	} `json:"mcpServers,omitempty"`
	Allow  []string `json:"allow,omitempty"`
	Strict bool     `json:"strict,omitempty"`
	// Codex gets them as options.
	Options []string `json:"options,omitempty"`
}

func answer(s MCPServers) string {
	body, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	return string(body)
}

func claudeServers() string {
	var out MCPServers
	if file := flagValue("--mcp-config"); file != "" {
		body, err := os.ReadFile(file)
		if err != nil {
			panic(err)
		}
		if err := json.Unmarshal(body, &out); err != nil {
			panic(err)
		}
	}
	var settings struct {
		Permissions struct{ Allow []string }
	}
	if err := json.Unmarshal([]byte(flagValue("--settings")), &settings); err != nil {
		panic(err)
	}
	out.Allow, out.Strict = settings.Permissions.Allow, slices.Contains(os.Args, "--strict-mcp-config")
	return answer(out)
}

func codexServers() string {
	var out MCPServers
	for i, a := range os.Args {
		if a == "-c" && i+1 < len(os.Args) && strings.HasPrefix(os.Args[i+1], "mcp_servers.") {
			out.Options = append(out.Options, os.Args[i+1])
		}
	}
	return answer(out)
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
	fmt.Printf("nested=%q child=%s ", os.Getenv("CLAUDECODE"), os.Getenv(procenv.ChildMarker))
	fmt.Printf("pid=%d ", os.Getpid())
	fmt.Printf("mode=%s using=%s\n", flagValue("--permission-mode"), flagValue("--model"))
	in := newPrompts() // before the session is ready
	if cwd, _ := os.Getwd(); strings.HasSuffix(cwd, "untrusted") {
		fmt.Println("Trust this repository?")
	} else {
		fire("SessionStart", map[string]any{"source": source})
	}
	waiting := false
	for in.Scan() {
		line := in.Text()
		if line == "/exit" { // a local command, so no prompt is taken
			fire("SessionEnd", nil)
			os.Exit(0)
		}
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
		case MCPQuestion:
			fire("Stop", map[string]any{"last_assistant_message": claudeServers()})
		case "fail":
			fire("StopFailure", map[string]any{"error": "rate_limit"})
		case "interrupt":
			fire("Interrupt", nil)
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
	fmt.Printf("CODEX source=%s model=%v child=%s\n", source, slices.Contains(os.Args, "-m"), os.Getenv(procenv.ChildMarker))
	fmt.Printf("using=%s sandbox=%s\n", flagValue("-m"), flagValue("-s"))
	fmt.Printf("pid=%d\n", os.Getpid())
	in := newPrompts()
	title("Ready")
	title("⠋ Starting")
	time.Sleep(700 * time.Millisecond)
	title("Ready")
	asking := false
	for in.Scan() {
		line := in.Text()
		switch line {
		case "/exit": // a local command, so no prompt is taken
			os.Exit(0)
		case "exit":
			os.Exit(3)
		}
		if asking {
			asking = false
			title("⠋ Working")
			fire("Stop", map[string]any{"last_assistant_message": "permission answered"})
			title("Ready")
			continue
		}
		fire("UserPromptSubmit", nil)
		title("⠋ Working")
		if line == MCPQuestion {
			fire("Stop", map[string]any{"last_assistant_message": codexServers()})
			title("Ready")
			continue
		}
		if line == "need permission" {
			asking = true
			fire("PermissionRequest", map[string]any{"tool_name": "Bash", "tool_input": map[string]any{"command": "rm x", "description": "why"}})
			title("[ ! ] Action Required")
			fmt.Println("Allow rm x?")
			continue
		}
		if line == "interrupt" { // Codex runs no Stop hook for such a turn
			fire("Interrupt", nil)
			title("Ready")
			continue
		}
		time.Sleep(300 * time.Millisecond)
		fire("Stop", map[string]any{"last_assistant_message": "echo: " + line})
		title("Ready")
	}
}
