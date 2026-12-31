//go:build !windows

package mcpserver

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"foxterm/internal/domain/agenttools"
	"foxterm/internal/domain/session"
)

func TestShellTools(t *testing.T) {
	t.Parallel()
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("there is no bash")
	}
	h, user, _ := newSwitched(t)
	o := h.options()
	o.Shell, o.SkipConfirm = bash, true
	h.manager.Configure(o)
	cwd := folder(t, "shop")

	// They are off until the user turns them on.
	for tool, a := range map[string]args{
		"shell_start": {"name": "dev", "cwd": cwd}, "shell_run": {"name": "shop/dev", "command": "ls"}, "shell_screen": {"name": "shop/dev"}, "shell_stop": {"name": "shop/dev"},
	} {
		if text, isErr := h.call(tool, a); !isErr || !strings.Contains(text, "turned off the tool "+tool) {
			t.Errorf("%s: %s", tool, text)
		}
	}
	on := agenttools.Choices{}
	for _, name := range agenttools.InGroup(agenttools.Shells) {
		on[name] = true
	}
	user.set(on)

	h.want(`^shell: shop/dev\nstate: ready\n`, "shell_start", args{"name": "dev", "cwd": cwd})
	h.want(`^shop/dev\tready\t`, "list", nil)
	p := h.manager.Projects()[0]
	if _, err := h.manager.Start(session.StartOptions{ProjectID: p.ID, Kind: session.Shell, Name: "own"}); err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"shell_screen", "shell_stop"} {
		h.deny(tool, args{"name": "shop/own"})
	}
	h.deny("shell_run", args{"name": "shop/own", "command": "ls"})
	// The tools for typing do not know any shell.
	h.deny("input_prompt", args{"name": "shop/dev", "text": "ls"})
	h.deny("key", args{"name": "shop/dev", "keys": []string{"Enter"}})

	answer := func(a session.Answer) {
		h.eventually("question", func() bool {
			i := h.manager.AgentShells()[0].Info
			return i.Status == session.Confirm && h.manager.Answer(i.ID, i.ConfirmID, a) == nil
		})
	}
	go answer(session.Answer{OK: true, Shown: true})
	h.want(`^shell: shop/dev\nstate: ready\n\nscreen:\n.*\n42`, "shell_run", args{"name": "shop/dev", "command": "echo $((6*7))"})
	go answer(session.Answer{})
	h.want(`The user declined`, "shell_run", args{"name": "shop/dev", "command": "touch declined"})
	go answer(session.Answer{OK: true, Shown: true})
	h.want(`state: running\nA program is running`, "shell_run", args{"name": "shop/dev", "command": "sleep 2", "timeout_seconds": 1})
	h.deny("shell_run", args{"name": "shop/dev", "command": "y"})
	h.want(`state: ready`, "shell_screen", args{"name": "shop/dev", "wait_seconds": 10})
	h.deny("shell_run", args{"name": "shop/dev", "command": "a\nb"})

	// Without the tools, an agent does not hear of the shell anymore.
	user.set(nil)
	h.want(`^No sessions`, "list", nil)
	user.set(on)
	h.want(`Shell closed`, "shell_stop", args{"name": "shop/dev"})
	h.want(`^No sessions`, "list", nil)
	if left, _ := filepath.Glob(filepath.Join(cwd, "declined")); len(left) > 0 || len(h.manager.Projects()[0].Terminals) != 1 {
		t.Error(left, h.manager.Projects())
	}
}
