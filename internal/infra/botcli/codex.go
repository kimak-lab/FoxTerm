package botcli

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	"foxterm/internal/domain/bot"
)

// codex is the protocol of codex app-server: JSON-RPC, one message in each line.
type codex struct {
	launch bot.Launch
	write  func(any)
	calls  int
	// answers has what to do with the answers of the calls that are open.
	answers map[int]func(result json.RawMessage, failed *codexError) []bot.Event
	thread  string
	// ready means that the thread knows its instructions. Until then, waiting is the message to send.
	ready   bool
	waiting string
	turn    string
	// stopping means that the user has stopped the turn. It may not have an ID yet.
	stopping bool
	// changes are the ones of the edits that are open, because a request only names the item.
	changes map[string][]codexChange
	// running has the IDs of the tools of MCP servers by their name, for the same reason.
	running map[string]string
	asked   map[string]codexAsked
}

type codexError struct {
	Message string
	Info    json.RawMessage `json:"codexErrorInfo"`
}

type codexAsked struct {
	id json.RawMessage
	// tool means that the request is about one of an MCP server, which is answered in another way.
	tool bool
}

type codexChange struct {
	Path string
	Kind struct {
		Type string
		To   *string `json:"move_path"`
	}
	Diff string
}

func newCodex(l bot.Launch, write func(any)) *codex {
	return &codex{
		launch: l, write: write, answers: map[int]func(json.RawMessage, *codexError) []bot.Event{},
		changes: map[string][]codexChange{}, running: map[string]string{}, asked: map[string]codexAsked{},
	}
}

func (c *codex) call(method string, params any, then func(json.RawMessage, *codexError) []bot.Event) {
	c.calls++
	c.answers[c.calls] = then
	c.write(object{"id": c.calls, "method": method, "params": params})
}

// begin opens the thread. The first message waits for that.
func (c *codex) begin() {
	// The name has to be the same everywhere.
	client := object{"clientInfo": object{"name": "foxterm", "title": "FoxTerm", "version": "1"}}
	c.call("initialize", client, func(_ json.RawMessage, failed *codexError) []bot.Event {
		if failed != nil {
			return c.ended(failed)
		}
		c.write(object{"method": "initialized"})
		c.open()
		return nil
	})
}

func (c *codex) open() {
	sandbox := "read-only"
	if c.launch.Mode == bot.Edits {
		sandbox = "workspace-write"
	}
	params := object{
		"cwd": c.launch.Folder, "sandbox": sandbox, "approvalPolicy": "on-request", "developerInstructions": c.launch.Instructions,
		// Otherwise Codex may let a model decide instead of the user, as it does by itself with this sandbox.
		"approvalsReviewer": "user",
	}
	if c.launch.Model != "" {
		params["model"] = c.launch.Model
	}
	method := "thread/start"
	if c.launch.Conversation != "" {
		method = "thread/resume"
		params["threadId"], params["excludeTurns"] = c.launch.Conversation, true
	}
	c.call(method, params, func(result json.RawMessage, failed *codexError) []bot.Event {
		var r struct{ Thread struct{ ID string } }
		if failed == nil && (json.Unmarshal(result, &r) != nil || r.Thread.ID == "") {
			failed = &codexError{Message: "Codex did not open a conversation."}
		}
		if failed != nil {
			return c.ended(failed)
		}
		c.thread = r.Thread.ID
		if c.launch.Conversation == "" || c.launch.Told == c.launch.Instructions {
			return c.opened()
		}
		// Codex keeps the instructions that a thread has begun with.
		changed := "The user has changed your instructions. These replace the ones from before:\n\n" + c.launch.Instructions
		c.call("thread/inject_items", object{"threadId": c.thread, "items": []any{object{
			"type": "message", "role": "developer", "content": []any{object{"type": "input_text", "text": changed}},
		}}}, func(_ json.RawMessage, failed *codexError) []bot.Event {
			if failed != nil {
				return c.ended(failed)
			}
			return c.opened()
		})
		return nil
	})
}

