//go:build !windows

package clipfiles

import (
	"io/fs"
	"testing"

	"golang.org/x/sys/unix"
)

func TestFull(t *testing.T) {
	for err, want := range map[error]bool{unix.ENOSPC: true, unix.EDQUOT: true, unix.EACCES: false} {
		if got := full(&fs.PathError{Op: "write", Path: "x", Err: err}); got != want {
			t.Errorf("%v: %t", err, got)
		}
	}
}
