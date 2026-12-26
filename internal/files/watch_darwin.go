package files

import (
	"io/fs"
	"syscall"
)

// changeTime is when the file or what is known about it last changed. Unlike the time of the last
// write, a program cannot set it back.
func changeTime(info fs.FileInfo) int64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return st.Ctimespec.Nano()
	}
	return 0
}
