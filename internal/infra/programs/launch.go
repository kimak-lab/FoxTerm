package programs

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"time"
)

// Launch starts the program at path, and reports if it fails within the time to wait. name is what the user calls
// it. The codes are the ones besides 0 that it also ends with when all is well.
func Launch(name, path string, args, env []string, wait time.Duration, codes ...int) error {
	cmd, err := start(func() *exec.Cmd {
		// Nothing that reaches the output of the program is kept: it can name what the user has open.
		cmd := exec.Command(path, args...)
		cmd.Env = env
		// Not the folder that FoxTerm was started in, which Windows would keep the program holding.
		if home, err := os.UserHomeDir(); err == nil {
			if info, err := os.Stat(home); err == nil && info.IsDir() {
				cmd.Dir = home
			}
		}
		return cmd
	})
	if err != nil {
		return fmt.Errorf("Cannot start %s: %w", name, err)
	}
	// Also after Launch has returned, so that no ended process is left behind.
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	select {
	case err := <-ended:
		// Without an error, one that is open already has taken over.
		var exit *exec.ExitError
		if err != nil && !(errors.As(err, &exit) && slices.Contains(codes, exit.ExitCode())) {
			return fmt.Errorf("%s ended right away, so nothing was opened: %w", name, err)
		}
	case <-time.After(wait):
	}
	return nil
}
