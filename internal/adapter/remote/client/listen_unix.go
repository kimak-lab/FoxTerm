//go:build !windows

package client

import "syscall"

// What binding a port fails with.
const (
	errInUse  = syscall.EADDRINUSE
	errDenied = syscall.EACCES
)

// errNoIPv6 are for a computer without ::1: IPv6 is turned off, or the system has none.
var errNoIPv6 = []error{syscall.EADDRNOTAVAIL, syscall.EAFNOSUPPORT}
