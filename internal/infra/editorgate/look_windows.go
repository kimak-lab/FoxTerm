package editorgate

import (
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"foxterm/internal/domain/editor"
)

// getPeerPID is SIO_AF_UNIX_GETPEERPID of afunix.h.
const getPeerPID = 0x58000100

func peer(fd uintptr) (int, error) {
	var pid, n uint32
	err := windows.WSAIoctl(windows.Handle(fd), getPeerPID, nil, 0, (*byte)(unsafe.Pointer(&pid)), uint32(unsafe.Sizeof(pid)), &n, nil, 0)
	return int(pid), err
}

// look cannot tell whether a program belongs to a terminal: that has no clear meaning on Windows. The shells of
// terminals, other than cmd.exe, are refused by their names.
func look(pid int) (p editor.Program, err error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return p, nil // of another user, or of the system, which are above the editor
	}
	defer windows.CloseHandle(h)
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &created, &exited, &kernel, &user); err != nil {
		return p, err
	}
	p.Started = time.Unix(0, created.Nanoseconds())
	buf := make([]uint16, windows.MAX_LONG_PATH)
	n := uint32(len(buf))
	if windows.QueryFullProcessImageName(h, 0, &buf[0], &n) == nil {
		p.Path = windows.UTF16ToString(buf[:n])
	}
	return p, nil
}
