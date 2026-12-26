package session

import (
	"cmp"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
)

// MCPServer is the MCP server of the browser, which FoxTerm adds to a session of an AI CLI that the user
// allows to use a browser. Its tools run without asking the user. A session without it is not told of it
// at all. This package does not know how the browser works: Config.Browser does.
type MCPServer struct {
	// Name is the name of the server in the CLI. The user is not likely to have a server with it, which
	// Codex would merge with this one.
	Name    string
	Command string
	Args    []string
	Env     map[string]string
	// Tools are the names of its tools. Claude Code is allowed to run each by its name rather than the
	// whole server, so that the rules cannot cover anything else, however it reads a name with "__" in
	// it, such as that of a server of the user that begins like this one.
	Tools []string
	// Folder is private to the session, for the file that Claude Code reads the server from.
	Folder string
	// Close takes back what the server was given. It is called when the program of the session has ended.
	Close func()
}

// claudeMCPFile is the file for --mcp-config, in the folder of the server.
const claudeMCPFile = "claude-mcp.json"

// claudeConfig writes what --mcp-config reads, and returns the path of the file.
func (s *MCPServer) claudeConfig() (string, error) {
	body, err := json.Marshal(map[string]any{"mcpServers": map[string]any{s.Name: map[string]any{
		"command": s.Command, "args": s.Args, "env": s.Env,
	}}})
	if err != nil {
		return "", err
	}
	path := filepath.Join(s.Folder, claudeMCPFile)
	if err := WriteFile(path, body); err != nil {
		return "", fmt.Errorf("Cannot write the configuration of the browser for the session: %w", err)
	}
	return path, nil
}

// codexOptions are the options of Codex for the server. Each value is TOML, of which the strings and
// arrays of JSON are a part. "approve" runs its tools without asking. A server of the user that has
// another name keeps asking, and so does what the user has turned off or set to ask.
func (s *MCPServer) codexOptions() ([]string, error) {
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

// preparedBrowser is the answer of Config.Browser for a terminal that is about to be opened.
type preparedBrowser struct {
	// info is what was asked about.
	info Info
	// server is nil once a terminal has taken it, or if the terminal gets none.
	server *MCPServer
	// problem says why a terminal that is allowed a browser gets none.
	problem string
}

// fits reports whether the answer is for the terminal that is being opened. The project can have got
// another folder, or be gone, since it was asked about.
func (b *preparedBrowser) fits(p *project, t spec) bool {
	return b != nil && t.Origin == nil && b.info.ProjectID == p.id && b.info.Kind == t.Kind && b.info.Cwd == t.Cwd
}

// discard closes a server that no terminal has taken.
func (b *preparedBrowser) discard() {
	if b != nil && b.server != nil && b.server.Close != nil {
		b.server.Close()
	}
}

// askBrowser asks Config.Browser about a terminal. Manager.mu must not be held, because the one that
// is asked takes it. Sessions that agents on other computers opened never get a browser.
func (m *Manager) askBrowser(i Info) *preparedBrowser {
	if m.cfg.Browser == nil || i.Origin != nil || !i.Kind.IsAgent() {
		return nil
	}
	// The ID of the terminal that is about to be opened.
	i.ID = rand.Text()
	server, err := m.cfg.Browser(i)
	b := &preparedBrowser{info: i, server: server}
	if err != nil {
		b.problem = err.Error()
	}
	return b
}

// browserForStart is askBrowser for a new terminal. One that opens its project too gets none, because
// nobody can have allowed that project yet, also if all projects are allowed: the next time it opens,
// it does.
func (m *Manager) browserForStart(o StartOptions) *preparedBrowser {
	if m.cfg.Browser == nil {
		return nil
	}
	m.mu.Lock()
	i, ok := m.previewLocked(o)
	m.mu.Unlock()
	if !ok {
		return nil
	}
	return m.askBrowser(i)
}

// previewLocked is what createLocked is going to open in a project that exists.
func (m *Manager) previewLocked(o StartOptions) (Info, bool) {
	var p *project
	if o.ProjectID != "" {
		if i := slices.IndexFunc(m.projects, func(p *project) bool { return p.id == o.ProjectID }); i >= 0 {
			p = m.projects[i]
		}
	} else {
		p, _ = m.projectForLocked(o.Cwd) // createLocked reports the error
	}
	if p == nil {
		return Info{}, false
	}
	o.Kind = cmp.Or(o.Kind, Claude)
	if o.Name == "" {
		o.Name = freeName(string(o.Kind), func(name string) bool { return m.terminalLocked(p, name) != nil })
	} else if m.terminalLocked(p, o.Name) != nil {
		return Info{}, false
	}
	return Info{ProjectID: p.id, Project: p.name, Kind: o.Kind, Name: o.Name, Cwd: cmp.Or(o.Cwd, p.path)}, true
}
