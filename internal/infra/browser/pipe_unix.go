//go:build !windows

package browser

import (
	"os"
	"os/exec"
	"slices"
	"syscall"
)

// startPiped starts the program with a debugging pipe: it reads commands on file 3, and writes on file
// 4. to and from are the other ends. prepare sets the rest of the command.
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
	// Nothing after "--" is an option.
	args := slices.Concat(options, []string{"--remote-debugging-pipe", "--"}, addresses)
	cmd = exec.Command(program, args...)
	prepare(cmd)
	cmd.ExtraFiles = []*os.File{theirIn, theirOut}
	// A session of its own, so that signals to FoxTerm or to its terminal do not reach it: it has to
	// end through the pipe, which keeps its profile whole.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	err = cmd.Start()
	theirIn.Close()
	theirOut.Close()
	if err != nil {
		to.Close()
		from.Close()
		return nil, nil, nil, err
	}
	return cmd, to, from, nil
}

// kill ends a browser that does not end by itself, with every process of its session: the program may
// be a script that has started the browser.
func kill(cmd *exec.Cmd) {
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
}
