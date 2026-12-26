//go:build !linux && !darwin

package files

import "io/fs"

// changeTime is not known here, so a program that writes a file and sets back its time, without
// changing its size, is not noticed.
func changeTime(fs.FileInfo) int64 { return 0 }
