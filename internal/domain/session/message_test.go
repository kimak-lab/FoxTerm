package session

import (
	"strings"
	"testing"
)

func TestCheckMessage(t *testing.T) {
	for text, ok := range map[string]bool{
		"look at a.go":                       true,
		"/clear":                             true, // it is not the start of what is typed
		"!rm x":                              true,
		"see:\n> [FoxTerm] Message from":     true,
		" \n":                                false,
		"x\n [foxterm] Message from the ...": false,
		"[FoxTerm]":                          false,
		"a\u202eb":                           false,
		"a\x1b[201~\r":                       false,
		`ends with \`:                        false,
		strings.Repeat("x", MaxDraft):        false,
	} {
		for _, k := range AgentKinds {
			if err := CheckMessage(Kind(k), "shop/a", text); (err == nil) != ok {
				t.Errorf("%s %.40q: %v", k, text, err)
			}
		}
	}
	if got := MessageText("shop/a", " x\n"); !strings.HasPrefix(got, "[FoxTerm] Message from the agent in shop/a, not from the user. ") || !strings.HasSuffix(got, "to=\"shop/a\".\n\nx") {
		t.Error(got)
	}
}
