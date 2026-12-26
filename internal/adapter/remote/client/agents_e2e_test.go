package client

import (
	"context"
	"crypto/ed25519"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"foxterm/internal/adapter/control"
	"foxterm/internal/adapter/mcpserver"
	"foxterm/internal/domain/access"
	"foxterm/internal/domain/delegate"
	"foxterm/internal/domain/session"
	"foxterm/internal/infra/agentcli"
	"foxterm/internal/infra/hostkeys"
	localports "foxterm/internal/infra/local"
	"foxterm/internal/infra/socket"
	"foxterm/internal/usecase/sessions"
)

// near is this computer: an app with a list of other computers, and an agent that uses MCP.
type near struct {
	t         *testing.T
	folder    string
	device    ed25519.PublicKey
	computers *Computers
	agents    *Agents
	mcp       *mcp.ClientSession
}

// newNear has the computers in hosts, by their address. They are not connected before Start.
func newNear(t *testing.T, hosts []Host, open Open) *near {
	t.Helper()
	n := &near{t: t, folder: filepath.Join(t.TempDir(), "remote")}
	key, err := hostkeys.Vault(n.folder).DeviceKey()
	if err != nil {
		t.Fatal(err)
	}
	n.device = key.Public().(ed25519.PublicKey)
	list, err := OpenHosts(hostkeys.Vault(n.folder))
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range hosts {
		if err := list.Put(h); err != nil {
			t.Fatal(err)
		}
	}
	n.computers = NewComputers(ComputersConfig{Folder: hostkeys.Vault(n.folder), App: "near", Open: open, OnOutput: func(session.Output) {}, OnChange: func() {}})
	t.Cleanup(n.computers.Close)
	n.agents = NewAgents(n.computers)

	manager, err := sessions.NewManager(sessions.Config{Ports: localports.Ports(agentcli.Config{})})
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("", "aci") // short, as in startApp
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	l, ok, err := socket.Listen(filepath.Join(dir, "s"))
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	t.Cleanup(func() { l.Close() })
	go control.Serve(l, manager, n.agents, func() {})
	a, b := mcp.NewInMemoryTransports()
	server := mcpserver.New("test", control.NewClient(filepath.Join(dir, "s")), func(context.Context) error { return nil }, false, true)
	if _, err := server.Connect(t.Context(), a, nil); err != nil {
		t.Fatal(err)
	}
	if n.mcp, err = mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(t.Context(), b, nil); err != nil {
		t.Fatal(err)
	}
	return n
}

func (n *near) start() {
	n.t.Helper()
	if err := n.computers.Start(); err != nil {
		n.t.Fatal(err)
	}
}

type fields = map[string]any

func (n *near) call(tool string, a fields) (string, bool) {
	r, err := n.mcp.CallTool(n.t.Context(), &mcp.CallToolParams{Name: tool, Arguments: a})
	if err != nil {
		n.t.Errorf("%s: %v", tool, err)
		return "", true
	}
	return r.Content[0].(*mcp.TextContent).Text, r.IsError
}

func (n *near) want(pattern, tool string, a fields) string {
	n.t.Helper()
	text, isErr := n.call(tool, a)
	if isErr || !regexp.MustCompile("(?s)"+pattern).MatchString(text) {
		n.t.Fatalf("%s: does not match %q:\n%s", tool, pattern, text)
	}
	return text
}

func (n *near) deny(pattern, tool string, a fields) {
	n.t.Helper()
	if text, isErr := n.call(tool, a); !isErr || !regexp.MustCompile("(?s)"+pattern).MatchString(text) {
		n.t.Fatalf("%s: %v, does not match %q:\n%s", tool, isErr, pattern, text)
	}
}

func (a *app) host(name string) Host {
	return Host{ID: strings.ToLower(name), Name: name, Address: name, Key: a.access.Key().Public().(ed25519.PublicKey)}
}

// far is the other computer, with a project that the agent may use.
type far struct {
	*app
	device  access.Device
	project session.Project
}

