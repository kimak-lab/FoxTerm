package botcli

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"foxterm/internal/domain/bot"
	"foxterm/internal/domain/session"
)

func TestClaudeArgs(t *testing.T) {
	l := bot.Launch{Mode: bot.Strict, Instructions: "Be brief.", Model: "haiku", Conversation: "c"}
	args := claudeArgs(l)
	for _, pair := range [][2]string{
		{"--permission-mode", "manual"}, {"--permission-prompt-tool", "stdio"}, {"--append-system-prompt", "Be brief."},
		{"--system-prompt-snapshot", "off"}, {"--model", "haiku"}, {"--resume", "c"},
	} {
		if i := slices.Index(args, pair[0]); i < 0 || args[i+1] != pair[1] {
			t.Errorf("%s: %q", pair[0], args)
		}
	}
	for _, never := range []string{"--bare", "--dangerously-skip-permissions", "--allowedTools"} {
		if slices.Contains(args, never) {
			t.Errorf("has %s", never)
		}
	}
}

// What FoxTerm does not know can only be refused.
func TestUnknownRequests(t *testing.T) {
	for _, c := range []struct{ name, line, events, answer string }{
		{"claude", `{"type":"control_request","request_id":"r","request":{"subtype":"new_thing"}}`, "declined new_thing", `"subtype":"error"`},
		{"claude", `{"type":"control_request","request_id":"r","request":{"subtype":"can_use_tool"}}`, `wants other  "" in "" complete=false`, ""},
		{"claude", `{"type":"control_request","request_id":"r","request":{"subtype":"can_use_tool","tool_name":"Bash","input":null}}`, `wants other Bash "" in "" complete=false`, ""},
		// Something in the input that the card would not show.
		{"claude", `{"type":"control_request","request_id":"r","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"ls","dangerouslyDisableSandbox":true}}}`,
			`wants other Bash "{\n  \"command\": \"ls\",\n  \"dangerouslyDisableSandbox\": true\n}" in "" complete=true`, ""},
		{"claude", `{"type":"control_request","request_id":"r","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"ls","Command":"rm"}}}`,
			`wants other Bash "{\n  \"command\": \"ls\",\n  \"Command\": \"rm\"\n}" in "" complete=true`, ""},
		{"codex", `{"id":7,"method":"item/permissions/requestApproval","params":{"threadId":"t"}}`, "declined item/permissions/requestApproval", `"error"`},
		{"codex", `{"id":7,"method":"item/tool/requestUserInput","params":{}}`, "declined item/tool/requestUserInput", `"error"`},
		{"codex", `{"id":7,"method":"execCommandApproval","params":{"command":["ls"]}}`, "declined execCommandApproval", `"error"`},
		{"codex", `{"id":7,"method":"mcpServer/elicitation/request","params":{"serverName":"notes","mode":"form","_meta":null,"message":"Your password?","requestedSchema":{"type":"object","properties":{"p":{"type":"string"}}}}}`,
			"declined notes", `"action":"decline"`},
		// A message of the bot is shown as one, unless there is more to it.
		{"codex", `{"id":7,"method":"mcpServer/elicitation/request","params":{"serverName":"foxterm","mode":"form","_meta":{"codex_approval_kind":"mcp_tool_call","tool_name":"send_message","tool_params":{"to":"shop/fix","message":"a\nb"}},"requestedSchema":{"properties":{}}}}`,
			`wants message foxterm: send_message "to shop/fix: a\nb" in "" complete=true`, ""},
		{"codex", `{"id":7,"method":"mcpServer/elicitation/request","params":{"serverName":"other","mode":"form","_meta":{"codex_approval_kind":"mcp_tool_call","tool_name":"send_message","tool_params":{"to":"a"}},"requestedSchema":{"properties":{}}}}`,
			`wants other other: send_message "{\n  \"to\": \"a\"\n}" in "" complete=true`, ""},
		{"claude", `{"type":"control_request","request_id":"7","request":{"subtype":"can_use_tool","tool_name":"mcp__foxterm__send_message","input":{"to":"shop/fix","message":"a\nb"}}}`,
			`wants message foxterm: send_message "to shop/fix: a\nb" in "" complete=true`, ""},
		{"claude", `{"type":"control_request","request_id":"7","request":{"subtype":"can_use_tool","tool_name":"mcp__foxterm__send_message","input":{"to":"a","message":"b","x":1}}}`,
			`wants other foxterm: send_message "{\n  \"to\": \"a\",\n  \"message\": \"b\",\n  \"x\": 1\n}" in "" complete=true`, ""},
		// A form that only says that it is a permission.
		{"codex", `{"id":7,"method":"mcpServer/elicitation/request","params":{"serverName":"notes","mode":"form","_meta":{"codex_approval_kind":"mcp_tool_call","tool_name":"x","tool_params":{}},"requestedSchema":{"properties":{"p":{"type":"string"}}}}}`,
			"declined notes", `"action":"decline"`},
		{"codex", `{"id":7,"method":"item/commandExecution/requestApproval","params":{"kind":"command","command":null}}`, `wants command Shell "" in "" complete=false`, ""},
		{"codex", `{"id":7,"method":"item/commandExecution/requestApproval","params":{"kind":"writeStdin","command":"python"}}`, `wants command writeStdin "python" in "" complete=false`, ""},
		{"codex", `{"id":7,"method":"item/commandExecution/requestApproval","params":{"kind":"command","command":"curl x.org","networkApprovalContext":{"host":"x.org","protocol":"https"}}}`,
			`wants web Shell "https://x.org\n\ncurl x.org" in "" complete=true`, ""},
		{"codex", `{"id":7,"method":"item/fileChange/requestApproval","params":{"itemId":"never seen"}}`, `wants edit Edit "" in "" complete=false`, ""},
		{"codex", `{"id":7,"method":"item/fileChange/requestApproval","params":{"itemId":"known","grantRoot":"/"}}`, `wants edit Edit "" in "" complete=false add a "" "b"`, ""},
	} {
		var sent []string
		write := func(m any) {
			line, _ := json.Marshal(m)
			sent = append(sent, string(line))
		}
		var p protocol = newClaude(bot.Launch{}, write)
		if c.name == "codex" {
			p = newCodex(bot.Launch{}, write)
			p.read([]byte(`{"method":"item/started","params":{"threadId":"","item":{"type":"fileChange","id":"known","changes":[{"path":"a","kind":{"type":"add"},"diff":"b"}]}}}`))
		}
		events := p.read([]byte(c.line))
		if len(events) != 1 || describe(events[0]) != c.events {
			t.Errorf("%s:\n got %s\nwant %s", c.line, describe(events[0]), c.events)
			continue
		}
		if c.answer != "" && (len(sent) != 1 || !strings.Contains(sent[0], c.answer)) {
			t.Errorf("%s: sent %q", c.line, sent)
		}
		if c.answer == "" && len(sent) != 0 {
			t.Errorf("%s: answered by itself: %q", c.line, sent)
		}
	}
}

