package lsp

import (
	"context"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"foxterm/internal/domain/lsp"
)

// What a server may do is decided here alone, and never by the page.

// goplsEnv keeps gopls and the go command that it runs off the network, and from running version
// control programs. CGO_ENABLED is left alone: without cgo, gopls reports false errors.
var goplsEnv = map[string]string{
	"GOPROXY": "off",
	// Without these two, GOPRIVATE modules are looked up despite GOPROXY=off.
	"GONOPROXY": "none",
	"GOVCS":     "*:off",
	"GOFLAGS":   "-buildvcs=false",
	// A driver is a program that replaces "go list".
	"GOPACKAGESDRIVER": "off",
}

// memorySoftLimit is GOMEMLIMIT of the servers, which are all written in Go, unless the user has set
// one. It makes them collect garbage sooner, and does not stop them.
const memorySoftLimit = "2GiB"

// initOptions are the initializationOptions of a server. runExternalCode, with which TypeScript runs
// programs of a project, is never among them.
func initOptions(language string) map[string]any {
	if language == lsp.Go {
		lenses := map[string]bool{}
		for _, name := range []string{"generate", "regenerate_cgo", "run_govulncheck", "test", "tidy", "upgrade_dependency", "vendor", "vulncheck"} {
			lenses[name] = false
		}
		return map[string]any{
			"env":             goplsEnv,
			"codelenses":      lenses,
			"vulncheck":       "Off",
			"pullDiagnostics": true,
			"linksInHover":    false,
		}
	}
	// Type acquisition would run "npm install" for a JavaScript project.
	return map[string]any{"userPreferences": map[string]any{
		"disableAutomaticTypeAcquisition": true,
		"automaticTypeAcquisitionEnabled": false,
	}}
}

// capabilities are what FoxTerm tells a server that it can do. Without workspace.configuration, a
// server takes its settings from initOptions alone.
func capabilities(language string) map[string]any {
	// Hover texts are shown as they are. TypeScript 7 runs the signature and the doc comment together
	// in plain text, so it is asked for Markdown, of which only the lines around code are left out.
	format := "plaintext"
	if language == lsp.TypeScript {
		format = "markdown"
	}
	return map[string]any{
		"textDocument": map[string]any{
			"synchronization": map[string]any{},
			"definition":      map[string]any{},
			"hover":           map[string]any{"contentFormat": []string{format}},
			"diagnostic":      map[string]any{},
		},
		// So that the server counts on being told about changed files (see changes.go).
		"workspace": map[string]any{"didChangeWatchedFiles": map[string]any{"dynamicRegistration": true}},
	}
}

func args(language string) []string {
	if language == lsp.TypeScript {
		return []string{"--lsp", "--stdio"}
	}
	return nil
}

// serverEnv is the environment of a server: that of the app, without the folders of projects in PATH.
func (f finder) serverEnv(program lsp.Program) []string {
	env := f.env
	set := func(name, value string) {
		env = slices.DeleteFunc(slices.Clone(env), func(kv string) bool {
			n, _, _ := strings.Cut(kv, "=")
			return sameName(n, name)
		})
		env = append(env, name+"="+value)
	}
	dirs := f.dirs
	if program.GoPath != "" {
		// gopls runs the first go of PATH, which must be the one that the user has allowed.
		if first := f.first(dirs, "go"); first != program.GoPath {
			dirs = append([]string{filepath.Dir(program.GoPath)}, dirs...)
		}
	}
	set("PATH", strings.Join(dirs, string(filepath.ListSeparator)))
	if f.lookup("GOMEMLIMIT") == "" {
		set("GOMEMLIMIT", memorySoftLimit)
	}
	if runtime.GOOS == "windows" {
		// Or programs that a server runs are looked for in its working folder, the project, first.
		set("NoDefaultCurrentDirectoryInExePath", "1")
	}
	if program.Language == lsp.Go {
		for name, value := range goplsEnv {
			set(name, value)
		}
	}
	return env
}

// command is how a server is started. The context is for pty.StartTree, which needs one, and never ends.
func command(program lsp.Program, dir string, env []string) *exec.Cmd {
	cmd := exec.CommandContext(context.Background(), program.Path, args(program.Language)...)
	cmd.Dir, cmd.Env = dir, env
	return cmd
}
