package mcpserver

import (
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// An agent that could turn remote access on, approve a device, or use the terminals of another
// computer like its user could answer its own permission dialogs. So the code that agents reach must
// not even know about any of that. It only knows package delegate, for the sessions that agents opened
// on another computer.
func TestAgentsCannotReachRemoteAccess(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".", "../control").CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if !strings.Contains(string(out), "foxterm/internal/session") {
		t.Fatalf("unexpected list: %s", out)
	}
	for pkg := range strings.Lines(string(out)) {
		if pkg = strings.TrimSpace(pkg); strings.HasPrefix(pkg, "foxterm/internal/remote") || pkg == "foxterm/internal/settings" {
			t.Errorf("MCP or the control socket uses %s", pkg)
		}
	}
}

func TestNoOperationForRemoteAccess(t *testing.T) {
	_, socket, _ := compatApp(t, testHook(t))
	h := newRemoteHarness(t, &computers{})
	for _, socket := range []string{socket, h.socket} {
		for _, op := range []string{"remote", "remote-access", "settings", "save", "set", "add-device", "approve", "approve-device", "enroll", "confirm", "input", "connect",
			"set-agents", "remote-agents", "remote-confirm", "remote-answer", "remote-input", "remote-key", "remote-add", "remote-approve", "remote-connect", "remote-projects"} {
			if code, body := post(t, socket, op, []byte(`{"id":"x","remoteAccess":true}`)); code != 404 {
				t.Errorf("%s: %d %s", op, code, body)
			}
		}
	}

	names := func(s *mcp.ClientSession) (local, remote []string) {
		t.Helper()
		tools, err := s.ListTools(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, tool := range tools.Tools {
			text := strings.ToLower(tool.Name + " " + tool.Description)
			if strings.HasPrefix(tool.Name, "remote_") {
				remote = append(remote, tool.Name)
			} else {
				local = append(local, tool.Name)
				if strings.Contains(text, "remote") {
					t.Errorf("%s: %s", tool.Name, tool.Description)
				}
			}
			for _, word := range []string{"device", "approve", "pair"} {
				if strings.Contains(text, word) {
					t.Errorf("%s: %s", tool.Name, tool.Description)
				}
			}
		}
		slices.Sort(remote)
		return local, remote
	}
	local, none := names(connect(t, h.client, false))
	if len(none) > 0 {
		t.Errorf("without another computer, there is %q", none)
	}
	same, remote := names(h.mcp)
	if !slices.Equal(local, same) || len(local) == 0 {
		t.Errorf("%q and %q", local, same)
	}
	want := []string{"remote_list", "remote_prompt", "remote_read", "remote_send", "remote_start", "remote_stop", "remote_wait"}
	if !slices.Equal(remote, want) {
		t.Errorf("%q", remote)
	}
	// Sessions of FoxTerm have no tools at all.
	if local, remote := names(connectTo(t, h.client, true, true)); len(local)+len(remote) > 0 {
		t.Errorf("a session has %q %q", local, remote)
	}
}
