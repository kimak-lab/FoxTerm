package browser

import (
	"fmt"
	"os"
	"os/exec"
	"slices"
	"syscall"

	"golang.org/x/sys/windows"
)

// startPiped starts the program with a debugging pipe. Windows has no file 3 and 4, so the browser
// inherits two handles, which are named on its command line: first the one that it reads, then the one
// that it writes. Go only lets a program inherit the handles that are listed for it. The ends of FoxTerm
// are also made not inheritable, so that nothing else that is started can hold the pipe open, which
// would keep the browser running after FoxTerm.
func startPiped(program string, options, addresses []string, prepare func(*exec.Cmd)) (cmd *exec.Cmd, to, from *os.File, err error) {
	theirIn, to, err := os.Pipe()
	if err != nil {
		return nil, nil, nil, err
	}
	from, theirOut, err := os.Pipe()
	if err != nil {
		theirIn.Close()
		to.Close()
		return nil, nil, nil, err
	}
	fail := func(err error) (*exec.Cmd, *os.File, *os.File, error) {
		for _, f := range []*os.File{theirIn, theirOut, to, from} {
			f.Close()
		}
		return nil, nil, nil, err
	}
	// os.Pipe makes both ends inheritable.
	for _, f := range []*os.File{to, from} {
		if err := windows.SetHandleInformation(windows.Handle(f.Fd()), windows.HANDLE_FLAG_INHERIT, 0); err != nil {
			return fail(err)
		}
	}
	handles := []syscall.Handle{syscall.Handle(theirIn.Fd()), syscall.Handle(theirOut.Fd())}
	// Nothing after "--" is an option.
	args := slices.Concat(options, []string{
		"--remote-debugging-pipe",
		fmt.Sprintf("--remote-debugging-io-pipes=%d,%d", uint32(handles[0]), uint32(handles[1])),
		"--",
	}, addresses)
	cmd = exec.Command(program, args...)
	prepare(cmd)
	// A group of its own, so that Ctrl+C in the console of FoxTerm does not reach it.
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP, AdditionalInheritedHandles: handles}
	if err := cmd.Start(); err != nil {
		return fail(err)
	}
	theirIn.Close()
	theirOut.Close()
	return cmd, to, from, nil
}

// kill ends a browser that does not end by itself.
func kill(cmd *exec.Cmd) {
	_ = cmd.Process.Kill()
}
