package session

import "testing"

// The rules hold for every way an agent can open a session, so they are not only checked by the caller.
func TestAgentStart(t *testing.T) {
	for _, c := range []struct {
		o  StartOptions
		ok bool
	}{
		{StartOptions{}, true},
		{StartOptions{Kind: Codex, PermissionMode: "acceptEdits"}, true},
		{StartOptions{PermissionMode: "plan"}, true},
		{StartOptions{Kind: Shell}, false},
		{StartOptions{Kind: "other"}, false},
		{StartOptions{PermissionMode: AutoMode}, false},
		{StartOptions{Kind: Codex, PermissionMode: DefaultMode}, false},
	} {
		if err := checkAgentStart(c.o); (err == nil) != c.ok {
			t.Errorf("%+v: %v", c.o, err)
		}
	}
}
