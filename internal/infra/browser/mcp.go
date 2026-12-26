package browser

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"foxterm/internal/infra/realpath"
)

// An agent uses a browser through chrome-devtools-mcp, an MCP server that Node.js runs, and that
// connects to the bridge. FoxTerm installs one version of it into its own folder, and only when the user
// asks for it. npm downloads it, and refuses it if it is not the file that this version of FoxTerm was
// made for. No script of a package runs. Node.js and npm are the user's own: FoxTerm installs neither.
//
// A newer version only comes with a newer FoxTerm: check its tools, its options, and the commands that it
// sends to the browser before the pin is moved.

const (
	// MCPName is the name of the server in the AI CLIs.
	MCPName = "foxterm-browser"
	// MCPVersion is the version of chrome-devtools-mcp that agents use.
	MCPVersion = "1.17.0"

	mcpPackage = "chrome-devtools-mcp"
	// mcpIntegrity is the checksum of the package of that version, as the npm registry has published it.
	mcpIntegrity = "sha512-ak40ip3Q5hp9U45Dta4nKM1rmG1PhKO66JoQvR1jCdfqK8m/HWPxEhXC9LZT4VVenAUkNjkfnYCjrisX53rHPg=="
	mcpTarball   = "https://registry.npmjs.org/chrome-devtools-mcp/-/chrome-devtools-mcp-1.17.0.tgz"
	// mcpScript is the program in the package.
	mcpScript = "out/Default/gen/src/bin/chrome-devtools-mcp.js"
	// mcpProject is the name of the npm project that the package is installed into.
	mcpProject = "foxterm-browser-tools"
	// installing starts the name of the folder of an installation that has not finished.
	installing = ".install-"

	nodeNeeded = "Node.js 20.19, 22.12, or 23 or newer"
)

// ErrNoTools means that the user has not downloaded the tools yet.
var ErrNoTools = errors.New("The browser tools are not downloaded yet. Download them in Settings > Browser, then open the session again.")

// MCP is the installation of chrome-devtools-mcp.
type MCP struct {
	folder string
	env    []string
	// avoid returns the folders of the projects. Agents can write there, so a program that PATH finds in
	// one of them is not the Node.js of the user.
	avoid func() []string
	// system are places of Node.js outside of the home folder, which tests replace.
	system []string

	installing sync.Mutex
}

// NewMCP is for an installation in folder, which is one of FoxTerm only. env is the environment of the
// app.
func NewMCP(folder string, env []string, avoid func() []string) *MCP {
	m := &MCP{folder: folder, env: env, avoid: avoid}
	if runtime.GOOS != "windows" {
		m.system = []string{"/usr/local/bin/node", "/opt/homebrew/bin/node", "/usr/bin/node"}
	}
	return m
}

// Node is a Node.js that can run the tools.
type Node struct {
	Path    string
	Version string
}

// Node returns the Node.js of the user. It runs it to ask for its version.
func (m *MCP) Node() (Node, error) {
	newest, best := "", [3]int{}
	for _, path := range m.nodes() {
		version, err := nodeVersion(path, m.env)
		if err != nil {
			continue
		}
		parts := versionParts(version)
		if supportedNode(parts) {
			return Node{Path: path, Version: version}, nil
		}
		if slices.Compare(parts[:], best[:]) > 0 {
			newest, best = version, parts
		}
	}
	if newest != "" {
		return Node{}, fmt.Errorf("The browser tools need %s, and the newest one found is %s. Install a newer one, then open the session again.", nodeNeeded, newest)
	}
	return Node{}, fmt.Errorf("Node.js was not found. Install %s with npm, then open the session again.", nodeNeeded)
}

