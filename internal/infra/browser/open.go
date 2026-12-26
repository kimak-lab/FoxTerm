package browser

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"time"

	"foxterm/internal/domain/browser"
	"foxterm/internal/infra/procenv"
)

// earlyExit is how long Open waits for a browser that cannot run to say so. Only tests change it.
var earlyExit = 500 * time.Millisecond

// processNotified is what Chrome calls the end of a process that has handed its address to the browser
// that is open already. It usually ends with 0 then.
const processNotified = 21

// Open starts b with the profile of the ID, on address, which ParseAddress must accept. Without an
// address, it opens a window of the profile only. b is what Select has just returned, and env is the
// environment of the app.
//
// If the browser of the profile is open already, the new process hands the address over to it and
// ends. The browser belongs to the user: it keeps running when FoxTerm ends, and FoxTerm never stops
// it.
func (p *Profiles) Open(b browser.Browser, id, address string, env []string) error {
	// Before Use, which records that the profile has been used.
	if address != "" {
		parsed, err := browser.ParseAddress(address)
		if err != nil {
			return err
		}
		address = parsed
	}
	folder, err := p.Use(id)
	if err != nil {
		return err
	}
	return run(b, arguments(folder, address), env)
}

// run starts a browser of the user, and reports if it ends right away.
func run(b browser.Browser, args, env []string) error {
	cmd, err := start(func() *exec.Cmd {
		// Nothing that reaches the output of the browser is kept: it can name the pages.
		cmd := exec.Command(b.Path, args...)
		cmd.Env = procenv.ShellEnv(env)
		// Not the folder that FoxTerm was started in, which Windows would keep the browser holding.
		if home, err := os.UserHomeDir(); err == nil {
			if info, err := os.Stat(home); err == nil && info.IsDir() {
				cmd.Dir = home
			}
		}
		return cmd
	})
	if err != nil {
		return fmt.Errorf("Cannot start %s: %w", b.Name, err)
	}
	// Also after Open has returned, so that no ended process is left behind.
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	select {
	case err := <-ended:
		// Without an error, an open browser has taken the address.
		var exit *exec.ExitError
		if err != nil && !(errors.As(err, &exit) && exit.ExitCode() == processNotified) {
			return fmt.Errorf("%s ended right away, so nothing was opened: %w", b.Name, err)
		}
	case <-time.After(earlyExit):
	}
	return nil
}

// arguments are what the browser is started with. There is nothing that lets a program control it, or
// that websites could tell it apart by from a browser that the user has started.
func arguments(folder, address string) []string {
	args := []string{"--user-data-dir=" + folder, "--no-first-run", "--no-default-browser-check"}
	if address != "" {
		// Nothing after "--" is an option.
		args = append(args, "--", address)
	}
	return args
}
