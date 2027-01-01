package agentcli

import (
	"path/filepath"
	"runtime"

	"github.com/BurntSushi/toml"

	"foxterm/internal/infra/procenv"
)

// The tool that agents in sessions write to each other and to bots with, and the name of the MCP server of FoxTerm in the
// configuration of the user. It may run without the question of the CLI, because nobody may be there to answer a bot. FoxTerm
// still asks about messages between sessions, if the user wants that.
const (
	ownServer   = "foxterm"
	sendMessage = "send_message"
)

// codexAllowsMessages reports whether Codex can be told to let sendMessage run without asking. Without the server in the
// configuration of the user, Codex would not start with an option for it. What the user has chosen for the server stays.
func codexAllowsMessages(env []string) bool {
	env = procenv.ChildEnv(env)
	home := procenv.Lookup(env, "CODEX_HOME")
	if home == "" {
		name := "HOME"
		if runtime.GOOS == "windows" {
			name = "USERPROFILE"
		}
		user := procenv.Lookup(env, name)
		if user == "" {
			return false
		}
		home = filepath.Join(user, ".codex")
	}
	var c struct {
		Servers map[string]struct {
			Command, URL string
			Mode         string `toml:"default_tools_approval_mode"`
			Tools        map[string]struct {
				Mode string `toml:"approval_mode"`
			}
		} `toml:"mcp_servers"`
	}
	if _, err := toml.DecodeFile(filepath.Join(home, "config.toml"), &c); err != nil {
		return false
	}
	s := c.Servers[ownServer]
	return (s.Command != "" || s.URL != "") && s.Mode == "" && s.Tools[sendMessage].Mode == ""
}
