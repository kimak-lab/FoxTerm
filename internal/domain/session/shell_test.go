package session

import (
	"strings"
	"testing"
)

func TestCheckCommand(t *testing.T) {
	for _, text := range []string{"ls -la", "echo 'añö 🦊' | cat", "a && b; c", strings.Repeat("é", MaxCommand)} {
		if err := CheckCommand(text); err != nil {
			t.Errorf("%.20q: %v", text, err)
		}
	}
	for _, text := range []string{
		"", "a\nb", "a\rb", "a\u2028b", "a\tb", "a\x03", "a\x1b[A", "a\x7f", "a\u009b", "a\u200bb", "rm \u202egpj", "a\xff", `echo \`, strings.Repeat("a", MaxCommand+1),
	} {
		if err := CheckCommand(text); err == nil {
			t.Errorf("%.20q is accepted", text)
		}
	}
}