func (c *codex) opened() []bot.Event {
	c.ready = true
	out := []bot.Event{bot.Started{Conversation: c.thread}}
	if text := c.waiting; text != "" {
		if c.waiting = ""; c.stopping {
			return append(out, c.ended(nil)...)
		}
		c.start(text)
	}
	return out
}

func (c *codex) send(text string) {
	c.turn, c.stopping = "", false
	if !c.ready {
		c.waiting = text
		return
	}
	c.start(text)
}

func (c *codex) start(text string) {
	input := []any{object{"type": "text", "text": text, "text_elements": []any{}}}
	c.call("turn/start", object{"threadId": c.thread, "input": input}, func(result json.RawMessage, failed *codexError) []bot.Event {
		if failed != nil {
			return c.ended(failed)
		}
		var r struct{ Turn struct{ ID string } }
		_ = json.Unmarshal(result, &r)
		c.began(r.Turn.ID)
		return nil
	})
}

func (c *codex) began(turn string) {
	if c.turn == "" && turn != "" {
		if c.turn = turn; c.stopping {
			c.stop()
		}
	}
}

func (c *codex) interrupt() {
	c.stopping = true
	if c.turn != "" {
		c.stop()
	}
}

func (c *codex) stop() {
	c.call("turn/interrupt", object{"threadId": c.thread, "turnId": c.turn}, func(json.RawMessage, *codexError) []bot.Event { return nil })
}

func (c *codex) answer(id string, allow bool) {
	a, ok := c.asked[id]
	if !ok {
		return
	}
	delete(c.asked, id)
	var result object
	switch {
	case a.tool && allow:
		result = object{"action": "accept", "content": object{}, "_meta": nil}
	case a.tool:
		result = object{"action": "decline", "content": nil, "_meta": nil}
	case allow:
		// Only this once: not the ones that also allow it for later.
		result = object{"decision": "accept"}
	default:
		result = object{"decision": "decline"}
	}
	c.write(object{"id": a.id, "result": result})
}

type codexLine struct {
	ID     json.RawMessage
	Method string
	Params json.RawMessage
	Result json.RawMessage
	Error  *codexError
}

func (c *codex) read(line []byte) []bot.Event {
	var m codexLine
	if json.Unmarshal(line, &m) != nil {
		return nil
	}
	switch {
	case m.Method != "" && m.ID != nil:
		return c.requested(m)
	case m.Method != "":
		return c.told(m)
	}
	id, err := strconv.Atoi(string(m.ID))
	then, ok := c.answers[id]
	if err != nil || !ok {
		return nil
	}
	delete(c.answers, id)
	return then(m.Result, m.Error)
}

func (c *codex) told(m codexLine) []bot.Event {
	var p struct {
		Thread    string `json:"threadId"`
		RequestID json.RawMessage
		ItemID    string
		Delta     string
		Turn      struct {
			ID, Status string
			Error      *codexError
		}
		Item json.RawMessage
	}
	if json.Unmarshal(m.Params, &p) != nil {
		return nil
	}
	if m.Method == "serverRequest/resolved" {
		delete(c.asked, string(p.RequestID))
		return []bot.Event{bot.Withdrawn{ID: string(p.RequestID)}}
	}
	// An agent that the bot has started has a thread of its own. Of that, only the requests matter.
	ours := p.Thread == c.thread
	switch m.Method {
	case "item/started", "item/completed":
		return c.item(p.Item, m.Method == "item/completed", ours)
	case "item/agentMessage/delta":
		if ours && p.Delta != "" {
			return []bot.Event{bot.Wrote{ID: p.ItemID, Text: p.Delta}}
		}
	case "turn/started":
		if ours {
			c.began(p.Turn.ID)
		}
	case "turn/completed":
		if !ours {
			return nil
		}
		if p.Turn.Status == "completed" {
			c.forget()
			return []bot.Event{bot.Ended{}}
		}
		if p.Turn.Status == "interrupted" {
			c.stopping = true
		}
		if p.Turn.Error == nil {
			p.Turn.Error = &codexError{Message: "Codex did not finish."}
		}
		return c.ended(p.Turn.Error)
	}
	return nil
}

