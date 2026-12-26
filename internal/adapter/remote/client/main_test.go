package client

import (
	"os"
	"testing"

	"foxterm/internal/fakecli"
)

// This test binary also acts as the fake CLIs.
func TestMain(m *testing.M) {
	if !fakecli.Run() {
		os.Exit(m.Run())
	}
}
