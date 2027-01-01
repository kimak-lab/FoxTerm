package session

import "testing"

func TestChosenName(t *testing.T) {
	for name, want := range map[string]string{
		"claude": "", "claude-2": "", "claude-14": "",
		"claude-1": "claude-1", "claude-02": "claude-02", "claude-api": "claude-api", "claude2": "claude2",
		"reviewer": "reviewer", "codex": "codex",
	} {
		if got := ChosenName(Claude, name); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
}
