package mcpserver

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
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

	source := "startup"
	if i := slices.Index(os.Args, "--resume"); i >= 0 {
		if os.Args[i+1] != "sid" {
			fmt.Println("No conversation found with session ID: " + os.Args[i+1])
			os.Exit(1)
		}
		source = "resume"
	}
	fmt.Printf("FAKE source=%s model=%v ", source, slices.Contains(os.Args, "--model"))
	fmt.Printf("nested=%q child=%s\n", os.Getenv("CLAUDECODE"), os.Getenv(session.ChildMarker))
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
	return openHarness(t, filepath.Join(t.TempDir(), "projects.json"))
}

func openHarness(t *testing.T, store string) *harness {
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
	m, err := session.NewManager(session.Config{
		Claude: exe, Hook: []string{exe, "hook", socket}, Env: append(os.Environ(), "CLAUDECODE=1", "SHELL=/bin/bash"),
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

// folder membuat folder project dengan nama tertentu.
func folder(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

type args = map[string]any

func TestConversation(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	cwd := folder(t, "toko")
	h.want(`sesi: toko/a\n.*status: idle.*nested="" child=1`, "start", args{"name": "a", "cwd": cwd})
	h.deny("start", args{"name": "a", "cwd": cwd})

	h.want(`status:`, "send", args{"name": "toko/a", "text": "halo; dunia;"})
	h.want(`status: idle.*gema: halo; dunia;`, "wait", args{"name": "toko/a", "timeout_seconds": 10})

	h.want(`status:`, "send", args{"name": "toko/a", "text": "butuh izin"})
	h.want(`status: permission.*Bash rm x.*jendela`, "wait", args{"name": "toko/a", "timeout_seconds": 10})
	h.eventually("dialog tampil", func() bool {
		text, _ := h.call("screen", args{"name": "toko/a", "history": 10})
		return strings.Contains(text, "Izinkan rm x?")
	})
	h.deny("key", args{"name": "toko/a", "keys": []string{"Enter"}})
	h.deny("send", args{"name": "toko/a", "text": "ya"})
	h.want(`^toko/a\tpermission\t`, "list", nil)

	// Pengguna menjawab dari UI.
	if err := h.manager.Input(h.manager.List()[0].ID, "\r"); err != nil {
		t.Fatal(err)
	}
	h.eventually("izin terjawab", func() bool {
		i := h.manager.List()[0]
		return i.LastMessage == "izin dijawab" && i.Status == session.Idle
	})
	h.want(`claude --resume sid`, "stop", args{"name": "toko/a"})
	h.want(`Tidak ada sesi`, "list", nil)
}

func TestTrustDialogNeedsHuman(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.want(`status: starting.*jendela.*Trust this`, "start", args{"name": "b", "cwd": folder(t, "untrusted")})
	h.deny("key", args{"name": "untrusted/b", "keys": []string{"Enter"}})
}

func TestExitedProcess(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.want(`status: idle`, "start", args{"name": "c", "cwd": folder(t, "toko")})
	h.call("send", args{"name": "toko/c", "text": "keluar"})
	h.want(`status: ended.*FAKE`, "wait", args{"name": "toko/c", "timeout_seconds": 5})
	h.want(`status: idle.*source=resume`, "resume", args{"name": "toko/c"})
	h.want(`Sesi ditutup`, "stop", args{"name": "toko/c"})
}

func TestInvalidArguments(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.deny("start", args{"name": "d", "cwd": "relatif"})
	h.deny("start", args{"name": "Salah Nama", "cwd": t.TempDir()})
	h.deny("start", args{"name": "d", "cwd": t.TempDir(), "permission_mode": "bypassPermissions"})
	h.deny("start", args{"name": "d", "cwd": t.TempDir(), "model": "--dangerously-skip-permissions"})
	h.deny("screen", args{"name": "tidak/ada"})
	h.deny("screen", args{"name": "tanpa-project"})
	h.deny("key", args{"name": "x/d", "keys": []string{"Shift+Tab"}})
}

func TestInvalidStartLeavesNoProject(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.deny("start", args{"name": "d", "cwd": t.TempDir(), "model": "--x"})
	if p := h.manager.Projects(); len(p) != 0 {
		t.Fatalf("project tersisa: %+v", p)
	}
}

func TestProjects(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	toko := folder(t, "Toko Online")
	sub := filepath.Join(toko, "api")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	p, err := h.manager.CreateProject("", toko+"/")
	if err != nil || p.Name != "toko-online" || p.Path != toko {
		t.Fatal(p, err)
	}
	if _, err := h.manager.CreateProject("lain", toko); err == nil {
		t.Fatal("folder yang sama diterima dua kali")
	}
	if _, err := h.manager.CreateProject("toko-online", t.TempDir()); err == nil {
		t.Fatal("nama yang sama diterima dua kali")
	}

	// Subfolder masuk ke project yang memuatnya; folder saudara dengan awalan sama tidak.
	h.want(`sesi: toko-online/a\n`, "start", args{"name": "a", "cwd": sub})
	sibling := toko + " 2"
	if err := os.Mkdir(sibling, 0o700); err != nil {
		t.Fatal(err)
	}
	h.want(`sesi: toko-online-2/a\n`, "start", args{"name": "a", "cwd": sibling})

	for _, want := range []string{"claude", "claude-2"} {
		if i, err := h.manager.Start(session.StartOptions{ProjectID: p.ID}); err != nil || i.Name != want || i.Cwd != toko {
			t.Fatal(i, err)
		}
	}
	if err := h.manager.RemoveProject(p.ID); err != nil {
		t.Fatal(err)
	}
	h.want(`^toko-online-2/a\t[^\n]*$`, "list", nil)
	if _, err := os.Stat(sub); err != nil {
		t.Fatal("folder project ikut terhapus")
	}
}

func TestShellIsOnlyForTheUser(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	p, err := h.manager.CreateProject("toko", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	i, err := h.manager.Start(session.StartOptions{ProjectID: p.ID, Kind: session.Shell})
	if err != nil || i.Name != "shell" || i.Status != session.Running {
		t.Fatal(i, err)
	}
	h.want(`Tidak ada sesi`, "list", nil)
	for tool, a := range map[string]args{
		"send": {"text": "ls"}, "key": {"keys": []string{"Enter"}}, "screen": {}, "wait": {}, "stop": {}, "resume": {},
	} {
		a["name"] = "toko/shell"
		h.deny(tool, a)
	}

	// Program latar depan ikut berhenti saat terminal ditutup.
	pidFile := filepath.Join(p.Path, "pid")
	if err := h.manager.Input(i.ID, "echo marker=[$"+session.ChildMarker+"] > env; sh -c 'echo $$ > pid; exec sleep 300'\r"); err != nil {
		t.Fatal(err)
	}
	var pid string
	h.eventually("program berjalan", func() bool {
		b, _ := os.ReadFile(pidFile)
		pid = strings.TrimSpace(string(b))
		return pid != ""
	})
	if env, _ := os.ReadFile(filepath.Join(p.Path, "env")); strings.TrimSpace(string(env)) != "marker=[]" {
		t.Fatalf("env shell: %s", env)
	}
	if err := h.manager.Remove(i.ID); err != nil {
		t.Fatal(err)
	}
	h.eventually("program berhenti", func() bool {
		_, err := os.Stat("/proc/" + pid)
		return os.IsNotExist(err)
	})
}

func TestTerminalsSurviveRestart(t *testing.T) {
	t.Parallel()
	store := filepath.Join(t.TempDir(), "conf", "projects.json")
	h := openHarness(t, store)
	cwd := folder(t, "toko")
	h.want(`source=startup model=true`, "start", args{"name": "lama", "cwd": cwd, "model": "sonnet", "permission_mode": "plan"})
	h.want(`status`, "send", args{"name": "toko/lama", "text": "halo"})
	h.want(`gema: halo`, "wait", args{"name": "toko/lama", "timeout_seconds": 10})
	h.want(`status: idle`, "start", args{"name": "kosong", "cwd": cwd})
	p := h.manager.Projects()[0]
	if _, err := h.manager.Start(session.StartOptions{ProjectID: p.ID, Kind: session.Shell}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.manager.CreateProject("tanpa-terminal", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	layout := []session.Row{{Height: 70, Tiles: []session.Tile{{Name: "kosong", Width: 30}, {Name: "lama", Width: 70}}}}
	if err := h.manager.SetLayout(p.ID, layout); err != nil {
		t.Fatal(err)
	}
	h.manager.Shutdown()
	if h.manager.Busy() {
		t.Fatal("masih ada proses setelah Shutdown")
	}
	if _, err := h.manager.Start(session.StartOptions{ProjectID: p.ID}); err == nil {
		t.Fatal("terminal baru diterima setelah Shutdown")
	}

	h = openHarness(t, store)
	all := h.manager.Projects()
	if len(all) != 2 || len(all[0].Terminals) != 3 || all[1].Name != "tanpa-terminal" || h.manager.Busy() {
		t.Fatalf("%+v", all)
	}
	if !reflect.DeepEqual(all[0].Layout, layout) {
		t.Errorf("susunan berubah: %+v", all[0].Layout)
	}
	for _, i := range all[0].Terminals {
		if i.Status != session.Saved || i.Resumable != (i.Name == "lama") {
			t.Errorf("%+v", i)
		}
		if _, err := h.manager.Attach(i.ID); err == nil {
			t.Error("terminal tersimpan bisa disambungkan")
		}
	}
	h.deny("send", args{"name": "toko/lama", "text": "halo"})
	h.want(`status: idle.*source=resume model=false`, "resume", args{"name": "toko/lama"})
	h.deny("resume", args{"name": "toko/lama"})
	h.want(`status: idle.*source=startup`, "resume", args{"name": "toko/kosong"})
	if i, err := h.manager.Open(all[0].Terminals[2].ID); err != nil || i.Status != session.Running {
		t.Fatal(i, err)
	}
}

// Claude menghapus percakapan lama. Terminalnya harus tetap bisa dipakai lagi.
func TestLostConversationStartsOver(t *testing.T) {
	t.Parallel()
	store := filepath.Join(t.TempDir(), "projects.json")
	body := fmt.Sprintf(`{"projects":[{"name":"toko","path":%q,"terminals":[{"kind":"claude","name":"a","cwd":%[1]q,"permissionMode":"manual","conversation":"hilang"}]}]}`, t.TempDir())
	if err := os.WriteFile(store, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	h := openHarness(t, store)
	h.want(`status: ended.*No conversation found`, "resume", args{"name": "toko/a"})
	h.want(`status: idle.*source=startup`, "resume", args{"name": "toko/a"})
}

func TestBrokenStoreIsKept(t *testing.T) {
	t.Parallel()
	store := filepath.Join(t.TempDir(), "projects.json")
	if err := os.WriteFile(store, []byte("{rusak"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := openHarness(t, store)
	if _, err := h.manager.CreateProject("a", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(store + ".rusak"); string(b) != "{rusak" {
		t.Fatal(string(b), err)
	}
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
