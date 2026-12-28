package editorgate

import (
	"bytes"
	"errors"
	"os"
	"time"

	"golang.org/x/sys/unix"

	"foxterm/internal/domain/editor"
)

func peer(fd uintptr) (int, error) {
	cred, err := unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
	if err != nil {
		return 0, err
	}
	if int(cred.Uid) != os.Getuid() {
		return 0, errors.New("it is a program of another user")
	}
	return unix.GetsockoptInt(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERPID)
}

func look(pid int) (p editor.Program, err error) {
	info, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return p, err
	}
	p.Started = time.Unix(info.Proc.P_starttime.Unix())
	p.Terminal = info.Eproc.Tdev != -1
	// The number of arguments in 4 bytes, and then the path of the program. This fails for programs of other users.
	if args, err := unix.SysctlRaw("kern.procargs2", pid); err == nil && len(args) > 4 {
		if name, _, ok := bytes.Cut(args[4:], []byte{0}); ok {
			p.Path = string(name)
		}
	}
	return p, nil
}