// nodes returns the programs that may be Node.js, the one of PATH first. An app that was started from
// the desktop often lacks what a terminal adds to PATH, so the usual places follow.
func (m *MCP) nodes() []string {
	home := envValue(m.env, homeVariable())
	name := "node"
	var usual []string
	add := func(base string, parts ...string) {
		if filepath.IsAbs(base) {
			usual = append(usual, filepath.Join(append([]string{base}, parts...)...))
		}
	}
	if runtime.GOOS == "windows" {
		name = "node.exe"
		add(envValue(m.env, "NVM_SYMLINK"), name)
		add(envValue(m.env, "ProgramFiles"), "nodejs", name)
		add(envValue(m.env, "LOCALAPPDATA"), "Volta", "bin", name)
	} else {
		add(home, ".local", "bin", name)
		add(home, ".volta", "bin", name)
		versions := envValue(m.env, "NVM_DIR")
		if versions == "" && home != "" {
			versions = filepath.Join(home, ".nvm")
		}
		if filepath.IsAbs(versions) {
			versions = filepath.Join(versions, "versions", "node")
			entries, _ := os.ReadDir(versions)
			slices.SortFunc(entries, func(a, b os.DirEntry) int {
				x, y := versionParts(a.Name()), versionParts(b.Name())
				return slices.Compare(y[:], x[:])
			})
			for _, e := range entries {
				add(versions, e.Name(), "bin", name)
			}
		}
	}
	usual = append(usual, m.system...)
	var found []string
	for _, path := range append(m.inPath(name), usual...) {
		if st, err := os.Stat(path); err == nil && st.Mode().IsRegular() && !slices.Contains(found, path) {
			found = append(found, path)
		}
	}
	return found
}

// inPath returns the files of a name in the folders of PATH, without the folders of projects.
func (m *MCP) inPath(name string) []string {
	var avoid []string
	if m.avoid != nil {
		avoid = m.avoid()
	}
	var found []string
	for _, folder := range filepath.SplitList(envValue(m.env, "PATH")) {
		// A relative folder depends on where FoxTerm was started.
		if !filepath.IsAbs(folder) || slices.ContainsFunc(avoid, func(p string) bool { return inFolder(folder, p) }) {
			continue
		}
		path := filepath.Join(folder, name)
		if st, err := os.Stat(path); err == nil && st.Mode().IsRegular() {
			found = append(found, path)
		}
	}
	return found
}

func nodeVersion(path string, env []string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "--version")
	cmd.Env = env
	cmd.WaitDelay = time.Second
	hideWindow(cmd)
	out, err := cmd.Output()
	version, ok := strings.CutPrefix(strings.TrimSpace(string(out)), "v")
	if err != nil || !ok || versionParts(version) == ([3]int{}) {
		return "", errors.New("not Node.js")
	}
	return version, nil
}

// versionParts reads "24.15.0" or "v24.15.0". It is zero for anything else.
func versionParts(version string) (parts [3]int) {
	version, _, _ = strings.Cut(strings.TrimPrefix(version, "v"), "-")
	fields := strings.Split(version, ".")
	if len(fields) != 3 {
		return [3]int{}
	}
	for i, f := range fields {
		n, err := strconv.Atoi(f)
		if err != nil || n < 0 {
			return [3]int{}
		}
		parts[i] = n
	}
	return parts
}

// supportedNode is what the package asks for: ^20.19.0 || ^22.12.0 || >=23.
func supportedNode(v [3]int) bool {
	return v[0] == 20 && v[1] >= 19 || v[0] == 22 && v[1] >= 12 || v[0] >= 23
}

func (m *MCP) target() string { return filepath.Join(m.folder, MCPVersion) }

// script returns the program of the installed package, "" if it is not installed.
func (m *MCP) script() string { return scriptIn(m.target()) }

func scriptIn(project string) string {
	root := filepath.Join(project, "node_modules", mcpPackage)
	body, err := os.ReadFile(filepath.Join(root, "package.json"))
	var manifest struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	}
	if err != nil || json.Unmarshal(body, &manifest) != nil || manifest.Name != mcpPackage || manifest.Version != MCPVersion {
		return ""
	}
	script := filepath.Join(root, filepath.FromSlash(mcpScript))
	if st, err := os.Stat(script); err != nil || !st.Mode().IsRegular() {
		return ""
	}
	return script
}

