package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"foxterm/internal/adapter/control"
	"foxterm/internal/domain/session"
	"foxterm/internal/fakecli"
	"foxterm/internal/infra/agentcli"
	"foxterm/internal/infra/local"
	"foxterm/internal/infra/socket"
	"foxterm/internal/usecase/sessions"
)

// MCP servers that are already running keep using the old version after an update, so the app must
// understand the requests of the previous release, and answer with everything that release reads.

// exchange is one request of an earlier release and the answer it got. "{folder}" and "{id1}" stand
// for values that differ every time.
type exchange struct {
	Op       string `json:"op"`
	Request  any    `json:"request"`
	Response any    `json:"response"`
}

// controlOps are all operations of the control socket for the sessions of this computer. The ones for
// other computers are in remote_test.go.
var controlOps = []string{
	"create-project", "list-projects", "update-project", "delete-project", "start", "resume", "rename", "type", "submit",
	"send", "key", "wait", "screen", "list", "stop", "hook", "in-child", "show",
}

// mapStrings returns a copy of a decoded JSON value with every string replaced.
func mapStrings(v any, fn func(string) string) any {
	switch v := v.(type) {
	case string:
		return fn(v)
	case []any:
		out := make([]any, len(v))
		for i := range v {
			out[i] = mapStrings(v[i], fn)
		}
		return out
	case map[string]any:
		out := map[string]any{}
		for k := range v {
			out[k] = mapStrings(v[k], fn)
		}
		return out
	}
	return v
}

// missing describes what the answer got lacks of the earlier answer want, or "" if nothing. New
// fields are fine. IDs in want are bound to the ones in got.
func missing(path string, want, got any, ids map[string]string) string {
	switch want := want.(type) {
	case map[string]any:
		m, ok := got.(map[string]any)
		if !ok {
			return fmt.Sprintf("%s: %v is not an object", path, got)
		}
		for k, v := range want {
			if _, ok := m[k]; !ok {
				return fmt.Sprintf("%s.%s is gone", path, k)
			}
			if diff := missing(path+"."+k, v, m[k], ids); diff != "" {
				return diff
			}
		}
		return ""
	case []any:
		l, ok := got.([]any)
		if !ok || len(l) != len(want) {
			return fmt.Sprintf("%s: got %v, want %v", path, got, want)
		}
		for i := range want {
			if diff := missing(fmt.Sprintf("%s[%d]", path, i), want[i], l[i], ids); diff != "" {
				return diff
			}
		}
		return ""
	case string:
		s, ok := got.(string)
		if ok && strings.HasPrefix(want, "{id") {
			if ids[want] == "" {
				ids[want] = s
			}
			want = ids[want]
		}
		// What is on the screen can still change right after an operation.
		if ok && path == ".screen" && s != "" {
			return ""
		}
		if s != want || !ok {
			return fmt.Sprintf("%s: got %v, want %q", path, got, want)
		}
		return ""
	}
	if !reflect.DeepEqual(got, want) {
		return fmt.Sprintf("%s: got %v, want %v", path, got, want)
	}
	return ""
}

// compatApp runs the app at the place where a process with the returned environment looks for it.
func compatApp(t *testing.T, hook []string) (h *harness, address string, env []string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("", "aci") // short, as in openHarness
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	if err := os.Mkdir(filepath.Join(dir, "foxterm"), 0o700); err != nil {
		t.Fatal(err)
	}
	address = filepath.Join(dir, "foxterm", "control.sock")
	l, ok, err := socket.Listen(address)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	m, err := sessions.NewManager(sessions.Config{
		Ports:        local.Ports(agentcli.Config{Hook: hook, Socket: address, Env: append(os.Environ(), "SHELL=/bin/bash", fakecli.FastExit)}),
		Options:      session.Options{Claude: exe, Codex: exe},
		StartTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	go control.Serve(l, m, nil, nil, nil, nil, nil, func() {})
	t.Cleanup(func() { m.Shutdown(); l.Close() })
	return &harness{t: t, manager: m, client: control.NewClient(address)}, address,
		append(os.Environ(), "XDG_RUNTIME_DIR="+dir, "FOXTERM_SOCKET=foxterm")
}

func testHook(t *testing.T) []string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return []string{exe, "hook"}
}

// post sends a request to the control socket as it is.
func post(t *testing.T, socket, op string, body []byte) (int, []byte) {
	t.Helper()
	c := http.Client{Transport: &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return new(net.Dialer).DialContext(ctx, "unix", socket)
		},
	}}
	res, err := c.Post("http://app/"+op, "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	out, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, out
}

