//go:build !windows

package browser

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// fakeNode makes a program that stands in for Node.js of a version. Running npm with it, it writes its
// arguments and folder to log, then does what ci says, in the folder of the installation.
func fakeNode(t *testing.T, path, version, log, ci string) {
	t.Helper()
	script := "#!/bin/sh\nif [ \"$1\" = --version ]; then echo v" + version + "; exit; fi\n" +
		"{ pwd; printf '%s\\n' \"$@\"; echo \"PATH=$PATH\"; } > '" + log + "'\n" + ci + "\n"
	writeFile(t, path, script, 0o700)
}

func writeFile(t *testing.T, path, body string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
}

// installs is what a fake npm does to install the package of a version.
func installs(version string) string {
	root := "node_modules/chrome-devtools-mcp"
	return "mkdir -p " + root + "/" + filepath.Dir(mcpScript) + " && echo '{\"name\":\"chrome-devtools-mcp\",\"version\":\"" + version +
		"\"}' > " + root + "/package.json && : > " + root + "/" + mcpScript
}

type toolsFixture struct {
	mcp                 *MCP
	home, bin, log, dir string
}

// newTools has nothing but the Node.js that a test makes.
func newTools(t *testing.T, avoid ...string) toolsFixture {
	t.Helper()
	base := t.TempDir()
	f := toolsFixture{home: filepath.Join(base, "home"), bin: filepath.Join(base, "node", "bin"), log: filepath.Join(base, "log"), dir: filepath.Join(base, "data", "tools")}
	writeFile(t, filepath.Join(base, "node", "lib", "node_modules", "npm", "bin", "npm-cli.js"), "", 0o600)
	f.mcp = NewMCP(f.dir, []string{"HOME=" + f.home, "PATH=" + f.bin + ":/bin:/usr/bin"}, func() []string { return avoid })
	f.mcp.system = nil
	return f
}

// without keeps a Node.js of this computer in /bin or /usr/bin out of a test.
func (f toolsFixture) without() toolsFixture {
	f.mcp.env = []string{"HOME=" + f.home, "PATH=" + f.bin}
	return f
}

func TestFindNode(t *testing.T) {
	f := newTools(t).without()
	if _, err := f.mcp.Node(); err == nil || !strings.Contains(err.Error(), "Node.js was not found") {
		t.Error(err)
	}
	// An old one is named, so that the user knows what to do.
	fakeNode(t, filepath.Join(f.bin, "node"), "20.18.9", f.log, "")
	fakeNode(t, filepath.Join(f.home, ".nvm", "versions", "node", "v18.0.0", "bin", "node"), "18.0.0", f.log, "")
	if _, err := f.mcp.Node(); err == nil || !strings.Contains(err.Error(), "newest one found is 20.18.9") {
		t.Error(err)
	}
	// An app of the desktop has no nvm in PATH. The newest version of it counts.
	for _, v := range []string{"9.0.0", "22.12.0", "24.15.0"} {
		fakeNode(t, filepath.Join(f.home, ".nvm", "versions", "node", "v"+v, "bin", "node"), v, f.log, "")
	}
	got, err := f.mcp.Node()
	if err != nil || got.Version != "24.15.0" || !strings.Contains(got.Path, "v24.15.0") {
		t.Errorf("%+v %v", got, err)
	}
	// The one of PATH comes first.
	fakeNode(t, filepath.Join(f.bin, "node"), "22.12.0", f.log, "")
	if got, err := f.mcp.Node(); err != nil || got.Path != filepath.Join(f.bin, "node") {
		t.Errorf("%+v %v", got, err)
	}
	// But not from the folder of a project, where agents write.
	f.mcp.avoid = func() []string { return []string{filepath.Dir(f.bin)} }
	if got, err := f.mcp.Node(); err != nil || got.Version != "24.15.0" {
		t.Errorf("%+v %v", got, err)
	}
}

