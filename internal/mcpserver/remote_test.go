package mcpserver

import (
	"os/exec"
	"strings"
	"testing"
)

// An agent that could turn remote access on, approve a device, or use the terminals of another
// computer could answer its own permission dialogs. So the code that agents reach must not even know
// about any of that.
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
	for _, op := range []string{"remote", "remote-access", "settings", "save", "set", "add-device", "approve", "approve-device", "enroll", "confirm", "input", "connect"} {
		if code, body := post(t, socket, op, []byte(`{"id":"x","remoteAccess":true}`)); code != 404 {
			t.Errorf("%s: %d %s", op, code, body)
		}
	}
	tools, err := newHarness(t).mcp.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		text := strings.ToLower(tool.Name + " " + tool.Description)
		for _, word := range []string{"remote", "device", "approve"} {
			if strings.Contains(text, word) {
				t.Errorf("%s: %s", tool.Name, tool.Description)
			}
		}
	}
}
