package agentcli

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"foxterm/internal/domain/session"
)

func TestCodexMessages(t *testing.T) {
	const option = `mcp_servers.foxterm.tools.send_message.approval_mode="approve"`
	const server = "[mcp_servers.foxterm]\ncommand = \"/foxterm\"\nargs = [\"mcp\"]\n"
	for name, c := range map[string]struct {
		config string
		want   bool
	}{
		"server":         {"model = \"m\"\n" + server, true},
		"inline":         {`mcp_servers = { foxterm = { command = "/foxterm" } }`, true},
		"another tool":   {server + "[mcp_servers.foxterm.tools.run]\napproval_mode = \"prompt\"\n", true},
		"no server":      {"[mcp_servers.other]\ncommand = \"/x\"\n", false}, // Codex would not start
		"only options":   {"[mcp_servers.foxterm]\nenabled = true\n", false},
		"asks for it":    {server + "[mcp_servers.foxterm.tools.send_message]\napproval_mode = \"prompt\"\n", false},
		"asks for all":   {server + "default_tools_approval_mode = \"prompt\"\n", false},
		"cannot be read": {server + "[", false},
		"empty":          {"", false},
	} {
		home := t.TempDir()
		if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(c.config), 0o600); err != nil {
			t.Fatal(err)
		}
		for _, conversation := range []string{"", "c"} {
			_, args, _, err := codexCommand(Config{Hook: []string{"/app"}, Env: []string{"CODEX_HOME=" + home}}, session.Options{}, session.Launch{Conversation: conversation})
			if err != nil {
				t.Fatal(err)
			}
			i := slices.Index(args, option)
			if (i > 0 && args[i-1] == "-c") != c.want {
				t.Errorf("%s: %q", name, args)
			}
		}
	}
	if codexAllowsMessages(nil) || codexAllowsMessages([]string{"CODEX_HOME=" + t.TempDir()}) {
		t.Error("there is no configuration")
	}
}
