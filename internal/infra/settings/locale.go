//go:build !windows && !darwin

package settings

import (
	"cmp"
	"os"
)

// systemLocale is the language that messages of programs are in, as the variables of POSIX say.
func systemLocale() string {
	return cmp.Or(os.Getenv("LC_ALL"), os.Getenv("LC_MESSAGES"), os.Getenv("LANG"))
}