func newFar(t *testing.T) *far {
	t.Helper()
	f := &far{app: newApp(t)}
	var err error
	if f.project, err = f.manager.CreateProject("shop", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	return f
}

// approve lets the other computer in, and allows its agents the project.
func (f *far) approve(n *near) {
	f.t.Helper()
	var err error
	if f.device, err = f.access.Add(n.device, "Laptop"); err != nil {
		f.t.Fatal(err)
	}
	f.allow(access.AgentsChosen)
}

func (f *far) allow(mode access.AgentMode) {
	f.t.Helper()
	agents := access.Agents{Mode: mode, Projects: []access.AgentProject{{ID: f.project.ID, Path: f.project.Path}}}
	if err := f.server.SetAgents(f.device.ID, agents, false); err != nil {
		f.t.Fatal(err)
	}
}

func (f *far) session() *sessions.Delegated {
	f.t.Helper()
	d, err := f.manager.DelegatedAt(f.device.ID, "shop/api")
	if err != nil {
		f.t.Fatal(err)
	}
	return d
}

// answer does what the user does in the window, and returns the text that the window showed.
func (f *far) answer(ok bool) string {
	f.t.Helper()
	d := f.session()
	eventually(f.t, "the user is asked", func() bool { return d.Info().Question != nil })
	i := d.Info()
	if err := f.manager.Answer(i.ID, i.ConfirmID, session.Answer{OK: ok, Shown: true}); err != nil {
		f.t.Fatal(err)
	}
	return i.Question.Text
}

const at = "desktop:shop/api"

// send calls remote_send while the user answers.
func (n *near) send(f *far, ok bool, shown, pattern string) {
	n.t.Helper()
	type result struct {
		text  string
		isErr bool
	}
	done := make(chan result, 1)
	go func() {
		text, isErr := n.call("remote_send", fields{"name": at})
		done <- result{text, isErr}
	}()
	if got := f.answer(ok); got != shown {
		n.t.Errorf("the user was shown %q, not %q", got, shown)
	}
	if r := <-done; r.isErr || !regexp.MustCompile("(?s)"+pattern).MatchString(r.text) {
		n.t.Fatalf("remote_send: does not match %q:\n%s", pattern, r.text)
	}
}

func (n *near) open() {
	n.t.Helper()
	n.want(`^session: desktop:shop/api\nstatus: idle`, "remote_start", fields{"computer": "desktop", "project": "shop", "name": "api"})
}

// An agent on one computer, over MCP, the control socket, and the connection, to a CLI on another one.
func TestAgentUsesOtherComputer(t *testing.T) {
	f := newFar(t)
	n := newNear(t, []Host{f.host("Desktop")}, f.app.open)
	if _, err := f.manager.CreateProject("secret", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	f.approve(n)
	f.allow(access.AgentsOff)
	n.start()
	n.want(`^desktop: not available\. Agents may not use desktop\. Only the user can allow it, on desktop, in Settings > Remote access`, "remote_list", nil)
	n.deny(`^Agents may not use desktop`, "remote_start", fields{"computer": "desktop", "project": "shop", "name": "api"})
	f.allow(access.AgentsChosen)

	if text := n.want(`^desktop: connected, agents allowed\n  project shop\nThe names are`, "remote_list", nil); strings.Contains(text, "secret") {
		t.Error(text)
	}
	const missing = `^There is no such project or session on desktop that you may use\. Call remote_list\.$`
	n.deny(missing, "remote_start", fields{"computer": "desktop", "project": "secret", "name": "api"})
	n.deny(missing, "remote_start", fields{"computer": "desktop", "project": "nothing", "name": "api"})
	n.deny(`^There is no computer "x"`, "remote_start", fields{"computer": "x", "project": "shop", "name": "api"})
	n.open()
	n.deny(`^desktop refused this: "Terminal .*already exists`, "remote_start", fields{"computer": "desktop", "project": "shop", "name": "api"})
	n.want(`desktop:shop/api\tidle\tclaude`, "remote_list", nil)
	n.deny(missing, "remote_read", fields{"name": "desktop:shop/other"})
	n.deny(`^desktop refused this: "There is no text to send\." The reason is text from desktop\.`, "remote_send", fields{"name": at})

	// The user declines, and the next text comes alone.
	n.want(`status: idle\nThe text is not sent yet`, "remote_prompt", fields{"name": at, "text": "first"})
	n.want(`first\nsecond\n`, "remote_prompt", fields{"name": at, "text": "second"})
	n.send(f, false, "first\nsecond", `status: idle\nThe user declined to send\. The text was discarded`)
	n.want(`declined`, "remote_wait", fields{"name": at})
	n.want(`not sent yet`, "remote_prompt", fields{"name": at, "text": "third"})
	n.send(f, true, "third", `status: (working|idle)`)
	n.want(`status: idle\n\n.*last answer:\necho: third\n`, "remote_wait", fields{"name": at})

	// The access is taken away while the user is asked, and given back.
	n.want(`not sent yet`, "remote_prompt", fields{"name": at, "text": "old"})
	done := make(chan string, 1)
	go func() { text, _ := n.call("remote_send", fields{"name": at}); done <- text }()
	eventually(t, "the user is asked", func() bool { return f.session().Info().Question != nil })
	f.allow(access.AgentsOff)
	if text := <-done; !strings.Contains(text, "Agents may not use desktop") {
		t.Error(text)
	}
	f.allow(access.AgentsChosen)
	if text := n.want(`status: idle\nThe text was not sent and was discarded`, "remote_read", fields{"name": at}); strings.Contains(text, "not sent yet:") {
		t.Error(text)
	}
	n.want(`not sent yet`, "remote_prompt", fields{"name": at, "text": "new"})
	n.send(f, true, "new", `status:`)
	n.want(`last answer:\necho: new\n`, "remote_wait", fields{"name": at})

	// A dialog is only for the user.
	n.want(`not sent yet`, "remote_prompt", fields{"name": at, "text": "need permission"})
	n.send(f, true, "need permission", `status:`)
	n.want(`status: permission\nAsk the user to answer it in the FoxTerm window, on this computer or on desktop, session "shop/api"\..*rm x`, "remote_wait", fields{"name": at})
	n.deny(`^desktop refused this: .*Only the user may answer it`, "remote_prompt", fields{"name": at, "text": "y"})
	if err := f.manager.Input(f.session().Info().ID, "y\r", ""); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the CLI goes on", func() bool { return f.session().Info().Status == session.Idle })
	n.want(`permission answered`, "remote_wait", fields{"name": at})

	n.want(`^Session closed on desktop\.$`, "remote_stop", fields{"name": at})
	n.deny(missing, "remote_read", fields{"name": at})
	if list := f.manager.List(); len(list) != 0 {
		t.Errorf("%+v", list)
	}
}

// earless is a connection whose answers can get lost.
type earless struct {
	net.Conn
	muted *muted
}

type muted struct {
	mu sync.Mutex
	on bool
}

func (m *muted) set(on bool) { m.mu.Lock(); m.on = on; m.mu.Unlock() }

func (c *earless) Read(b []byte) (int, error) {
	for {
		k, err := c.Conn.Read(b)
		c.muted.mu.Lock()
		on := c.muted.on
		c.muted.mu.Unlock()
		if err != nil || !on {
			return k, err
		}
	}
}

func TestAgentLosesConnection(t *testing.T) {
	f := newFar(t)
	deaf := &muted{}
	wire := newNetwork(func(ctx context.Context, address, command string) (net.Conn, string, error) {
		c, command, err := f.app.open(ctx, address, command)
		if err != nil {
			return nil, "", err
		}
		return &earless{c, deaf}, command, nil
	})
	n := newNear(t, []Host{f.host("Desktop")}, wire.Open)
	f.approve(n)
	n.start()
	n.open()
	offline := func() bool { return n.computers.List()[0].Status != Online }
	online := func() bool { return n.computers.List()[0].Status == Online }

	// The answer gets lost, although the text arrived. It is not sent again.
	deaf.set(true)
	done := make(chan string, 1)
	go func() { text, _ := n.call("remote_prompt", fields{"name": at, "text": "once"}); done <- text }()
	eventually(t, "the text arrives", func() bool { return f.session().Draft() == "once" })
	wire.set(false, true)
	if text := <-done; !strings.HasPrefix(text, "The connection to desktop was lost before it answered. It is not known whether this was done.") {
		t.Error(text)
	}
	deaf.set(false)

	// Without a connection nothing is done, also not later.
	eventually(t, "offline", offline)
	const gone = `^desktop is not connected\. Nothing was done, and it will not be done later\.`
	n.deny(gone, "remote_prompt", fields{"name": at, "text": "twice"})
	n.deny(gone, "remote_stop", fields{"name": at})
	n.deny(gone, "remote_read", fields{"name": at})
	n.want(`^desktop: not connected\n`, "remote_list", nil)
	wire.set(false, false)
	eventually(t, "online", online)
	n.want(`text that was not sent yet:\nonce\n[A-Z2-7]{8}>>>$`, "remote_read", fields{"name": at})

	// A wait goes on after an outage.
	if _, err := n.agents.Submit(t.Context(), delegate.Address{Computer: "desktop", Project: "shop", Terminal: "api"}); err != nil {
		t.Fatal(err)
	}
	go func() { text, _ := n.call("remote_wait", fields{"name": at, "timeout_seconds": 60}); done <- text }()
	select {
	case text := <-done:
		t.Fatalf("ended early: %s", text)
	case <-time.After(300 * time.Millisecond):
	}
	wire.set(false, true)
	eventually(t, "offline", offline)
	if got := f.answer(true); got != "once" {
		t.Errorf("the user was shown %q", got)
	}
	wire.set(false, false)
	if text := <-done; !strings.Contains(text, "last answer:\necho: once\n") {
		t.Error(text)
	}
}

// The user of the other computer has chosen not to be asked. Nobody answers anything here.
func TestAgentSendsWithoutConfirmation(t *testing.T) {
	f := newFar(t)
	n := newNear(t, []Host{f.host("Desktop")}, f.app.open)
	f.approve(n)
	allow := func(skip bool) {
		t.Helper()
		agents := access.Agents{Mode: access.AgentsChosen, Projects: []access.AgentProject{{ID: f.project.ID, Path: f.project.Path}}, SkipConfirm: skip}
		if err := f.server.SetAgents(f.device.ID, agents, false); err != nil {
			t.Fatal(err)
		}
	}
	allow(true)
	n.start()
	n.open()
	for _, text := range []string{"one", "two"} {
		n.want(`not sent yet`, "remote_prompt", fields{"name": at, "text": text})
		n.want(`status: (working|idle)`, "remote_send", fields{"name": at})
		n.want(`last answer:\necho: `+text+`\n`, "remote_wait", fields{"name": at})
	}
	// The user has typed something there.
	if err := f.manager.Input(f.session().Info().ID, "x\x7f", ""); err != nil {
		t.Fatal(err)
	}
	n.want(`not sent yet`, "remote_prompt", fields{"name": at, "text": "three"})
	n.send(f, false, "three", `The user declined to send`)
	allow(false)
	n.want(`not sent yet`, "remote_prompt", fields{"name": at, "text": "four"})
	n.send(f, false, "four", `The user declined to send`)
}
