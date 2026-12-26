package browser

import (
	"errors"
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// start runs the browser in a process group of its own, so that Ctrl+C in the console of FoxTerm does
// not reach it, and outside of the job that FoxTerm may be in, which can end with what started it.
func start(command func() *exec.Cmd) (*exec.Cmd, error) {
	run := func(flags uint32) (*exec.Cmd, error) {
		cmd := command()
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | flags}
		return cmd, cmd.Start()
	}
	cmd, err := run(windows.CREATE_BREAKAWAY_FROM_JOB)
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return run(0) // the job does not let anything out
	}
	return cmd, err
}

// hideWindow keeps a console program from opening a window.
func hideWindow(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
}
