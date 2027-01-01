package botcli

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"foxterm/internal/domain/bot"
)

// claudeArgs never have --bare, which does not use the login of the user.
func claudeArgs(l bot.Launch) []string {
	args := []string{
		"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--include-partial-messages",
		// It asks on its output, and waits for the answer on its input.
		"--permission-prompt-tool", "stdio", "--permission-mode", l.Mode,
		// Their dialogs are for a terminal. A bot asks in its answer.
		"--disallowedTools", "AskUserQuestion,EnterPlanMode,ExitPlanMode",
		// Without this, a conversation that is continued would keep the instructions that it has begun with.
		"--system-prompt-snapshot", "off", "--append-system-prompt", l.Instructions,
	}
	if l.Model != "" {
		args = append(args, "--model", l.Model)
	}
	if l.Conversation != "" {
		args = append(args, "--resume", l.Conversation)
	}
	return args
}

// claude is the protocol of the Agent SDK.
type claude struct {
	write  func(any)
	folder string
	// message is the one that is being written, and streamed are those whose text has come in parts.
	message  string
	streamed map[string]bool
	tools    map[string]bot.Tool
	// asked has what the tools of the open requests are given.
	asked map[string]json.RawMessage
	// said means that there was a text in this turn.
	said, stopping bool
	requests       int
}

func newClaude(l bot.Launch, write func(any)) *claude {
	return &claude{write: write, folder: l.Folder, streamed: map[string]bool{}, tools: map[string]bot.Tool{}, asked: map[string]json.RawMessage{}}
}

type object = map[string]any

func (c *claude) control(request object) {
	c.requests++
	c.write(object{"type": "control_request", "request_id": "foxterm-" + strconv.Itoa(c.requests), "request": request})
}

func (c *claude) begin() { c.control(object{"subtype": "initialize"}) }

func (c *claude) send(text string) {
	c.said, c.stopping = false, false
	c.write(object{"type": "user", "message": object{"role": "user", "content": text}})
}

func (c *claude) interrupt() {
	c.stopping = true
	c.control(object{"subtype": "interrupt"})
}

func (c *claude) answer(id string, allow bool) {
	input, ok := c.asked[id]
	if !ok {
		return
	}
	delete(c.asked, id)
	decision := object{"behavior": "deny", "message": "The user has denied this. Do not try it in another way. Ask them if you need it."}
	if allow {
		decision = object{"behavior": "allow", "updatedInput": input}
	}
	c.write(object{"type": "control_response", "response": object{"subtype": "success", "request_id": id, "response": decision}})
}

type claudeLine struct {
	Type      string
	Subtype   string
	SessionID string  `json:"session_id"`
	Parent    *string `json:"parent_tool_use_id"`
	RequestID string  `json:"request_id"`
	Event     struct {
		Type    string
		Index   int
		Message struct{ ID string }
		Delta   struct{ Type, Text string }
	}
	Message struct {
		ID, Model string
		Content   json.RawMessage
	}
	Request struct {
		Subtype string
		Tool    string `json:"tool_name"`
		ToolID  string `json:"tool_use_id"`
		Input   json.RawMessage
	}
	IsError bool `json:"is_error"`
	Result  string
	Errors  []string
}

func (c *claude) read(line []byte) []bot.Event {
	var m claudeLine
	if json.Unmarshal(line, &m) != nil {
		return nil
	}
	switch m.Type {
	case "system":
		if m.Subtype == "init" && m.SessionID != "" {
			return []bot.Event{bot.Started{Conversation: m.SessionID}}
		}
	case "stream_event":
		return c.stream(m)
	case "assistant", "user":
		// The work of a subagent shows as the tool that has started it.
		if m.Parent == nil {
			return c.content(m)
		}
	case "control_request":
		return c.requested(m)
	case "control_cancel_request":
		delete(c.asked, m.RequestID)
		return []bot.Event{bot.Withdrawn{ID: m.RequestID}}
	case "result":
		return c.ended(m)
	}
	return nil
}

func (c *claude) stream(m claudeLine) []bot.Event {
	switch e := m.Event; {
	case m.Parent != nil:
	case e.Type == "message_start":
		c.message = e.Message.ID
		c.streamed[c.message] = true
	case e.Type == "content_block_delta" && e.Delta.Type == "text_delta" && e.Delta.Text != "":
		c.said = true
		return []bot.Event{bot.Wrote{ID: c.message + ":" + strconv.Itoa(e.Index), Text: e.Delta.Text}}
	}
	return nil
}

