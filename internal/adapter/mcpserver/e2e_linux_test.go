package mcpserver

import (
	"os"
	"os/exec"
	"testing"

	"foxterm/internal/infra/procenv"
)

// On Linux, the marker is also found in the parent processes, without asking the app.
func TestChildIsFoundThroughParents(t *testing.T) {
	t.Parallel()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	run := func(marker string) string {
		// The command after it keeps the outer sh from replacing itself with env.
		cmd := exec.Command("sh", "-c", `env -u "$1" "$0" in-child; exit $?`, exe, procenv.ChildMarker)
		cmd.Env = append(os.Environ(), procenv.ChildMarker+"="+marker)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatal(err, string(out))
		}
		return string(out)
	}
	if got := run("1"); got != "true" {
		t.Errorf("inside a session: %s", got)
	}
	if got := run(""); got != "false" {
		t.Errorf("outside a session: %s", got)
	}
}