// Installed reports whether the version that this FoxTerm uses has been downloaded.
func (m *MCP) Installed() bool { return m.script() != "" }

// manifests are the files of the npm project. The lock file has the checksum, which "npm ci" compares
// with what it has downloaded, whichever registry the user has set, and fails if it differs.
func manifests(integrity string) (project, lock []byte, err error) {
	dependencies := map[string]string{mcpPackage: MCPVersion}
	project, err = json.MarshalIndent(map[string]any{
		"name": mcpProject, "private": true, "dependencies": dependencies,
	}, "", "  ")
	if err != nil {
		return nil, nil, err
	}
	lock, err = json.MarshalIndent(map[string]any{
		"name": mcpProject, "lockfileVersion": 3, "requires": true,
		"packages": map[string]any{
			"": map[string]any{"name": mcpProject, "dependencies": dependencies},
			"node_modules/" + mcpPackage: map[string]any{
				"version": MCPVersion, "resolved": mcpTarball, "integrity": integrity,
			},
		},
	}, "", "  ")
	return project, lock, err
}

// Install downloads the package with npm. Only the user may ask for it. It does nothing if it is
// installed already.
func (m *MCP) Install(ctx context.Context) error {
	return m.install(ctx, mcpIntegrity)
}

// install is Install with the checksum to expect, which a test changes.
func (m *MCP) install(ctx context.Context, integrity string) error {
	m.installing.Lock()
	defer m.installing.Unlock()
	if m.Installed() {
		return nil
	}
	node, err := m.Node()
	if err != nil {
		return err
	}
	npm, err := m.npm(node)
	if err != nil {
		return err
	}
	if err := makePrivate(m.folder); err != nil {
		return fmt.Errorf("Cannot create the folder for the browser tools: %w", err)
	}
	// In a folder of its own, so that what is half done never counts as installed.
	work, err := os.MkdirTemp(m.folder, installing)
	if err != nil {
		return fmt.Errorf("Cannot create the folder for the browser tools: %w", err)
	}
	defer os.RemoveAll(work)
	project, lock, err := manifests(integrity)
	if err != nil {
		return err
	}
	if err := errors.Join(
		os.WriteFile(filepath.Join(work, "package.json"), project, 0o600),
		os.WriteFile(filepath.Join(work, "package-lock.json"), lock, 0o600),
	); err != nil {
		return fmt.Errorf("Cannot write the files for npm: %w", err)
	}

	cmd := exec.CommandContext(ctx, node.Path, npm, "ci",
		"--ignore-scripts", "--no-audit", "--no-fund", "--no-bin-links", "--no-update-notifier",
		// Whatever the user's own settings of npm say, it installs into this folder.
		"--global=false", "--workspaces=false")
	cmd.Dir = work
	cmd.Env = withPath(m.env, filepath.Dir(node.Path))
	cmd.WaitDelay = 5 * time.Second
	hideWindow(cmd)
	var output tail
	cmd.Stdout, cmd.Stderr = &output, &output
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return errors.New("The download of the browser tools took too long. Check the connection, then try again.")
		}
		return fmt.Errorf("npm could not download the browser tools: %s", cmp.Or(output.String(), err.Error()))
	}
	if scriptIn(work) == "" {
		return errors.New("What npm has downloaded is not the browser tools that FoxTerm expects.")
	}
	// What is there is not complete, or it would count as installed.
	if err := os.RemoveAll(m.target()); err != nil {
		return fmt.Errorf("Cannot replace the old browser tools: %w", err)
	}
	if err := os.Rename(work, m.target()); err != nil {
		return fmt.Errorf("Cannot keep the browser tools: %w", err)
	}
	m.removeOld()
	return nil
}

