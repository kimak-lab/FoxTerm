//go:build !server

package clipboard

// #include <glib.h>
import "C"

import "unsafe"

// What GTK calls, on the main thread. It is in a file of its own, because the C code of a file with such
// functions is compiled twice.

//export foxtermClipChanged
func foxtermClipChanged() { board.changed() }

//export foxtermClipRead
func foxtermClipRead(id C.guint64, data unsafe.Pointer, size C.gsize, state C.int) C.int {
	if board.part(uint64(id), unsafe.Slice((*byte)(data), int(size)), int(state)) {
		return 1
	}
	return 0
}

//export foxtermClipWanted
func foxtermClipWanted(offer C.guint64, mime *C.char, task unsafe.Pointer) {
	board.wanted(uint64(offer), C.GoString(mime), task)
}

//export foxtermClipForget
func foxtermClipForget(offer C.guint64) { board.forget(uint64(offer)) }
