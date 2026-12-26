package browser

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"strconv"
)

// holds reports whether the process that the lock names is the browser of the profile. After a crash or
// a restart of the computer, another program can have got its number. Only the browser of the profile
// has the random ID in its arguments, and a process that has ended has no arguments.
func holds(pid int, id string) bool {
	arguments, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	if errors.Is(err, fs.ErrNotExist) {
		return false
	}
	return err != nil || bytes.Contains(arguments, []byte(id))
}
