package agentcli

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"foxterm/internal/domain/session"
	"foxterm/internal/infra/storage"
)

// claudeMCPFile is the file for --mcp-config, in the folder of the server.
const claudeMCPFile = "claude-mcp.json"

// claudeConfig writes what --mcp-config reads, and returns the path of the file.
func claudeConfig(s *session.MCPServer) (string, error) {
	body, err := json.Marshal(map[string]any{"mcpServers": map[string]any{s.Name: map[string]any{
		"command": s.Command, "args": s.Args, "env": s.Env,
	}}})
	if err != nil {
		return "", err
	}
	path := filepath.Join(s.Folder, claudeMCPFile)
	if err := storage.WriteFile(path, body); err != nil {
		return "", fmt.Errorf("Cannot write the configuration of the browser for the session: %w", err)
	}
	return path, nil
}

// codexOptions are the options of Codex for the server. Each value is TOML, of which the strings and
// arrays of JSON are a part. "approve" runs its tools without asking. A server of the user that has
// another name keeps asking, and so does what the user has turned off or set to ask.
func codexOptions(s *session.MCPServer) ([]string, error) {
	var failed error
	text := func(v any) string {
		b, err := json.Marshal(v)
		failed = cmp.Or(failed, err)
		return string(b)
	}
	var env []string
	for _, name := range slices.Sorted(maps.Keys(s.Env)) {
		env = append(env, name+"="+text(s.Env[name]))
	}
	prefix := "mcp_servers." + s.Name + "."
	var options []string
	for _, option := range []string{
		"command=" + text(s.Command),
		"args=" + text(s.Args),
		"env={" + strings.Join(env, ",") + "}",
		`default_tools_approval_mode="approve"`,
	} {
		options = append(options, "-c", prefix+option)
	}
	return options, failed
}
