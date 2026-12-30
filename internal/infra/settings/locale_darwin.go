package settings

import (
	"os/exec"
	"strings"
)

// systemLocale asks the preferences of macOS, because an app that the Finder starts has no LANG. It is "" if that fails.
func systemLocale() string {
	out, err := exec.Command("/usr/bin/defaults", "read", "-g", "AppleLocale").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