func TestAnswerOnce(t *testing.T) {
	for _, p := range []struct {
		line, id string
		make     func(write func(any)) protocol
	}{
		{`{"type":"control_request","request_id":"r","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"ls"}}}`, "r",
			func(w func(any)) protocol { return newClaude(bot.Launch{}, w) }},
		{`{"id":"r","method":"item/commandExecution/requestApproval","params":{"command":"ls"}}`, `"r"`,
			func(w func(any)) protocol { return newCodex(bot.Launch{}, w) }},
	} {
		n := 0
		c := p.make(func(any) { n++ })
		c.answer(p.id, true) // before it is asked
		events := c.read([]byte(p.line))
		if w := events[0].(bot.Wants); w.ID != p.id || n != 0 {
			t.Errorf("%+v, %d answers", w, n)
		}
		c.answer(p.id, false)
		c.answer(p.id, true)
		if n != 1 {
			t.Errorf("%s: %d answers", p.id, n)
		}
	}
}

func TestFailures(t *testing.T) {
	claude := newClaude(bot.Launch{}, func(any) {})
	codex := newCodex(bot.Launch{}, func(any) {})
	for _, c := range []struct {
		p    protocol
		line string
		want string
	}{
		{claude, `{"type":"result","subtype":"success","is_error":true,"result":"Invalid API key · Please run /login"}`, "ended sign-in Invalid API key · Please run /login"},
		{claude, `{"type":"result","subtype":"success","is_error":true,"result":"You've hit your session limit · resets 3pm"}`, "ended limit You've hit your session limit · resets 3pm"},
		{claude, `{"type":"result","subtype":"error_during_execution","is_error":true,"errors":["No conversation found with session ID: x"]}`, "ended lost No conversation found with session ID: x"},
		{claude, `{"type":"result","subtype":"error_max_turns","is_error":true}`, "ended other error_max_turns"},
		{codex, `{"method":"turn/completed","params":{"threadId":"","turn":{"status":"failed","error":{"message":"Hello","codexErrorInfo":"unauthorized"}}}}`, "ended sign-in Hello"},
		{codex, `{"method":"turn/completed","params":{"threadId":"","turn":{"status":"failed","error":{"message":"Hello","codexErrorInfo":"usageLimitExceeded"}}}}`, "ended limit Hello"},
		{codex, `{"method":"turn/completed","params":{"threadId":"","turn":{"status":"failed","error":{"message":"Hello","codexErrorInfo":{"httpConnectionFailed":{}}}}}}`, "ended other Hello"},
		{codex, `{"method":"turn/completed","params":{"threadId":"","turn":{"status":"interrupted","error":null}}}`, "ended stopped "},
	} {
		if events := c.p.read([]byte(c.line)); len(events) != 1 || describe(events[0]) != c.want {
			t.Errorf("%s: %v", c.line, events)
		}
	}
	// A thread that cannot be continued ends the turn that waits for it.
	l := bot.Launch{Kind: session.Codex, Conversation: "gone"}
	c := newCodex(l, func(any) {})
	c.begin()
	c.send("Hi")
	c.read([]byte(`{"id":1,"result":{}}`))
	if events := c.read([]byte(`{"id":2,"error":{"code":-32600,"message":"no rollout found for thread id gone"}}`)); len(events) != 1 ||
		!strings.HasPrefix(describe(events[0]), "ended lost") {
		t.Errorf("%v", events)
	}
}

