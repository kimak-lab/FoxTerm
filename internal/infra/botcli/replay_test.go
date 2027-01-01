package botcli

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"foxterm/internal/domain/bot"
	"foxterm/internal/domain/session"
)

// describe writes an event in one line. Parts of a text are left out if short.
func describe(e bot.Event) string {
	switch e := e.(type) {
	case bot.Started:
		return "started"
	case bot.Finished:
		return "finished " + e.Text
	case bot.Tooled:
		line := fmt.Sprintf("tool %s %s %s %q", e.Tool.Action, e.Tool.Name, e.Tool.State, e.Tool.Detail)
		for _, c := range e.Tool.Changes {
			line += fmt.Sprintf(" %s %s %q %q%q", c.Kind, c.Path, c.Before, c.After, c.Diff)
		}
		return line
	case bot.Wants:
		text := e.Request.Text
		if e.Request.To != "" {
			text = "to " + e.Request.To + ": " + text
		}
		line := fmt.Sprintf("wants %s %s %q in %q complete=%t", e.Request.Action, e.Request.Name, text, e.Request.Folder, e.Request.Complete)
		for _, c := range e.Request.Changes {
			line += fmt.Sprintf(" %s %s %q %q", c.Kind, c.Path, c.Before, c.After)
		}
		return line
	case bot.Declined:
		return "declined " + e.What
	case bot.Ended:
		if e.Why != nil {
			return "ended " + string(e.Why.Reason) + " " + e.Why.Text
		}
		return "ended"
	}
	return fmt.Sprintf("%T", e)
}

// replay gives a protocol what the real program once said, in the same order, and does what was done then. Programs number
// their answers by the number of the question, so those are matched by what was asked.
func replay(t *testing.T, file string, make func(write func(any)) protocol) (events []bot.Event, sent []object) {
	t.Helper()
	body, err := os.ReadFile("testdata/" + file)
	if err != nil {
		t.Fatal(err)
	}
	var p protocol
	p = make(func(m any) {
		line, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		var o object
		if err := json.Unmarshal(line, &o); err != nil {
			t.Fatal(err)
		}
		sent = append(sent, o)
	})
	p.begin()
	ids := map[string]any{} // of the recorded call to the one here
	for line := range strings.Lines(string(body)) {
		var o object
		if err := json.Unmarshal([]byte(line[2:]), &o); err != nil {
			t.Fatal(err)
		}
		if line[0] == '<' {
			if id := o["id"]; id != nil && o["method"] == nil {
				ours, ok := ids[fmt.Sprint(id)]
				if !ok {
					continue
				}
				o["id"] = ours
			}
			back, _ := json.Marshal(o)
			events = append(events, p.read(back)...)
			continue
		}
		answered := ""
		for _, e := range slices.Backward(events) {
			if w, ok := e.(bot.Wants); ok {
				answered = w.ID
				break
			}
		}
		text, _ := json.Marshal(o)
		switch {
		case o["type"] == "user":
			p.send(o["message"].(object)["content"].(string))
		case o["method"] == "turn/start":
			p.send(o["params"].(object)["input"].([]any)[0].(object)["text"].(string))
		case o["method"] == "turn/interrupt" || strings.Contains(string(text), `"interrupt"`):
			p.interrupt()
		case o["type"] == "control_response" || o["method"] == nil && o["result"] != nil:
			p.answer(answered, strings.Contains(string(text), `"allow"`) || strings.Contains(string(text), `"accept"`))
		}
		if o["method"] != nil && o["id"] != nil {
			for _, s := range slices.Backward(sent) {
				if s["method"] == o["method"] {
					ids[fmt.Sprint(o["id"])] = s["id"]
					break
				}
			}
		}
	}
	return events, sent
}

// check compares everything but the parts of texts, which it puts together instead.
func check(t *testing.T, events []bot.Event, want []string) {
	t.Helper()
	var got []string
	texts := map[string]string{}
	for _, e := range events {
		if w, ok := e.(bot.Wrote); ok {
			if texts[w.ID] == "" {
				got = append(got, "writes")
			}
			texts[w.ID] += w.Text
			continue
		}
		if f, ok := e.(bot.Finished); ok && texts[f.ID] != "" && texts[f.ID] != f.Text {
			t.Errorf("the parts are %q, and all is %q", texts[f.ID], f.Text)
		}
		got = append(got, describe(e))
	}
	for i := range max(len(got), len(want)) {
		switch {
		case i >= len(got):
			t.Errorf("missing: %s", want[i])
		case i >= len(want):
			t.Errorf("unexpected: %s", got[i])
		case got[i] != want[i]:
			t.Errorf("%d: %s\nwant %s", i, got[i], want[i])
		}
	}
}

