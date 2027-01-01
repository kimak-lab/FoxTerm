package bootstrap

import (
	"os"
	"path/filepath"
	"testing"

	"foxterm/internal/domain/agenttools"
)

func TestToolChoices(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	c := toolChoices{path: path}
	if c.changed() || !c.chosen.On(agenttools.Stop) {
		t.Fatal("there is no file yet")
	}
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"theme":"dark","agentTools":{"stop":false}}`)
	if !c.changed() || c.chosen.On(agenttools.Stop) || !c.chosen.On(agenttools.Run) {
		t.Fatalf("%+v", c)
	}
	if c.changed() {
		t.Error("nothing has changed since")
	}
	// The app sets such a file aside. This process must leave that to it, and keeps what the user chose last.
	write(`{"agentTools":{`)
	if c.changed() || c.chosen.On(agenttools.Stop) {
		t.Errorf("%+v", c)
	}
	if body, err := os.ReadFile(path); err != nil || string(body) != `{"agentTools":{` {
		t.Errorf("the file was changed: %s %v", body, err)
	}
	write(`{}`)
	if !c.changed() || !c.chosen.On(agenttools.Stop) {
		t.Errorf("%+v", c)
	}
}

func TestBotsAreNotLimited(t *testing.T) {
	// The app and the environment both say that a bot runs in the app.
	if limitedTools(true, true) || limitedTools(false, false) || !limitedTools(true, false) {
		t.Error("only sessions in the app are limited")
	}
}
