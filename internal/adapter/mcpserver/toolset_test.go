package mcpserver

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"foxterm/internal/adapter/control"
	"foxterm/internal/domain/agenttools"
	"foxterm/internal/infra/socket"
)

// switches are the choices of a user who changes them while everything runs.
type switches struct {
	mu      sync.Mutex
	choices agenttools.Choices
}

func (s *switches) set(c agenttools.Choices) { s.mu.Lock(); s.choices = c; s.mu.Unlock() }
func (s *switches) on(n agenttools.Name) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.choices.On(n)
}

// newSwitched has an app with the choices of the user. The MCP server offers everything, as one from an earlier version would.
func newSwitched(t *testing.T) (*harness, *switches, string) {
	t.Helper()
	h := newHarness(t)
	dir, err := os.MkdirTemp("", "aci")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	address := filepath.Join(dir, "s")
	l, ok, err := socket.Listen(address)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	t.Cleanup(func() { l.Close() })
	user := &switches{}
	go control.Serve(l, h.manager, nil, &computers{}, &fakeOrganizations{shown: "Personal"}, nil, user.on, func() {})
	h.client = control.NewClient(address)
	h.mcp = connectWith(t, h.client, false, false, everyTool)
	return h, user, address
}

func offered(t *testing.T, s *mcp.ClientSession) (names []agenttools.Name) {
	t.Helper()
	list, err := s.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range list.Tools {
		names = append(names, agenttools.Name(tool.Name))
	}
	return names
}

// The settings must show every tool there is, and nothing else.
func TestEveryToolIsInTheSettings(t *testing.T) {
	t.Parallel()
	server := New("test", control.NewClient("x"), nil, false, true, func(agenttools.Name) bool { return true })
	a, b := mcp.NewInMemoryTransports()
	if _, err := server.Connect(t.Context(), a, nil); err != nil {
		t.Fatal(err)
	}
	client, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(t.Context(), b, nil)
	if err != nil {
		t.Fatal(err)
	}
	var known []agenttools.Name
	for _, tool := range agenttools.All() {
		known = append(known, tool.Name)
	}
	got := offered(t, client)
	// Only sessions in FoxTerm get the ones for messages.
	got = append(got, agenttools.InGroup(agenttools.Messages)...)
	slices.Sort(known)
	slices.Sort(got)
	if !slices.Equal(got, known) {
		t.Errorf("offered: %v\nin the settings: %v", got, known)
	}
}

// A client hears about it when the user changes the tools, also if none is left.
func TestToolsChangeWhileConnected(t *testing.T) {
	t.Parallel()
	changed := make(chan struct{}, 100)
	server := New("test", control.NewClient("x"), nil, false, false, agenttools.Choices{agenttools.Stop: false}.On)
	a, b := mcp.NewInMemoryTransports()
	if _, err := server.Connect(t.Context(), a, nil); err != nil {
		t.Fatal(err)
	}
	client, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, &mcp.ClientOptions{
		ToolListChangedHandler: func(context.Context, *mcp.ToolListChangedRequest) { changed <- struct{}{} },
	}).Connect(t.Context(), b, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := offered(t, client); slices.Contains(got, agenttools.Stop) || !slices.Contains(got, agenttools.Run) {
		t.Fatal(got)
	}
	hear := func() {
		t.Helper()
		select {
		case <-changed:
		case <-time.After(5 * time.Second):
			t.Fatal("the client was not told")
		}
	}
	server.SetTools(agenttools.Choices{agenttools.Run: false}.On)
	hear()
	if got := offered(t, client); !slices.Contains(got, agenttools.Stop) || slices.Contains(got, agenttools.Run) {
		t.Error(got)
	}
	server.SetTools(func(agenttools.Name) bool { return false })
	hear()
	if got := offered(t, client); len(got) != 0 {
		t.Error(got)
	}
	server.SetTools(agenttools.Choices(nil).On)
	hear()
	if got := offered(t, client); !slices.Contains(got, agenttools.Run) {
		t.Error(got)
	}
}

// The app decides, whatever the MCP server offers.
func TestToolThatIsOff(t *testing.T) {
	t.Parallel()
	h, user, address := newSwitched(t)
	h.want(`status: idle`, "start", args{"name": "a", "cwd": folder(t, "shop")})
	refused := func(tool string, a args) {
		t.Helper()
		if text, isErr := h.call(tool, a); !isErr || !strings.Contains(text, "turned off the tool "+tool+" ") {
			t.Errorf("%s: %s", tool, text)
		}
	}

	// Each tool on its own: run needs the same operations as wait and screen.
	user.set(agenttools.Choices{agenttools.Wait: false, agenttools.Screen: false, agenttools.Send: false, agenttools.InputPrompt: false})
	go h.answer("shop/a", true)
	h.want(`last answer:\necho: hello`, "run", args{"name": "shop/a", "text": "hello", "timeout_seconds": 10})
	refused("wait", args{"name": "shop/a"})
	refused("screen", args{"name": "shop/a"})
	refused("send", args{"name": "shop/a"})
	refused("input_prompt", args{"name": "shop/a", "text": "x"})

	all := agenttools.Choices{}
	for _, tool := range agenttools.All() {
		all[tool.Name] = false
	}
	user.set(all)
	for tool, a := range map[string]args{
		"start": {"name": "b", "cwd": folder(t, "blog")}, "list": {}, "list_projects": {}, "stop": {"name": "shop/a"}, "run": {"name": "shop/a", "text": "x"},
		"rename": {"name": "shop/a", "new_name": "b"}, "delete_project": {"name": "shop"}, "remote_list": {}, "wait_any": {"names": []string{"shop/a"}},
	} {
		refused(tool, a)
	}

	// An MCP server from an earlier version does not say which tool it is for.
	old := func(op string, body string) (answer struct {
		Error string
		List  []any
	}) {
		t.Helper()
		_, out := post(t, address, op, []byte(body))
		if err := json.Unmarshal(out, &answer); err != nil {
			t.Fatal(err)
		}
		return answer
	}
	for _, op := range []string{"start", "stop", "prompt", "type", "submit", "wait", "screen", "key", "rename", "resume", "list-projects", "remote-list"} {
		if got := old(op, `{"name":"shop/a"}`); !strings.Contains(got.Error, "turned off") {
			t.Errorf("%s: %+v", op, got)
		}
	}
	// It opens the app with this, so it does not fail, but it says nothing either.
	if got := old("list", `{}`); got.Error != "" || len(got.List) != 0 {
		t.Errorf("list: %+v", got)
	}
	// These are not for agents.
	for _, op := range []string{"in-child", "show"} {
		if got := old(op, `{}`); got.Error != "" {
			t.Errorf("%s: %+v", op, got)
		}
	}
	if len(h.manager.List()) != 1 {
		t.Errorf("%+v", h.manager.List())
	}
	user.set(agenttools.Choices{agenttools.Wait: false})
	if got := old("wait", `{"name":"shop/a","timeout":1}`); got.Error != "" {
		t.Errorf("run also waits: %+v", got)
	}
	h.want(`Session closed`, "stop", args{"name": "shop/a"})
}
