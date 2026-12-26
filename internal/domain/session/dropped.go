package session

import (
	"errors"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// CheckDrop says why the paths of files that the user drops on a terminal cannot be typed there now, in words
// for the user. A dialog would take the text as its answer.
func CheckDrop(status Status) error {
	switch status {
	case Idle, Working, Running:
		return nil
	case Starting:
		return errors.New("The session is not ready. It may be waiting for an answer in the terminal. Drop the files again after that.")
	case Permission, Question, Confirm:
		return errors.New("The session is waiting for your answer. Drop the files again after that.")
	}
	return errors.New("The session is not running, so it cannot take files.")
}

var (
	// These match paths from the root, by the rules of each system.
	absoluteUnix    = regexp.MustCompile(`^/`)
	absoluteWindows = regexp.MustCompile(`^([A-Za-z]:[\\/]|\\\\)`)
	// These match paths that mean the same with and without quotes.
	plainUnix    = regexp.MustCompile(`^[A-Za-z0-9/._+:@%-]+$`)
	plainWindows = regexp.MustCompile(`^[A-Za-z0-9\\/._+:-]+$`)
)

// PathsToPaste returns a text for each dropped file, which ends with a space so that the user can go on typing.
// Each has to be a paste of its own: Codex only attaches an image if a paste has nothing but its path. Every path
// is one word for the usual shells, and no text submits anything. If one path cannot be typed safely, none is.
func PathsToPaste(kind Kind, windows bool, paths []string) ([]string, error) {
	if len(paths) == 0 {
		return nil, errNotHere
	}
	out := make([]string, len(paths))
	for i, path := range paths {
		if err := checkPath(kind, windows, path); err != nil {
			return nil, err
		}
		out[i] = quotePath(windows, path) + " "
	}
	return out, nil
}

var errNotHere = errors.New("Only files and folders of this computer can be dropped here.")

func checkPath(kind Kind, windows bool, path string) error {
	absolute := absoluteUnix
	if windows {
		absolute = absoluteWindows
	}
	switch {
	case !absolute.MatchString(path):
		return errNotHere
	// A name that is not UTF-8 comes with a replacement character, so it would name another file.
	case !utf8.ValidString(path) || strings.ContainsRune(path, utf8.RuneError):
		return errors.New("The name of a file cannot be typed, because it is not valid text. Rename it first.")
	case strings.ContainsFunc(path, unicode.IsControl) || strings.ContainsAny(path, "\u2028\u2029") || DropHidden(path) != path:
		return errors.New("The name of a file has characters that you could not see. Rename it first.")
	// PowerShell and cmd.exe replace these also between quotes. A name on Windows has no quotes itself.
	case windows && (strings.Contains(path, `"`) || kind == Shell && strings.ContainsAny(path, "$`%")):
		return errors.New("The name of a file has characters that the shell would replace. Type the path yourself.")
	}
	return nil
}

func quotePath(windows bool, path string) string {
	if windows {
		if plainWindows.MatchString(path) {
			return path
		}
		return `"` + path + `"`
	}
	if plainUnix.MatchString(path) {
		return path
	}
	// The backslash is outside of the quotes too, because fish also reads it between them.
	return `'` + strings.NewReplacer(`'`, `'\''`, `\`, `'\\'`).Replace(path) + `'`
}