func (c *claude) content(m claudeLine) (out []bot.Event) {
	var blocks []struct {
		Type, Text, ID, Name string
		Input                json.RawMessage
		ToolID               string `json:"tool_use_id"`
		Content              json.RawMessage
		IsError              bool `json:"is_error"`
	}
	if json.Unmarshal(m.Message.Content, &blocks) != nil {
		return nil // one of the user, as plain text
	}
	for _, b := range blocks {
		switch {
		// A synthetic one is also the result.
		case m.Type == "assistant" && b.Type == "text" && !c.streamed[m.Message.ID] && m.Message.Model != "<synthetic>" && b.Text != "":
			c.said = true
			out = append(out, bot.Finished{ID: m.Message.ID + ":" + strconv.Itoa(len(out)), Text: b.Text})
		case m.Type == "assistant" && b.Type == "tool_use":
			t := claudeTool(b.Name, b.Input)
			c.tools[b.ID] = t
			out = append(out, bot.Tooled{ID: b.ID, Tool: t})
		case m.Type == "user" && b.Type == "tool_result":
			t, ok := c.tools[b.ToolID]
			if !ok {
				continue
			}
			delete(c.tools, b.ToolID)
			t.State = bot.Done
			if b.IsError {
				t.State = bot.Failed
			}
			t.SetOutput(texts(b.Content))
			out = append(out, bot.Tooled{ID: b.ToolID, Tool: t})
		}
	}
	return out
}

func (c *claude) requested(m claudeLine) []bot.Event {
	if m.Request.Subtype != "can_use_tool" {
		c.write(object{"type": "control_response", "response": object{
			"subtype": "error", "request_id": m.RequestID, "error": "FoxTerm does not support this",
		}})
		return []bot.Event{bot.Declined{What: m.Request.Subtype}}
	}
	c.asked[m.RequestID] = m.Request.Input
	r := claudeRequest(m.Request.Tool, m.Request.Input)
	if r.Action == bot.Command {
		r.Folder = bot.Reveal(c.folder)
	}
	return []bot.Event{bot.Wants{ID: m.RequestID, Tool: m.Request.ToolID, Request: r}}
}

func (c *claude) ended(m claudeLine) (out []bot.Event) {
	stopped := c.stopping
	c.stopping = false
	clear(c.streamed)
	clear(c.tools)
	clear(c.asked)
	switch {
	case m.IsError && stopped:
		return []bot.Event{bot.Ended{Why: &bot.Failure{Reason: bot.ReasonStopped}}}
	case m.IsError:
		text := m.Result
		if text == "" {
			text = strings.Join(m.Errors, "\n")
		}
		if text == "" {
			text = m.Subtype
		}
		return []bot.Event{bot.Ended{Why: c.why(text)}}
	case !c.said && m.Result != "": // such as the answer of a slash command
		out = append(out, bot.Finished{ID: "result:" + strconv.Itoa(c.requests), Text: m.Result})
		c.requests++
	}
	return append(out, bot.Ended{})
}

var claudeLimit = regexp.MustCompile(`(?i)\b(usage|session|weekly|rate|opus|sonnet)\b.* limit|limit (reached|exceeded)|hit your .*limit`)

func (c *claude) why(text string) *bot.Failure {
	f := &bot.Failure{Reason: bot.ReasonOther, Text: bot.Reveal(text)}
	switch {
	case strings.Contains(text, "/login"):
		f.Reason = bot.ReasonSignIn
	case strings.Contains(text, "No conversation found"):
		f.Reason = bot.ReasonLost
	case claudeLimit.MatchString(text):
		f.Reason = bot.ReasonLimit
	}
	return f
}

// claudeInput is what the built-in tools are given.
type claudeInput struct {
	Command, Description string
	Path                 string `json:"file_path"`
	Notebook             string `json:"notebook_path"`
	Content              string
	Old                  string `json:"old_string"`
	New                  string `json:"new_string"`
	All                  bool   `json:"replace_all"`
	Pattern, URL, Query  string
	Prompt               string
	To, Message          string
}