func (c *codex) forget() {
	c.turn, c.stopping = "", false
	clear(c.changes)
	clear(c.running)
	clear(c.asked)
}

// ended is the end of a turn that has failed, or that the user has stopped.
func (c *codex) ended(failed *codexError) []bot.Event {
	why := &bot.Failure{Reason: bot.ReasonStopped}
	if !c.stopping && failed != nil {
		why = c.why(failed.Message)
		var info string
		_ = json.Unmarshal(failed.Info, &info)
		switch {
		case info == "unauthorized":
			why.Reason = bot.ReasonSignIn
		case strings.HasSuffix(info, "LimitExceeded") || info == "sessionBudgetExceeded":
			why.Reason = bot.ReasonLimit
		}
	}
	c.forget()
	return []bot.Event{bot.Ended{Why: why}}
}

func (c *codex) why(text string) *bot.Failure {
	f := &bot.Failure{Reason: bot.ReasonOther, Text: bot.Reveal(text)}
	lower := strings.ToLower(text)
	switch {
	case strings.Contains(lower, "no rollout found"):
		f.Reason = bot.ReasonLost
	case strings.Contains(lower, "codex login") || strings.Contains(lower, "not logged in") || strings.Contains(lower, "401 unauthorized"):
		f.Reason = bot.ReasonSignIn
	case strings.Contains(lower, "usage limit"):
		f.Reason = bot.ReasonLimit
	}
	return f
}

type codexItem struct {
	Type, ID, Text, Status string
	Command, Query         string
	Actions                []struct{ Type string } `json:"commandActions"`
	Output                 *string                 `json:"aggregatedOutput"`
	Changes                []codexChange
	Server, Tool           string
	Arguments              json.RawMessage
	Result                 *struct{ Content json.RawMessage }
	Error                  *struct{ Message string }
}

func (c *codex) item(raw json.RawMessage, done, ours bool) []bot.Event {
	var i codexItem
	if json.Unmarshal(raw, &i) != nil {
		return nil
	}
	if i.Type == "fileChange" {
		if c.changes[i.ID] = i.Changes; done {
			delete(c.changes, i.ID)
		}
	}
	if !ours {
		return nil
	}
	t := bot.Tool{Name: i.Type, State: bot.Running}
	switch i.Status {
	case "completed":
		t.State = bot.Done
	case "failed":
		t.State = bot.Failed
	case "declined":
		t.State = bot.Denied
	case "":
		if done {
			t.State = bot.Done
		}
	}
	switch i.Type {
	case "agentMessage":
		if !done || i.Text == "" {
			return nil
		}
		return []bot.Event{bot.Finished{ID: i.ID, Text: i.Text}}
	case "commandExecution":
		t.Action, t.Name, t.Detail = bot.Command, "Shell", unwrapShell(i.Command)
		kinds := map[string]bool{}
		for _, a := range i.Actions {
			kinds[a.Type] = true
		}
		switch {
		case len(kinds) == 0 || kinds["unknown"]:
		case len(kinds) == 1 && kinds["read"]:
			t.Action = bot.Read
		default:
			t.Action = bot.Search
		}
		if i.Output != nil {
			t.SetOutput(*i.Output)
		}
	case "fileChange":
		t.Action, t.Name, t.Changes = bot.Edit, "Edit", bot.ShownChanges(changesOf(i.Changes))
		var paths []string
		for _, change := range i.Changes {
			paths = append(paths, change.Path)
		}
		t.Detail = strings.Join(paths, ", ")
	case "mcpToolCall":
		t.Action, t.Name, t.Detail = bot.Other, toolName(i.Server, i.Tool), compact(i.Arguments)
		if to, text, ok := messageOf(i.Server, i.Tool, i.Arguments); ok {
			t.Action, t.Detail, t.Message = bot.Write, to, bot.Reveal(text)
		}
		c.running[t.Name] = i.ID
		if i.Result != nil {
			t.SetOutput(texts(i.Result.Content))
		}
		if i.Error != nil {
			t.SetOutput(i.Error.Message)
		}
	case "webSearch":
		t.Action, t.Name, t.Detail = bot.Web, "WebSearch", i.Query
	case "collabAgentToolCall":
		t.Action, t.Name = bot.Other, toolName("agent", i.Tool)
	default:
		return nil // such as what it thinks, or the message of the user
	}
	t.Name, t.Detail = bot.Reveal(t.Name), bot.Reveal(t.Detail)
	return []bot.Event{bot.Tooled{ID: i.ID, Tool: t}}
}

