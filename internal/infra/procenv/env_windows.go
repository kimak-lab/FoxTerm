package procenv

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// markedAncestor is false: Windows has no supported way to read the environment of other processes.
func markedAncestor() bool { return false }

// Parent returns the parent process, or 0 if it is unknown.
func Parent(pid int) int {
	list, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return 0
	}
	defer windows.CloseHandle(list)
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(list, &entry); err == nil; err = windows.Process32Next(list, &entry) {
		if entry.ProcessID == uint32(pid) {
			return int(entry.ParentProcessID)
		}
	}
	return 0
}

// Marked is false for the same reason as markedAncestor.
func Marked(int) bool { return false }