// removeOld deletes other versions, and what installations that were interrupted have left. No link
// leads it elsewhere.
func (m *MCP) removeOld() {
	root, err := os.OpenRoot(m.folder)
	if err != nil {
		return
	}
	defer root.Close()
	entries, err := os.ReadDir(m.folder)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.Name() != MCPVersion && (strings.HasPrefix(e.Name(), installing) || versionParts(e.Name()) != [3]int{}) {
			_ = root.RemoveAll(e.Name())
		}
	}
}

// npm returns the script of npm, which Node.js runs: on Windows, npm itself is a script for cmd.exe.
func (m *MCP) npm(node Node) (string, error) {
	var folders []string
	folders = append(folders, filepath.Dir(node.Path))
	if real, err := realpath.Resolve(node.Path); err == nil {
		folders = append(folders, filepath.Dir(real))
	}
	var scripts []string
	for _, folder := range folders {
		scripts = append(scripts,
			filepath.Join(folder, "..", "lib", "node_modules", "npm", "bin", "npm-cli.js"),
			filepath.Join(folder, "node_modules", "npm", "bin", "npm-cli.js"))
	}
	// Some systems install npm apart from Node.js.
	name := "npm"
	if runtime.GOOS == "windows" {
		name = "npm.cmd"
	}
	for _, path := range m.inPath(name) {
		if runtime.GOOS == "windows" {
			scripts = append(scripts, filepath.Join(filepath.Dir(path), "node_modules", "npm", "bin", "npm-cli.js"))
		} else if real, err := realpath.Resolve(path); err == nil && strings.HasSuffix(real, ".js") {
			scripts = append(scripts, real)
		}
	}
	for _, script := range scripts {
		if st, err := os.Stat(script); err == nil && st.Mode().IsRegular() {
			return script, nil
		}
	}
	return "", errors.New("npm was not found. Install it, then try again.")
}

// Runner is what runs the tools.
type Runner struct {
	node, script string
}

// Runner returns it, or why there is none: ErrNoTools, or what is wrong with Node.js.
func (m *MCP) Runner() (Runner, error) {
	script := m.script()
	if script == "" {
		return Runner{}, ErrNoTools
	}
	node, err := m.Node()
	if err != nil {
		return Runner{}, err
	}
	return Runner{node: node.Path, script: script}, nil
}

// Command is how an AI CLI runs the tools for one session: self, the program of FoxTerm, starts them
// behind its guard (see proxy.go), and they are never given to the CLI without it. Nothing in the command
// is secret: the token is in the configuration file, which only the path of is given.
func (r Runner) Command(self string, s *Session) (command string, args []string, env map[string]string) {
	return self, []string{ProxyCommand, s.Temp(), r.node, r.script, "--config=" + s.Config()}, serverEnv(s.Temp())
}

// Dir is the private folder of the session, which is deleted with it.
func (s *Session) Dir() string { return s.dir }

// tail keeps the end of what a program writes, for a message about why it failed.
type tail struct{ b []byte }

const tailSize = 600

func (t *tail) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if len(t.b) > tailSize {
		t.b = append(t.b[:0], t.b[len(t.b)-tailSize:]...)
	}
	return len(p), nil
}

func (t *tail) String() string { return strings.TrimSpace(string(bytes.ToValidUTF8(t.b, nil))) }

// envValue returns the value of a variable, or "" if it is not set. The last one counts, as in os/exec.
// Windows ignores the case of the names.
func envValue(env []string, name string) (value string) {
	for _, kv := range env {
		if n, v, ok := strings.Cut(kv, "="); ok && (n == name || runtime.GOOS == "windows" && strings.EqualFold(n, name)) {
			value = v
		}
	}
	return value
}

// withPath is env with folder first in PATH.
func withPath(env []string, folder string) []string {
	path := folder
	if old := envValue(env, "PATH"); old != "" {
		path += string(filepath.ListSeparator) + old
	}
	return append(slices.Clone(env), "PATH="+path)
}

func homeVariable() string {
	if runtime.GOOS == "windows" {
		return "USERPROFILE"
	}
	return "HOME"
}
