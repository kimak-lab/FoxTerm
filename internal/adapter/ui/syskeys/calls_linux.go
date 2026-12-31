//go:build !server

package syskeys

// #include <glib.h>
import "C"

import "runtime/cgo"

// foxtermKeysChanged is called by GTK on the main thread. It is in a file of its own, because the C code of a file
// with such functions is compiled twice.
//
//export foxtermKeysChanged
func foxtermKeysChanged(keys C.guintptr, got C.int) {
	if k := cgo.Handle(keys).Value().(*Keys); k.changed != nil {
		k.changed(got != 0)
	}
}
