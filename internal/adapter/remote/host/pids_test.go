package host

import "testing"

// agentPids returns the process ID of a running CLI, as "foxterm connect" would find it among its
// parents.
func agentPids(t *testing.T, a *app) []int {
	t.Helper()
	all := make([]int, 1<<22)
	for i := range all {
		all[i] = i + 1
	}
	if !a.manager.HasAgent(all) {
		t.Fatal("the process of the CLI was not found")
	}
	for len(all) > 1 {
		half := len(all) / 2
		if a.manager.HasAgent(all[:half]) {
			all = all[:half]
		} else {
			all = all[half:]
		}
	}
	return all
}