func TestEarlierReleases(t *testing.T) {
	t.Parallel()
	files, err := filepath.Glob(filepath.Join("testdata", "control", "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatal(files, err)
	}
	for _, file := range files {
		t.Run(strings.TrimSuffix(filepath.Base(file), ".json"), func(t *testing.T) {
			t.Parallel()
			body, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			var exchanges []exchange
			if err := json.Unmarshal(body, &exchanges); err != nil {
				t.Fatal(err)
			}
			for _, op := range controlOps {
				if !slices.ContainsFunc(exchanges, func(e exchange) bool { return e.Op == op }) {
					t.Errorf("%s was not recorded", op)
				}
			}
			h, socket, _ := compatApp(t, testHook(t))
			shop, ids := folder(t, "shop"), map[string]string{}
			for i, e := range exchanges {
				request, err := json.Marshal(mapStrings(e.Request, func(s string) string {
					if id := ids[s]; id != "" {
						return id
					}
					return strings.ReplaceAll(s, "{folder}", shop)
				}))
				if err != nil {
					t.Fatal(err)
				}
				if e.Op == "submit" {
					go h.answer("shop/a", true)
				}
				status, answer := post(t, socket, e.Op, request)
				var got any
				if err := json.Unmarshal(answer, &got); err != nil || status != http.StatusOK {
					t.Fatalf("%d %s: %d %s", i, e.Op, status, answer)
				}
				got = mapStrings(got, func(s string) string { return strings.ReplaceAll(s, shop, "{folder}") })
				if diff := missing("", e.Response, got, ids); diff != "" {
					t.Fatalf("%d %s: %s", i, e.Op, diff)
				}
			}
		})
	}
}

// TestRecordControl writes the file for TestEarlierReleases. Run it in the code of a release:
//
//	FOXTERM_RECORD=$PWD/internal/adapter/mcpserver/testdata/control/v1.2.3.json go test -run TestRecordControl ./internal/adapter/mcpserver
func TestRecordControl(t *testing.T) {
	target := os.Getenv("FOXTERM_RECORD")
	if target == "" {
		t.Skip("FOXTERM_RECORD is not set")
	}
	h, socket, _ := compatApp(t, testHook(t))
	shop := folder(t, "shop")
	var exchanges []exchange

	// The client of this release talks to the app through a proxy that writes down what it sees.
	proxy, err := net.Listen("unix", socket+"2")
	if err != nil {
		t.Fatal(err)
	}
	defer proxy.Close()
	ids := map[string]string{}
	tokens := func(v any) any {
		return mapStrings(v, func(s string) string {
			if ids[s] != "" {
				return ids[s]
			}
			return strings.ReplaceAll(s, shop, "{folder}")
		})
	}
	var find func(any)
	find = func(v any) {
		switch v := v.(type) {
		case []any:
			for _, x := range v {
				find(x)
			}
		case map[string]any:
			for _, k := range []string{"projectId", "id"} {
				if id, _ := v[k].(string); id != "" && ids[id] == "" {
					ids[id] = fmt.Sprintf("{id%d}", len(ids)+1)
				}
			}
			for _, x := range v {
				find(x)
			}
		}
	}
	go http.Serve(proxy, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		op := strings.TrimPrefix(r.URL.Path, "/")
		status, answer := post(t, socket, op, body)
		var request, response any
		if json.Unmarshal(body, &request) != nil || json.Unmarshal(answer, &response) != nil {
			t.Errorf("%s: %s", op, answer)
		}
		find(response)
		exchanges = append(exchanges, exchange{op, tokens(request), tokens(response)})
		w.WriteHeader(status)
		_, _ = w.Write(answer)
	}))

	c, ctx := control.NewClient(socket+"2"), t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	wait := func() {
		t.Helper()
		_, err := c.Wait(ctx, "shop/a", 10*time.Second)
		must(err)
	}
	_, _, err = c.CreateProject(ctx, "store", shop, "")
	must(err)
	_, err = c.UpdateProject(ctx, "store", "shop", "")
	must(err)
	_, err = c.Projects(ctx)
	must(err)
	i, err := c.Start(ctx, session.StartOptions{Name: "b", Cwd: shop, Model: "sonnet", PermissionMode: "plan"}, "")
	must(err)
	_, err = c.Rename(ctx, "shop/b", "a")
	must(err)
	_, err = c.Type(ctx, "shop/a", "hello")
	must(err)
	go h.answer("shop/a", true)
	_, err = c.Submit(ctx, "shop/a")
	must(err)
	wait()
	permission := session.Event{Name: "PermissionRequest", SessionID: "sid", Tool: "Bash", Key: "k", Detail: "rm x"}
	must(c.Hook(ctx, i.ID, permission))
	_, _, err = c.List(ctx)
	must(err)
	if _, err := c.Key(ctx, "shop/a", []string{"Enter"}); err == nil {
		t.Fatal("a permission was answered")
	}
	permission.Name = "PostToolUse"
	must(c.Hook(ctx, i.ID, permission))
	_, err = c.Key(ctx, "shop/a", []string{"Space"})
	must(err)
	_, err = c.Screen(ctx, "shop/a", 10)
	must(err)
	if c.InChild(ctx, []int{1}) {
		t.Fatal("process 1 is not a session")
	}
	must(c.Show(ctx))
	if _, err := c.Resume(ctx, "shop/a"); err == nil {
		t.Fatal("a running session was resumed")
	}
	_, err = c.Stop(ctx, "shop/a")
	must(err)
	must(c.DeleteProject(ctx, "shop"))
	// Releases before v0.4.0 used it. It only tells the user to reconnect.
	res, err := (&http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, "unix", socket+"2")
	}}}).Post("http://app/send", "application/json", strings.NewReader(`{"name":"shop/a","text":"hello"}`))
	must(err)
	res.Body.Close()

	body, err := json.MarshalIndent(exchanges, "", "\t")
	must(err)
	must(os.MkdirAll(filepath.Dir(target), 0o755))
	must(os.WriteFile(target, append(body, '\n'), 0o644))
}