func TestClaudeReplay(t *testing.T) {
	events, sent := replay(t, "claude.jsonl", func(write func(any)) protocol { return newClaude(bot.Launch{Folder: "/work/claude"}, write) })
	check(t, events, []string{
		"started", "writes", "ended stopped ",
		"started",
		`tool edit Write running "/work/claude/a.txt" write /work/claude/a.txt "" "hello"""`,
		`wants edit Write "" in "" complete=true write /work/claude/a.txt "" "hello"`,
		`tool edit Write done "/work/claude/a.txt" write /work/claude/a.txt "" "hello"""`,
		"writes", "ended",
		"started",
		`tool edit Edit running "/work/claude/a.txt" update /work/claude/a.txt "hello" "world"""`,
		`wants edit Edit "" in "" complete=true update /work/claude/a.txt "hello" "world"`,
		`tool edit Edit done "/work/claude/a.txt" update /work/claude/a.txt "hello" "world"""`,
		"writes", "ended",
		"started",
		`tool command Bash running "ls /nope; echo done > b.txt"`,
		// A hook of the user has changed the command. What is asked about is what runs.
		`wants command Bash "rtk ls /nope; echo done > b.txt" in "/work/claude" complete=true`,
		`tool command Bash failed "ls /nope; echo done > b.txt"`,
		"writes", "ended",
		"started",
		`tool other ToolSearch running "{\"query\":\"select:mcp__foxterm__wiki_search\"}"`,
		`tool other ToolSearch done "{\"query\":\"select:mcp__foxterm__wiki_search\"}"`,
		`tool other foxterm: wiki_search running ""`,
		`wants other foxterm: wiki_search "{}" in "" complete=true`,
		`tool other foxterm: wiki_search failed ""`,
		"writes", "ended",
	})
	var answers []string
	for _, s := range sent {
		if s["type"] == "control_response" {
			r := s["response"].(object)["response"].(object)
			input, _ := json.Marshal(r["updatedInput"])
			answers = append(answers, fmt.Sprintf("%s %s", r["behavior"], input))
		}
	}
	want := []string{
		`allow {"content":"hello","file_path":"/work/claude/a.txt"}`,
		`allow {"file_path":"/work/claude/a.txt","new_string":"world","old_string":"hello","replace_all":false}`,
		"deny null", "deny null",
	}
	if !slices.Equal(answers, want) {
		t.Errorf("answers: %q", answers)
	}
}

func TestCodexReplay(t *testing.T) {
	codex := func(change func(*bot.Launch)) func(write func(any)) protocol {
		l := bot.Launch{Kind: session.Codex, Folder: "/work/codex", Instructions: "Be brief.", Mode: bot.Strict}
		change(&l)
		return func(write func(any)) protocol { return newCodex(l, write) }
	}
	params := func(sent []object, method string) object {
		for _, s := range sent {
			if s["method"] == method {
				return s["params"].(object)
			}
		}
		return nil
	}

	events, sent := replay(t, "codex.jsonl", codex(func(*bot.Launch) {}))
	check(t, events, []string{
		"started", "writes", "ended stopped ",
		`tool edit Edit running "/work/codex/a.txt" add /work/codex/a.txt "" "hello\n"""`,
		`wants edit Edit "" in "" complete=true add /work/codex/a.txt "" "hello\n"`,
		"bot.Withdrawn",
		`tool edit Edit done "/work/codex/a.txt" add /work/codex/a.txt "" "hello\n"""`,
		"writes", "finished Created [a.txt](/work/codex/a.txt) with `hello`.", "ended",
		`tool command Shell running "touch /work/outside.txt"`,
		`wants command Shell "touch /work/outside.txt" in "/work/codex" complete=true`,
		"bot.Withdrawn",
		`tool command Shell denied "touch /work/outside.txt"`,
		"writes", "finished I couldn’t run it; the permission request was rejected.", "ended",
		`tool other foxterm: wiki_search running ""`,
		`tool other foxterm: wiki_search done ""`,
		"writes", "finished Called `wiki_search` with no arguments.", "ended",
	})
	start := params(sent, "thread/start")
	if start["sandbox"] != "read-only" || start["approvalPolicy"] != "on-request" || start["approvalsReviewer"] != "user" ||
		start["developerInstructions"] != "Be brief." || start["model"] != nil {
		t.Errorf("%v", start)
	}

	events, sent = replay(t, "codex-tool.jsonl", codex(func(l *bot.Launch) { l.Mode, l.Model = bot.Edits, "gpt-x" }))
	check(t, events, []string{
		"started",
		`tool other probe: save_note running "{\"text\":\"abc\"}"`,
		`wants other probe: save_note "{\n  \"text\": \"abc\"\n}" in "" complete=true`,
		"bot.Withdrawn",
		`tool other probe: save_note failed "{\"text\":\"abc\"}"`,
		"writes", "finished The `save_note` call was rejected by the MCP tool, so the note wasn’t saved.", "ended",
	})
	if start := params(sent, "thread/start"); start["sandbox"] != "workspace-write" || start["approvalsReviewer"] != "user" || start["model"] != "gpt-x" {
		t.Errorf("%v", start)
	}

	events, sent = replay(t, "codex-role.jsonl", codex(func(l *bot.Launch) { l.Conversation, l.Told = "id-1", "Be long." }))
	check(t, events, []string{"started", "writes", "finished DURIAN", "ended"})
	if text := fmt.Sprint(params(sent, "thread/inject_items")); !strings.Contains(text, "Be brief.") {
		t.Errorf("the new instructions are missing: %s", text)
	}
	// Nothing to tell if they are the same.
	_, sent = replay(t, "codex-role.jsonl", codex(func(l *bot.Launch) { l.Conversation, l.Told = "id-1", "Be brief." }))
	if params(sent, "thread/inject_items") != nil || params(sent, "turn/start") == nil {
		t.Errorf("%v", sent)
	}
}
