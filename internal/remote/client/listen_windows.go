package client

import "golang.org/x/sys/windows"

// What binding a port fails with. Winsock has its own numbers, which syscall.EADDRINUSE and the like
// do not match.
const (
	errInUse  = windows.WSAEADDRINUSE
	errDenied = windows.WSAEACCES
)

// errNoIPv6 are for a computer without ::1: IPv6 is turned off, or the system has none.
var errNoIPv6 = []error{windows.WSAEADDRNOTAVAIL, windows.WSAEAFNOSUPPORT}
