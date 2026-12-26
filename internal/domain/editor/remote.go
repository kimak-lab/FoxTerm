package editor

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Address is where ssh reaches another computer.
type Address struct {
	// User is empty if the settings of ssh decide.
	User string
	// Host can be a name from the settings of ssh. An IPv6 address has its brackets.
	Host string
	// Port is 0 if the settings of ssh decide.
	Port int
}

// String returns the address as it is in a URL.
func (a Address) String() string {
	s := a.Host
	if a.User != "" {
		s = a.User + "@" + s
	}
	if a.Port != 0 {
		s += ":" + strconv.Itoa(a.Port)
	}
	return s
}

var (
	// Nothing that these match means something else in a URL, or can be taken for an option.
	addressForm = regexp.MustCompile(`^(?:([A-Za-z0-9_][A-Za-z0-9._-]*)@)?([A-Za-z0-9_][A-Za-z0-9._-]*|\[[0-9A-Fa-f:.]+\])(?::([0-9]{1,5}))?$`)
	bareIPv6    = regexp.MustCompile(`^((?:[^@]*@)?)([0-9A-Fa-f]*:[0-9A-Fa-f.]*:[0-9A-Fa-f:.]*)$`)
)

// ParseAddress reads an address that the user has given to ssh: user@computer, a name from the settings of ssh, or
// ssh://user@computer:port. The editors put it into a URL, so it takes less than ssh does.
func ParseAddress(text string) (Address, error) {
	refused := fmt.Errorf("An editor cannot use the address %q. Give the computer a name in ~/.ssh/config, then add it to FoxTerm again with that name.", text)
	rest, isURL := strings.CutPrefix(text, "ssh://")
	if isURL {
		rest = strings.TrimSuffix(rest, "/")
	} else {
		rest = bareIPv6.ReplaceAllString(rest, "$1[$2]")
	}
	m := addressForm.FindStringSubmatch(rest)
	// Outside of a URL, ssh takes what is after a colon for a part of the name.
	if m == nil || !isURL && m[3] != "" {
		return Address{}, refused
	}
	a := Address{User: m[1], Host: m[2]}
	if m[3] != "" {
		port, err := strconv.Atoi(m[3])
		if err != nil || port < 1 || port > 65535 {
			return Address{}, refused
		}
		a.Port = port
	}
	return a, nil
}

var errPath = errors.New("An editor cannot open this path.")

var drive = regexp.MustCompile(`^/?[A-Za-z]:[\\/]`)

// withoutDrive returns path without the drive of Windows.
func withoutDrive(path string) string { return path[len(drive.FindString(path)):] }

// RemotePath returns the whole path of something in a folder of another computer, as it is in a URL before it is
// escaped: with "/" between its parts and in front, also on Windows. path is relative to the folder and separated by
// "/", and is empty for the folder itself. Both come from the other computer, so neither is trusted.
func RemotePath(folder, path string) (string, error) {
	windows := drive.MatchString(folder) && !strings.HasPrefix(folder, "/")
	if windows {
		folder = "/" + strings.ReplaceAll(folder, `\`, "/")
	}
	if !strings.HasPrefix(folder, "/") || windows && strings.Contains(path, `\`) {
		return "", errPath
	}
	var parts []string
	for part := range strings.SplitSeq(folder, "/") {
		// The path of a folder can end with a slash.
		if part != "" {
			parts = append(parts, part)
		}
	}
	if path != "" {
		parts = append(parts, strings.Split(path, "/")...)
	}
	for _, part := range parts {
		if part == "" || part == "." || part == ".." || !utf8.ValidString(part) || strings.ContainsFunc(part, unicode.IsControl) {
			return "", errPath
		}
	}
	whole := "/" + strings.Join(parts, "/")
	if windows && len(parts) == 1 {
		whole += "/" // "C:" alone is not the top of the drive
	}
	return whole, nil
}

// escape makes a path from RemotePath a part of a URL.
func escape(path string) string {
	parts := strings.Split(path, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return strings.Join(parts, "/")
}
