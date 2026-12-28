package editorgate

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"foxterm/internal/domain/editor"
)

func peer(fd uintptr) (int, error) {
	cred, err := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	if err != nil {
		return 0, err
	}
	if int(cred.Uid) != os.Getuid() || cred.Pid <= 0 {
		return 0, errors.New("it is a program of another user")
	}
	return int(cred.Pid), nil
}

func look(pid int) (p editor.Program, err error) {
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return p, err
	}
	// The name is in parentheses and may contain spaces. After it come the state as field 3, then the terminal as 7 and
	// the start as 22.
	fields := strings.Fields(string(stat[bytes.LastIndexByte(stat, ')')+1:]))
	if len(fields) < 20 {
		return p, errors.New("unknown format of /proc")
	}
	var start int64
	if _, err := fmt.Sscan(fields[19], &start); err != nil {
		return p, err
	}
	p.Started = time.Unix(0, start) // in ticks since the computer has started, which is enough to compare
	p.Terminal = fields[4] != "0"
	// This fails for programs of other users, which are above the editor. An update removes the file of one that runs.
	p.Path, _ = os.Readlink(fmt.Sprintf("/proc/%d/exe", pid))
	p.Path = strings.TrimSuffix(p.Path, " (deleted)")
	return p, nil
}