// claudeTool describes a tool for the list. It only has to be good enough to follow along.
func claudeTool(name string, raw json.RawMessage) bot.Tool {
	var in claudeInput
	_ = json.Unmarshal(raw, &in)
	t := bot.Tool{Name: name, State: bot.Running}
	switch name {
	case "Bash", "PowerShell":
		t.Action, t.Detail = bot.Command, in.Command
	case "Read":
		t.Action, t.Detail = bot.Read, in.Path
	case "Glob", "Grep":
		t.Action, t.Detail = bot.Search, in.Pattern
	case "Write", "Edit":
		t.Action, t.Detail, t.Changes = bot.Edit, in.Path, bot.ShownChanges([]bot.Change{in.change(name)})
	case "NotebookEdit":
		t.Action, t.Detail = bot.Edit, in.Notebook
	case "WebFetch":
		t.Action, t.Detail = bot.Web, in.URL
	case "WebSearch":
		t.Action, t.Detail = bot.Web, in.Query
	case claudeSend:
		t.Action, t.Name, t.Detail, t.Message = bot.Write, claudeName(name), in.To, bot.Reveal(in.Message)
	default:
		t.Action, t.Name, t.Detail = bot.Other, claudeName(name), in.Description
		if t.Detail == "" {
			t.Detail = compact(raw)
		}
	}
	t.Name, t.Detail = bot.Reveal(t.Name), bot.Reveal(t.Detail)
	return t
}

func (in claudeInput) change(tool string) bot.Change {
	if tool == "Write" {
		return bot.Change{Path: in.Path, Kind: bot.WriteFile, After: in.Content}
	}
	return bot.Change{Path: in.Path, Kind: bot.UpdateFile, Before: in.Old, After: in.New, All: in.All}
}

// claudeSend is the tool of FoxTerm that writes to the agent in a terminal.
const claudeSend = "mcp__" + ownServer + "__" + sendTool

// claudeName is the name of a tool, with the one of its MCP server if it has one.
func claudeName(name string) string {
	if rest, ok := strings.CutPrefix(name, "mcp__"); ok {
		if server, tool, ok := strings.Cut(rest, "__"); ok {
			return toolName(server, tool)
		}
	}
	return name
}

// claudeRequest describes a tool for the user to decide on. If it is given anything that is not expected, all of it is shown
// as it is.
func claudeRequest(name string, raw json.RawMessage) bot.Request {
	r := bot.Request{Action: bot.Other, Name: claudeName(name), State: bot.Open, Complete: true}
	var given map[string]json.RawMessage
	if name == "" || json.Unmarshal(raw, &given) != nil || given == nil {
		r.Complete = false
		return r.Shown()
	}
	var in claudeInput
	// only fills in, and reports whether that is all there is to know.
	only := func(keys ...string) bool {
		known := map[string]bool{}
		for _, k := range keys {
			known[k] = true
		}
		for k := range given {
			if !known[k] {
				return false
			}
		}
		// Names of fields that differ only in their case would otherwise count as the same one.
		return json.NewDecoder(bytes.NewReader(raw)).Decode(&in) == nil
	}
	switch {
	case name == "Bash" && only("command", "description", "timeout", "run_in_background") && in.Command != "":
		r.Action, r.Text, r.Reason = bot.Command, in.Command, in.Description
	case name == "Write" && only("file_path", "content") && in.Path != "",
		name == "Edit" && only("file_path", "old_string", "new_string", "replace_all") && in.Path != "":
		r.Action, r.Changes = bot.Edit, []bot.Change{in.change(name)}
	case name == "Read" && only("file_path", "offset", "limit", "pages") && in.Path != "":
		r.Action, r.Text = bot.Read, in.Path
	case name == "WebFetch" && only("url", "prompt") && in.URL != "":
		r.Action, r.Text = bot.Web, in.URL
		if in.Prompt != "" {
			r.Text += "\n\n" + in.Prompt
		}
	case name == "WebSearch" && only("query") && in.Query != "":
		r.Action, r.Text = bot.Web, in.Query
	case name == claudeSend && only("to", "message") && in.To != "" && in.Message != "":
		r.Action, r.To, r.Text = bot.Write, in.To, in.Message
	default:
		r.Text = indented(raw)
	}
	return r.Shown()
}
