package procenv

import "golang.org/x/sys/unix"

// markedAncestor is false: the environment of other processes cannot be relied on here.
func markedAncestor() bool { return false }

// parent returns the parent process, or 0 if it is unknown.
func parent(pid int) int {
	info, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return 0
	}
	return int(info.Eproc.Ppid)
}
