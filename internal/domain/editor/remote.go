package editor

import (
	"errors"
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Alias is the name of another computer in the settings of ssh that FoxTerm writes. computer is its ID.
func Alias(computer string) string { return "foxterm-" + computer }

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
