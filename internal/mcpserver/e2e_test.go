package mcpserver

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"ai-cli-interactive/internal/control"
	"ai-cli-interactive/internal/session"
)

// Binary test ini juga berperan sebagai hook dan sebagai Claude tiruan, jadi tidak ada
// kuota yang terpakai.
func TestMain(m *testing.M) {
	switch {
	case len(os.Args) == 4 && os.Args[1] == "hook":
		e, err := session.ParseHook(os.Stdin)
		if err == nil {
			err = control.NewClient(os.Args[2]).Hook(context.Background(), os.Args[3], e)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	case slices.Contains(os.Args, "--settings"):
		fakeClaude()
	default:
		os.Exit(m.Run())
	}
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

	fmt.Printf("FAKE nested=%q child=%s\n", os.Getenv("CLAUDECODE"), os.Getenv(session.ChildMarker))
	if cwd, _ := os.Getwd(); strings.HasSuffix(cwd, "untrusted") {
		fmt.Println("Trust this repository?")
	} else {
		fire("SessionStart", map[string]any{"source": "startup"})
	}
	waiting := false
	for in := bufio.NewScanner(os.Stdin); in.Scan(); {
		line := in.Text()
		if waiting {
			waiting = false
			fire("PostToolUse", permission)
			fire("Stop", map[string]any{"last_assistant_message": "izin dijawab"})
			continue
		}
		fire("UserPromptSubmit", nil)
		switch line {
		case "butuh izin":
			waiting = true
			fire("PermissionRequest", permission)
			fmt.Println("Izinkan rm x?")
		case "keluar":
			os.Exit(3)
		default:
			time.Sleep(300 * time.Millisecond)
			fire("Stop", map[string]any{"last_assistant_message": "gema: " + line})
		}
	}
}

type harness struct {
	t       *testing.T
	manager *session.Manager
	client  *control.Client
	mcp     *mcp.ClientSession
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// Path Unix socket dibatasi sekitar 108 byte, jadi t.TempDir bisa terlalu panjang.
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
	m := session.NewManager(session.Config{
		Claude: exe, Hook: []string{exe, "hook", socket}, Env: append(os.Environ(), "CLAUDECODE=1"),
		StartTimeout: 3 * time.Second,
	})
	go control.Serve(l, m, func() {})
	t.Cleanup(func() { m.StopAll(); l.Close() })
	c := control.NewClient(socket)
	return &harness{t: t, manager: m, client: c, mcp: connect(t, c, false)}
}

func connect(t *testing.T, c *control.Client, child bool) *mcp.ClientSession {
	t.Helper()
	a, b := mcp.NewInMemoryTransports()
	server := New(c, func(context.Context) error { return nil }, child)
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
		h.t.Fatalf("%s: tidak cocok dengan %q:\n%s", tool, pattern, text)
	}
}

func (h *harness) deny(tool string, args map[string]any) {
	h.t.Helper()
	if text, isErr := h.call(tool, args); !isErr {
		h.t.Fatalf("%s seharusnya ditolak:\n%s", tool, text)
	}
}

func (h *harness) eventually(what string, ok func() bool) {
	h.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			h.t.Fatalf("tidak terjadi: %s", what)
		}
	}
}

type args = map[string]any

func TestConversation(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.want(`status: idle.*nested="" child=1`, "start", args{"name": "a", "cwd": t.TempDir()})
	h.deny("start", args{"name": "a", "cwd": t.TempDir()})

	h.want(`status:`, "send", args{"name": "a", "text": "halo; dunia;"})
	h.want(`status: idle.*gema: halo; dunia;`, "wait", args{"name": "a", "timeout_seconds": 10})

	h.want(`status:`, "send", args{"name": "a", "text": "butuh izin"})
	h.want(`status: permission.*Bash rm x.*jendela`, "wait", args{"name": "a", "timeout_seconds": 10})
	h.eventually("dialog tampil", func() bool {
		text, _ := h.call("screen", args{"name": "a", "history": 10})
		return strings.Contains(text, "Izinkan rm x?")
	})
	h.deny("key", args{"name": "a", "keys": []string{"Enter"}})
	h.deny("send", args{"name": "a", "text": "ya"})
	h.want(`^a\tpermission\t`, "list", nil)

	// Pengguna menjawab dari UI.
	if err := h.manager.Input(h.manager.List()[0].ID, "\r"); err != nil {
		t.Fatal(err)
	}
	h.eventually("izin terjawab", func() bool {
		i := h.manager.List()[0]
		return i.LastMessage == "izin dijawab" && i.Status == session.Idle
	})
	h.want(`claude --resume sid`, "stop", args{"name": "a"})
	h.want(`Tidak ada sesi`, "list", nil)
}

func TestTrustDialogNeedsHuman(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	cwd := filepath.Join(t.TempDir(), "untrusted")
	if err := os.Mkdir(cwd, 0o700); err != nil {
		t.Fatal(err)
	}
	h.want(`status: starting.*jendela.*Trust this`, "start", args{"name": "b", "cwd": cwd})
	h.deny("key", args{"name": "b", "keys": []string{"Enter"}})
}

func TestExitedProcess(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.want(`status: idle`, "start", args{"name": "c", "cwd": t.TempDir()})
	h.call("send", args{"name": "c", "text": "keluar"})
	h.want(`status: ended.*FAKE`, "wait", args{"name": "c", "timeout_seconds": 5})
	h.want(`Sesi ditutup`, "stop", args{"name": "c"})
}

func TestInvalidArguments(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.deny("start", args{"name": "d", "cwd": "relatif"})
	h.deny("start", args{"name": "Salah Nama", "cwd": t.TempDir()})
	h.deny("start", args{"name": "d", "cwd": t.TempDir(), "permission_mode": "bypassPermissions"})
	h.deny("start", args{"name": "d", "cwd": t.TempDir(), "model": "--dangerously-skip-permissions"})
	h.deny("screen", args{"name": "tidak-ada"})
	h.deny("key", args{"name": "d", "keys": []string{"Shift+Tab"}})
}

func TestChildSessionHasNoTools(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	r, err := connect(t, h.client, true).ListTools(t.Context(), nil)
	if err == nil && len(r.Tools) > 0 {
		t.Fatalf("sesi anak mendapat %d tool", len(r.Tools))
	}
}

func TestSingleInstance(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "s")
	l, ok, err := control.Listen(path)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	defer l.Close()
	if _, ok, err := control.Listen(path); ok || err != nil {
		t.Fatalf("instance kedua: ok=%v err=%v", ok, err)
	}
}
