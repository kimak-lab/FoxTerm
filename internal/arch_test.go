package internal_test

import (
	"maps"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

const module = "foxterm/internal/"

// layers says what the packages of each layer may import from this module. CONTRIBUTING.md describes them.
var layers = map[string][]string{
	"domain":  {"domain"},
	"usecase": {"domain", "usecase"},
	// An adapter gets everything from the system through ports, so that it does not know how that works.
	"adapter": {"domain", "usecase", "adapter"},
	// Not even the use cases, whose tests run with the real implementations.
	"infra":     {"domain", "infra"},
	"bootstrap": {"domain", "usecase", "adapter", "infra", "bootstrap"},
}

// system is what the domain and the use cases do not use: they only decide.
var system = []string{"os", "os/exec", "os/signal", "net", "net/http", "syscall", "C"}

// outside are the packages that are no part of the app: they only help the tests.
var outside = []string{"fakecli", "attack"}

const (
	// protocol is what the app and the server share. Every layer may use it, because it is as pure as the domain.
	protocol = "foxterm/protocol"
	// server is under the AGPL, so nothing under the Apache License may contain any of it.
	server = "foxterm/server"
)

func within(pkg, folder string) bool { return pkg == folder || strings.HasPrefix(pkg, folder+"/") }

// problems returns what one package imports although its layer does not allow it.
func problems(pkg string, imports []string) (out []string) {
	if within(pkg, protocol) {
		for _, i := range imports {
			// Of the standard library, a package has no dot in its first part.
			if first, _, _ := strings.Cut(i, "/"); !within(i, protocol) && (first == "foxterm" || slices.Contains(system, i) || strings.Contains(first, ".")) {
				out = append(out, i)
			}
		}
		return out
	}
	for _, i := range imports {
		if within(i, server) {
			out = append(out, i)
		}
	}
	layer, _, _ := strings.Cut(strings.TrimPrefix(pkg, module), "/")
	allowed, ok := layers[layer]
	if !ok {
		if strings.HasPrefix(pkg, module) && !slices.Contains(outside, layer) {
			return []string{"anything, because it is in no layer"}
		}
		return out
	}
	pure := layer == "domain" || layer == "usecase"
	for _, i := range imports {
		first, _, _ := strings.Cut(i, "/")
		switch {
		case strings.HasPrefix(i, module):
			if to, _, _ := strings.Cut(strings.TrimPrefix(i, module), "/"); !slices.Contains(allowed, to) {
				out = append(out, i)
			}
		case pure && (slices.Contains(system, i) || strings.Contains(first, ".")):
			out = append(out, i)
		case layer == "adapter" && i == "os/exec":
			out = append(out, i)
		}
	}
	return out
}

// The dependencies go one way, from the outside to the domain. Tests may import what they like.
func TestLayers(t *testing.T) {
	for _, goos := range []string{"linux", "windows", "darwin"} {
		cmd := exec.Command("go", "list", "-e", "-f", `{{.ImportPath}} {{join .Imports " "}}`, "./...")
		cmd.Env = append(os.Environ(), "GOOS="+goos, "CGO_ENABLED=0")
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%s: %v: %s", goos, err, out)
		}
		found := map[string]bool{}
		for line := range strings.Lines(string(out)) {
			words := strings.Fields(line)
			layer, _, _ := strings.Cut(strings.TrimPrefix(words[0], module), "/")
			found[layer] = true
			for _, i := range problems(words[0], words[1:]) {
				t.Errorf("%s: %s may not import %s", goos, words[0], i)
			}
		}
		for _, layer := range slices.Sorted(maps.Keys(layers)) {
			if !found[layer] {
				t.Errorf("%s: found no package in %s, so this test does not check it", goos, layer)
			}
		}
	}
}

