// The window shows what Go writes into errors in the language of the user, so every message needs a translation. See
// frontend/src/lib/domain/i18n/messages.ts.
package internal_test

import (
	"encoding/json"
	"go/ast"
	"go/constant"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"foxterm/internal/domain/locale"
)

const catalog = "../frontend/src/lib/domain/i18n/messages.id.json"

// untranslated are the files whose messages a user does not read: agents and the command line get English, and the
// rest is about how two programs talk, or is not in the app.
var untranslated = []string{
	"adapter/control/control.go",
	"adapter/control/wiki.go",
	"adapter/mcpserver/",
	"adapter/remote/client/agents.go",
	"adapter/remote/host/agents.go",
	"adapter/remote/wire/frame.go",
	"adapter/webguard/webview2.go",
	"attack/",
	"bootstrap/run.go",
	"domain/delegate/",
	"domain/session/claude.go",
	"domain/session/codex.go",
	"domain/session/guard.go",
	"domain/session/message.go",
	"domain/wiki/agents.go",
	"fakecli/",
	"infra/browser/filter.go",
	"infra/browser/proxy.go",
	"infra/screen/ei_linux.go",
	"infra/screen/video_linux.go",
	"usecase/wiki/agents.go",
}

// messageLiterals calls found for every literal in file that becomes the text of an error: what errors.New and
// fmt.Errorf get, and a Message or Problem that is written out.
func messageLiterals(file *ast.File, found func(at token.Pos, text string)) {
	add := func(e ast.Expr) {
		if call, ok := e.(*ast.CallExpr); ok && isCall(call, "fmt", "Sprintf") && len(call.Args) > 0 {
			e = call.Args[0]
		}
		if text, ok := stringOf(e); ok {
			found(e.Pos(), text)
		}
	}
	ast.Inspect(file, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.CallExpr:
			if (isCall(x, "errors", "New") || isCall(x, "fmt", "Errorf")) && len(x.Args) > 0 {
				add(x.Args[0])
			}
		case *ast.KeyValueExpr:
			if key, ok := x.Key.(*ast.Ident); ok && (key.Name == "Message" || key.Name == "Problem") {
				add(x.Value)
			}
		}
		return true
	})
}

func isCall(call *ast.CallExpr, pkg, name string) bool {
	s, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || s.Sel.Name != name {
		return false
	}
	p, ok := s.X.(*ast.Ident)
	return ok && p.Name == pkg
}

func stringOf(e ast.Expr) (string, bool) {
	switch x := e.(type) {
	case *ast.BasicLit:
		if x.Kind == token.STRING {
			return constant.StringVal(constant.MakeFromLiteral(x.Value, x.Kind, 0)), true
		}
	case *ast.BinaryExpr:
		a, ok1 := stringOf(x.X)
		b, ok2 := stringOf(x.Y)
		return a + b, ok1 && ok2
	}
	return "", false
}

var verbs = regexp.MustCompile(`%(\[\d+\])?[a-zA-Z%]`)

// eachGoFile parses every Go file below the folders that is not a test.
func eachGoFile(t *testing.T, folders []string, f func(path string, set *token.FileSet, file *ast.File)) {
	t.Helper()
	for _, folder := range folders {
		err := filepath.WalkDir(folder, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			set := token.NewFileSet()
			file, err := parser.ParseFile(set, path, nil, 0)
			if err != nil {
				return err
			}
			f(filepath.ToSlash(path), set, file)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestMessagesAreTranslated(t *testing.T) {
	body, err := os.ReadFile(catalog)
	if err != nil {
		t.Fatal(err)
	}
	var translated map[string]string
	if err := json.Unmarshal(body, &translated); err != nil {
		t.Fatal(err)
	}
	eachGoFile(t, []string{".", "../protocol"}, func(path string, set *token.FileSet, file *ast.File) {
		if slices.ContainsFunc(untranslated, func(skip string) bool {
			return path == skip || strings.HasSuffix(skip, "/") && strings.HasPrefix(path, skip)
		}) {
			return
		}
		messageLiterals(file, func(at token.Pos, text string) {
			// Without words of its own, such as "%s: %w", there is nothing to translate.
			if !strings.ContainsFunc(verbs.ReplaceAllString(text, ""), func(r rune) bool { return r >= 'A' && r <= 'z' }) {
				return
			}
			if _, ok := translated[text]; !ok {
				position := set.Position(at)
				t.Errorf("%s:%d: %s is not in %s", path, position.Line, strconv.Quote(text), catalog)
			}
		})
	})
}

// Every text that Go shows by itself has to be in the catalog of package locale.
func TestNativeTextsAreTranslated(t *testing.T) {
	found := 0
	eachGoFile(t, []string{"adapter/ui", "domain/notify", "usecase/notices"}, func(path string, set *token.FileSet, file *ast.File) {
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || !isCall(call, "locale", "T") || len(call.Args) < 2 {
				return true
			}
			if text, ok := stringOf(call.Args[1]); ok {
				found++
				if !locale.Has(text) {
					t.Errorf("%s:%d: %q has no translation in package locale", path, set.Position(call.Pos()).Line, text)
				}
			}
			return true
		})
	})
	if found == 0 {
		t.Fatal("no text was found, so this test checks nothing")
	}
}