func changesOf(list []codexChange) []bot.Change {
	out := make([]bot.Change, len(list))
	for i, c := range list {
		switch out[i] = (bot.Change{Path: c.Path, Kind: bot.UpdateFile}); c.Kind.Type {
		case "add":
			out[i].Kind, out[i].After = bot.AddFile, c.Diff
		case "delete":
			out[i].Kind, out[i].Before = bot.DeleteFile, c.Diff
		default:
			if out[i].Diff = c.Diff; c.Kind.To != nil {
				out[i].To = *c.Kind.To
			}
		}
	}
	return out
}

func (c *codex) requested(m codexLine) []bot.Event {
	var p struct {
		Kind, ItemID, Command, Cwd, Reason string
		GrantRoot                          *string
		Network                            *struct{ Host, Protocol string } `json:"networkApprovalContext"`
		Server                             string                           `json:"serverName"`
		Mode                               string
		Meta                               struct {
			Kind   string          `json:"codex_approval_kind"`
			Tool   string          `json:"tool_name"`
			Params json.RawMessage `json:"tool_params"`
		} `json:"_meta"`
		Schema struct{ Properties map[string]any } `json:"requestedSchema"`
	}
	known := json.Unmarshal(m.Params, &p) == nil
	r := bot.Request{Folder: p.Cwd, Reason: p.Reason, State: bot.Open, Complete: known}
	tool := false
	switch {
	case m.Method == "item/commandExecution/requestApproval":
		r.Action, r.Name, r.Text = bot.Command, "Shell", unwrapShell(p.Command)
		if p.Network != nil {
			r.Action, r.Text = bot.Web, strings.TrimSpace(p.Network.Protocol+"://"+p.Network.Host+"\n\n"+r.Text)
		}
		// Such as input for a program that runs already, which the command says nothing about.
		if p.Kind != "" && p.Kind != "command" {
			r.Name, r.Complete = p.Kind, false
		}
		r.Complete = r.Complete && r.Text != ""
	case m.Method == "item/fileChange/requestApproval":
		r.Action, r.Name, r.Changes = bot.Edit, "Edit", changesOf(c.changes[p.ItemID])
		// With a root, it would be for more than these files.
		r.Complete = r.Complete && len(r.Changes) > 0 && p.GrantRoot == nil
	case m.Method == "mcpServer/elicitation/request" && known && p.Meta.Kind == "mcp_tool_call" && p.Mode == "form" && len(p.Schema.Properties) == 0:
		r.Action, r.Name, r.Text, tool = bot.Other, toolName(p.Server, p.Meta.Tool), indented(p.Meta.Params), true
		r.Complete = p.Meta.Tool != "" && p.Meta.Params != nil
		if to, text, ok := messageOf(p.Server, p.Meta.Tool, p.Meta.Params); ok {
			r.Action, r.To, r.Text = bot.Write, to, text
		}
		p.ItemID = c.running[r.Name]
	case m.Method == "mcpServer/elicitation/request":
		c.write(object{"id": m.ID, "result": object{"action": "decline", "content": nil, "_meta": nil}})
		return []bot.Event{bot.Declined{What: p.Server}}
	default:
		c.write(object{"id": m.ID, "error": object{"code": -32601, "message": "FoxTerm does not support this"}})
		return []bot.Event{bot.Declined{What: m.Method}}
	}
	id := string(m.ID)
	c.asked[id] = codexAsked{slices.Clone(m.ID), tool}
	return []bot.Event{bot.Wants{ID: id, Tool: p.ItemID, Request: r.Shown()}}
}