// TestPreviousProgram runs the mcp and hook commands of a released program against this app. See
// scripts/compat.sh.
func TestPreviousProgram(t *testing.T) {
	previous := os.Getenv("FOXTERM_PREVIOUS")
	if previous == "" {
		t.Skip("FOXTERM_PREVIOUS is not set")
	}
	h, _, env := compatApp(t, []string{previous, "hook"})
	cmd := exec.Command(previous, "mcp")
	cmd.Env = env
	cmd.Stderr = os.Stderr
	var err error
	h.mcp, err = mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(t.Context(), &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer h.mcp.Close()
	if r, err := h.mcp.ListTools(t.Context(), nil); err != nil || len(r.Tools) == 0 {
		t.Fatalf("no tools, which is right only if this test runs in a session of the app: %v", err)
	}
	shop := folder(t, "shop")
	for _, agent := range []string{"claude", "codex"} {
		name := "shop/" + agent
		h.want(`status: idle`, "start", args{"name": agent, "agent": agent, "cwd": shop})
		h.send(`status:`, name, "hello")
		h.want(`status: idle.*echo: hello`, "wait", args{"name": name, "timeout_seconds": 10})
		h.send(`status:`, name, "need permission")
		h.want(`status: permission.*Bash rm x`, "wait", args{"name": name, "timeout_seconds": 10})
		h.deny("key", args{"name": name, "keys": []string{"Enter"}})
		h.want(name, "list", nil)
		h.want(`resume`, "stop", args{"name": name})
	}
	h.want(`shop`, "list_projects", nil)
	h.want(``, "delete_project", args{"name": "shop"})
}
