package browser

import (
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	// Spelled out, because (?i) also takes letters such as "ſ" for "s".
	webScheme = regexp.MustCompile(`^[hH][tT][tT][pP][sS]?://`)
	// A dev server is often named without a scheme. Only addresses of this computer get one.
	localWithoutScheme = regexp.MustCompile(`^([lL][oO][cC][aA][lL][hH][oO][sS][tT]|127\.0\.0\.1|0\.0\.0\.0|\[::1\])(:\d+)?([/?#]|$)`)
)

// MaxAddress is the longest address that is opened. Windows limits a whole command line to 32767
// characters.
const MaxAddress = 8192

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
	case len(address) > MaxAddress:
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
