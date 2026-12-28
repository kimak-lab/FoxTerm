package procenv

import (
	"bytes"
	"fmt"
	"os"
)

// markedAncestor looks for ChildMarker in the environment of the parent processes, up to the app
// itself. Unlike asking the app, this also works if the app is an older version.
func markedAncestor() bool {
	self, _ := os.Readlink("/proc/self/exe")
	for _, pid := range Ancestors() {
		// In a shell opened by the app, the app is a parent but its own environment does not count.
		if exe, err := os.Readlink(fmt.Sprintf("/proc/%d/exe", pid)); err == nil && exe == self {
			return false
		}
		if Marked(pid) {
			return true
		}
	}
	return false
}

// Parent returns the parent process, or 0 if it is unknown.
func Parent(pid int) (ppid int) {
	stat, _ := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	// The process name is in parentheses and may contain spaces.
	if i := bytes.LastIndexByte(stat, ')'); i >= 0 {
		var state string
		_, _ = fmt.Sscan(string(stat[i+1:]), &state, &ppid)
	}
	return ppid
}

// Marked reports whether a program has ChildMarker in its environment, so that it runs in an AI session.
func Marked(pid int) bool {
	env, _ := os.ReadFile(fmt.Sprintf("/proc/%d/environ", pid))
	for kv := range bytes.SplitSeq(env, []byte{0}) {
		if v, ok := bytes.CutPrefix(kv, []byte(ChildMarker+"=")); ok && len(v) > 0 {
			return true
		}
	}
	return false
}
