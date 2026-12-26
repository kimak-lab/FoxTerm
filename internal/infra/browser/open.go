package browser

import (
	"time"

	"foxterm/internal/domain/browser"
	"foxterm/internal/infra/procenv"
	"foxterm/internal/infra/programs"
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
	return programs.Launch(b.Name, b.Path, args, procenv.ShellEnv(env), earlyExit, processNotified)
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
