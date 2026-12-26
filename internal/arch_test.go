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

// runsPrograms are the only adapters that start a program.
var runsPrograms = []string{module + "adapter/remote/ssh"}

// outside are the packages that are no part of the app: they only help the tests.
var outside = []string{"fakecli", "attack"}

// problems returns what one package imports although its layer does not allow it.
func problems(pkg string, imports []string) (out []string) {
	layer, _, _ := strings.Cut(strings.TrimPrefix(pkg, module), "/")
	allowed, ok := layers[layer]
	if !ok {
		if strings.HasPrefix(pkg, module) && !slices.Contains(outside, layer) {
			return []string{"anything, because it is in no layer"}
		}
		return nil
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
		case layer == "adapter" && i == "os/exec" && !slices.Contains(runsPrograms, pkg):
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
		{"adapter/remote/ssh", "os/exec", true},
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