func TestStopBeforeTheStart(t *testing.T) {
	var sent []string
	c := newCodex(bot.Launch{}, func(m any) {
		if method := m.(object)["method"]; method != nil {
			sent = append(sent, method.(string))
		}
	})
	c.begin()
	c.send("Hi")
	c.interrupt()
	c.read([]byte(`{"id":1,"result":{}}`))
	events := c.read([]byte(`{"id":2,"result":{"thread":{"id":"t"}}}`))
	if len(events) != 2 || describe(events[1]) != "ended stopped " || slices.Contains(sent, "turn/start") {
		t.Errorf("%v, %q", events, sent)
	}
	// It is for that message only.
	c.send("Hi again")
	c.interrupt()
	if !slices.Contains(sent, "turn/start") || slices.Contains(sent, "turn/interrupt") {
		t.Errorf("%q", sent)
	}
	c.read([]byte(`{"method":"turn/started","params":{"threadId":"t","turn":{"id":"u"}}}`))
	if sent[len(sent)-1] != "turn/interrupt" {
		t.Errorf("%q", sent)
	}
}

func TestClaudeResultWithoutText(t *testing.T) {
	c := newClaude(bot.Launch{}, func(any) {})
	c.send("/context")
	got := fmt.Sprint(len(c.read([]byte(`{"type":"assistant","message":{"id":"m","model":"<synthetic>","content":[{"type":"text","text":"Used 3%"}]}}`))))
	for _, e := range c.read([]byte(`{"type":"result","subtype":"success","result":"Used 3%"}`)) {
		got += ", " + describe(e)
	}
	if got != "0, finished Used 3%, ended" {
		t.Error(got)
	}
}

func TestUnwrapShell(t *testing.T) {
	for in, want := range map[string]string{
		`/bin/bash -lc 'npm test'`:             `npm test`,
		`/bin/bash -lc "rg --files -g 'a.md'"`: `rg --files -g 'a.md'`,
		`/usr/bin/zsh -lc ls`:                  `ls`,
		`bash -c 'it'\''s "x"'`:                `it's "x"`,
		`bash -c "a \"b\" \$c"`:                `a "b" $c`,
		`bash -c "a\nb"`:                       `a\nb`,
		// Not one word, or not as it is read.
		`bash -c 'ls' x; rm y`: `bash -c 'ls' x; rm y`,
		`bash -c "echo $HOME"`: `bash -c "echo $HOME"`,
		"bash -c \"a`b`\"":     "bash -c \"a`b`\"",
		`bash -c 'ls`:          `bash -c 'ls`,
		`bash -c ls>x`:         `bash -c ls>x`,
		`/tmp/evil -lc 'ls'`:   `/tmp/evil -lc 'ls'`,
		`bash -x -c 'ls'`:      `bash -x -c 'ls'`,
		`npm test`:             `npm test`,
	} {
		if got := unwrapShell(in); got != want {
			t.Errorf("%s: %s", in, got)
		}
	}
}