func TestInstallTools(t *testing.T) {
	f := newTools(t)
	node := filepath.Join(f.bin, "node")
	ctx := context.Background()

	if _, err := f.mcp.Runner(); !errors.Is(err, ErrNoTools) {
		t.Error(err)
	}
	// Looking for them downloads nothing.
	fakeNode(t, node, "24.15.0", f.log, installs(MCPVersion))
	if f.mcp.Installed() {
		t.Fatal("installed")
	}
	if _, err := os.Stat(f.log); err == nil {
		t.Fatal("npm ran before the user asked")
	}

	// What fails, or brings something else, is not installed, and nothing of it stays.
	for ci, want := range map[string]string{
		"echo 'npm error code EINTEGRITY' >&2; exit 1": "EINTEGRITY",
		installs("9.9.9"):                   "not the browser tools",
		"exit 0":                            "not the browser tools",
		installs(MCPVersion) + " && exit 1": "npm could not download",
	} {
		fakeNode(t, node, "24.15.0", f.log, ci)
		if err := f.mcp.Install(ctx); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", ci, err)
		}
		if f.mcp.Installed() {
			t.Errorf("%s: installed", ci)
		}
		if entries, err := os.ReadDir(f.dir); err != nil || len(entries) != 0 {
			t.Errorf("%s: left %v %v", ci, entries, err)
		}
	}

	// An older version and a half installation go.
	writeFile(t, filepath.Join(f.dir, "1.0.0", "old"), "", 0o600)
	writeFile(t, filepath.Join(f.dir, ".install-123", "half"), "", 0o600)
	writeFile(t, filepath.Join(f.dir, "keep"), "", 0o600)
	fakeNode(t, node, "24.15.0", f.log, installs(MCPVersion)+" && cp package.json package-lock.json '"+f.home+"'")
	if err := os.MkdirAll(f.home, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := f.mcp.Install(ctx); err != nil {
		t.Fatal(err)
	}
	var names []string
	entries, _ := os.ReadDir(f.dir)
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if !slices.Equal(names, []string{MCPVersion, "keep"}) {
		t.Errorf("%q", names)
	}
	if st, err := os.Stat(f.dir); err != nil || st.Mode().Perm() != 0o700 {
		t.Error(st.Mode(), err)
	}

	log, err := os.ReadFile(f.log)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(log)), "\n")
	if !strings.HasPrefix(lines[0], filepath.Join(f.dir, ".install-")) {
		t.Errorf("npm ran in %s", lines[0])
	}
	if !strings.HasSuffix(lines[1], "npm-cli.js") || lines[2] != "ci" || !slices.Contains(lines, "--ignore-scripts") || !slices.Contains(lines, "--global=false") {
		t.Errorf("%q", lines)
	}
	if !strings.HasPrefix(lines[len(lines)-1], "PATH="+f.bin+":") {
		t.Errorf("%q", lines[len(lines)-1])
	}
	// The lock file is what npm checks the download against.
	var lock struct {
		Packages map[string]struct{ Version, Resolved, Integrity string }
	}
	body, err := os.ReadFile(filepath.Join(f.home, "package-lock.json"))
	if err != nil || json.Unmarshal(body, &lock) != nil {
		t.Fatal(err, string(body))
	}
	if p := lock.Packages["node_modules/chrome-devtools-mcp"]; p.Version != "1.17.0" || p.Integrity != mcpIntegrity ||
		p.Resolved != "https://registry.npmjs.org/chrome-devtools-mcp/-/chrome-devtools-mcp-1.17.0.tgz" || len(lock.Packages) != 2 {
		t.Errorf("%s", body)
	}

	// Installed, it is not downloaded again.
	if err := os.Remove(f.log); err != nil {
		t.Fatal(err)
	}
	if err := f.mcp.Install(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f.log); err == nil {
		t.Error("downloaded again")
	}

	runner, err := f.mcp.Runner()
	if err != nil {
		t.Fatal(err)
	}
	s := &Session{dir: "/private/abc"}
	command, args, env := runner.Command("/opt/foxterm", s)
	script := filepath.Join(f.dir, MCPVersion, "node_modules", "chrome-devtools-mcp", filepath.FromSlash(mcpScript))
	if command != "/opt/foxterm" || !slices.Equal(args, []string{"browser-tools", "/private/abc/tmp", node, script, "--config=/private/abc/mcp-config.json"}) {
		t.Errorf("%s %q", command, args)
	}
	for name, want := range map[string]string{
		"TMPDIR": s.Temp(), "TEMP": s.Temp(), "TMP": s.Temp(), "CHROME_DEVTOOLS_MCP_NO_USAGE_STATISTICS": "1",
		"CHROME_DEVTOOLS_MCP_NO_UPDATE_CHECKS": "1", "CHROME_DEVTOOLS_MCP_NO_CONFIG_DISCOVERY": "1",
	} {
		if env[name] != want {
			t.Errorf("%s=%q, want %q", name, env[name], want)
		}
	}
}

// The real npm, with the real registry: FOXTERM_TEST_NPM=1. It checks that the pinned checksum is the one
// of the package, and that npm refuses a package with another one.
func TestRealInstallTools(t *testing.T) {
	if os.Getenv("FOXTERM_TEST_NPM") == "" {
		t.Skip("downloads from the npm registry: set FOXTERM_TEST_NPM")
	}
	base := t.TempDir()
	env := append(os.Environ(), "npm_config_cache="+filepath.Join(base, "cache"))
	m := NewMCP(filepath.Join(base, "tools"), env, nil)

	wrong := "sha512-" + strings.Repeat("A", 86) + "=="
	if err := m.install(context.Background(), wrong); err == nil || !strings.Contains(err.Error(), "EINTEGRITY") {
		t.Errorf("another checksum: %v", err)
	}
	if m.Installed() {
		t.Fatal("installed with another checksum")
	}
	if err := m.Install(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Runner(); err != nil {
		t.Fatal(err)
	}
}