// The test above must notice what it is for.
func TestLayersNotices(t *testing.T) {
	for _, c := range []struct {
		pkg, imported string
		ok            bool
	}{
		{"domain/session", "strings", true},
		{"domain/session", module + "domain/store", true},
		{"domain/session", "os", false},
		{"domain/session", "github.com/x/y", false},
		{"domain/session", module + "usecase/sessions", false},
		{"usecase/sessions", module + "domain/session", true},
		{"usecase/sessions", module + "infra/pty", false},
		{"usecase/sessions", "os/exec", false},
		{"adapter/control", module + "usecase/sessions", true},
		{"adapter/control", module + "infra/storage", false},
		{"adapter/control", "os/exec", false},
		{"adapter/remote/h3", "os/exec", false},
		{"infra/pty", "os/exec", true},
		{"infra/pty", module + "usecase/sessions", false},
		{"bootstrap", module + "infra/pty", true},
		{"attack/probe", module + "adapter/webguard", true},
		{"elsewhere", "strings", false},
	} {
		if got := len(problems(module+c.pkg, []string{c.imported})) == 0; got != c.ok {
			t.Errorf("%s imports %s: allowed is %t", c.pkg, c.imported, got)
		}
	}
	for _, c := range []struct {
		pkg, imported string
		ok            bool
	}{
		{module + "domain/org", protocol + "/api", true},
		{module + "domain/org", server + "/internal/orgs", false},
		{module + "infra/orgserver", server, false},
		{module + "bootstrap", server + "/internal/orgs", false},
		{module + "fakecli", server + "/internal/orgs", false},
		{"foxterm", server + "/internal/orgs", false},
		{protocol + "/cert", "crypto/x509", true},
		{protocol + "/cert", protocol + "/proof", true},
		{protocol + "/cert", server + "/internal/orgs", false},
		{protocol + "/cert", module + "domain/access", false},
		{protocol + "/cert", "github.com/x/y", false},
		{protocol + "/cert", "net/http", false},
	} {
		if got := len(problems(c.pkg, []string{c.imported})) == 0; got != c.ok {
			t.Errorf("%s imports %s: allowed is %t", c.pkg, c.imported, got)
		}
	}
}

// The protocol has a module of its own, so that the server does not need the one of the app.
func TestProtocol(t *testing.T) {
	cmd := exec.Command("go", "list", "-f", `{{.ImportPath}} {{join .Imports " "}}`, "./...")
	cmd.Dir = "../protocol"
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	n := 0
	for line := range strings.Lines(string(out)) {
		words := strings.Fields(line)
		if !within(words[0], protocol) {
			t.Errorf("unexpected package %s", words[0])
		}
		for _, i := range problems(words[0], words[1:]) {
			t.Errorf("%s may not import %s", words[0], i)
		}
		n++
	}
	if n < 4 {
		t.Errorf("found only %d packages", n)
	}
	mod, err := os.ReadFile("../protocol/go.mod")
	if err != nil || strings.Contains(string(mod), "require") {
		t.Errorf("the protocol has dependencies: %s, %v", mod, err)
	}
}

// Not even the dependencies of the app have the server, and neither do the tests.
func TestServerIsNotInTheApp(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "-test", "foxterm", "./...").Output()
	if err != nil {
		t.Fatal(err)
	}
	for pkg := range strings.FieldsSeq(string(out)) {
		if within(pkg, server) {
			t.Errorf("the app uses %s", pkg)
		}
	}
}

// The packages that only help the tests are not in the app.
func TestTestPackagesAreNotInTheApp(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "foxterm/internal/bootstrap").Output()
	if err != nil {
		t.Fatal(err)
	}
	used := strings.Fields(string(out))
	if !slices.Contains(used, module+"adapter/ui") {
		t.Fatalf("unexpected list: %s", used)
	}
	for _, pkg := range used {
		if name, ok := strings.CutPrefix(pkg, module); ok && slices.Contains(outside, strings.Split(name, "/")[0]) {
			t.Errorf("the app uses %s", pkg)
		}
	}
}

// A check runs a program with all rights of the user, so only the window may start one.
func TestOnlyTheWindowRunsChecks(t *testing.T) { onlyTheWindowUses(t, "usecase/checks") }

// A bot works with the same rights. Others ask domain/bot which bot a process is.
func TestOnlyTheWindowUsesBots(t *testing.T) { onlyTheWindowUses(t, "usecase/bots") }

// Agents and other computers get nothing of a board.
func TestOnlyTheWindowUsesBoards(t *testing.T) { onlyTheWindowUses(t, "usecase/board") }

func onlyTheWindowUses(t *testing.T, used string) {
	t.Helper()
	out, err := exec.Command("go", "list", "-f", `{{.ImportPath}} {{join .Deps " "}}`, "./...").Output()
	if err != nil {
		t.Fatal(err)
	}
	window := false
	for line := range strings.Lines(string(out)) {
		words := strings.Fields(line)
		pkg := strings.TrimPrefix(words[0], module)
		if !within(pkg, "adapter") || !slices.Contains(words[1:], module+used) {
			continue
		}
		if window = window || pkg == "adapter/ui"; pkg != "adapter/ui" {
			t.Errorf("%s can use %s", pkg, used)
		}
	}
	if !window {
		t.Errorf("the window does not use %s, so this test does not check anything", used)
	}
}
