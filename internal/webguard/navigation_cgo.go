//go:build !server && cgo && ((linux && !android) || (darwin && !ios))

package webguard

import "C"

import "runtime"

// The C code of the navigation guards asks this. The declarations of exported functions cannot be in
// the same file as that code.
//
//export foxtermOwnPage
func foxtermOwnPage(address *C.char) C.int {
	if mayNavigate(runtime.GOOS, C.GoString(address)) {
		return 1
	}
	return 0
}
