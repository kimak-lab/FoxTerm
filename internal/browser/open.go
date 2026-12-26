package browser

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"foxterm/internal/session"
)

// maxAddress is the longest address that is opened. Windows limits a whole command line to 32767
// characters.
const maxAddress = 8192

// earlyExit is how long Open waits for a browser that cannot run to say so. Only tests change it.
var earlyExit = 500 * time.Millisecond

// processNotified is what Chrome calls the end of a process that has handed its address to the browser
// that is open already. It usually ends with 0 then.
const processNotified = 21

var (
	// Spelled out, because (?i) also takes letters such as "ſ" for "s".
	webScheme = regexp.MustCompile(`^[hH][tT][tT][pP][sS]?://`)
	// A dev server is often named without a scheme. Only addresses of this computer get one.
	localWithoutScheme = regexp.MustCompile(`^([lL][oO][cC][aA][lL][hH][oO][sS][tT]|127\.0\.0\.1|0\.0\.0\.0|\[::1\])(:\d+)?([/?#]|$)`)
)

// ParseAddress returns the address to open for text, which is not trusted: it can come from what a
// terminal shows, or from another computer.
//
// Only http and https are opened, because other schemes can read files, run scripts, or change the
// browser. The result always starts with its scheme, so that a browser cannot read it as an option.
func ParseAddress(text string) (string, error) {
	address := strings.TrimSpace(text)
	switch {
	case address == "":
		return "", errors.New("Enter an address, such as http://localhost:5173.")
	case len(address) > maxAddress:
		return "", errors.New("This address is too long.")
	case !utf8.ValidString(address) || strings.ContainsFunc(address, func(r rune) bool { return unicode.IsSpace(r) || !unicode.IsPrint(r) }):
		return "", errors.New("An address cannot contain spaces or invisible characters. Write a space as %20.")
	}
	if localWithoutScheme.MatchString(address) {
		address = "http://" + address
	}
	if !webScheme.MatchString(address) {
		return "", errors.New("FoxTerm only opens addresses that start with http:// or https://.")
	}
	// A browser reads "\" as "/", and so could see another website in the address than it shows.
	before := address
	if i := strings.IndexAny(address, "?#"); i >= 0 {
		before = address[:i]
	}
	if strings.Contains(before, `\`) {
		return "", errors.New(`An address cannot contain "\". Use "/" instead.`)
	}
	u, err := url.Parse(address)
	if err != nil {
		return "", errors.New("This is not a valid address.")
	}
	// Other programs can read the arguments of the browser, so a password must not be one.
	if u.User != nil {
		return "", errors.New("FoxTerm does not open an address with a user name or password in it. The website can ask for them.")
	}
	if u.Hostname() == "" {
		return "", errors.New("This address does not name a website.")
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return "", errors.New("The port of this address does not exist.")
		}
	}
	// Some programs that open an address on Windows take a quote as the end of it.
	return strings.ReplaceAll(address, `"`, "%22"), nil
}

// Open starts b with the profile of the ID, on address, which ParseAddress must accept. Without an
// address, it opens a window of the profile only. b is what Select has just returned, and env is the
// environment of the app.
//
// If the browser of the profile is open already, the new process hands the address over to it and
// ends. The browser belongs to the user: it keeps running when FoxTerm ends, and FoxTerm never stops
// it.
func (p *Profiles) Open(b Browser, id, address string, env []string) error {
	// Before Use, which records that the profile has been used.
	if address != "" {
		parsed, err := ParseAddress(address)
		if err != nil {
			return err
		}
		address = parsed
	}
	folder, err := p.Use(id)
	if err != nil {
		return err
	}
	cmd, err := start(func() *exec.Cmd {
		// Nothing that reaches the output of the browser is kept: it can name the pages.
		cmd := exec.Command(b.Path, arguments(folder, address)...)
		cmd.Env = session.ShellEnv(env)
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
