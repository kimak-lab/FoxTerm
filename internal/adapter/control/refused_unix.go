//go:build !windows

package control

import "syscall"

// errRefused means that nothing listens on the socket.
const errRefused = syscall.ECONNREFUSED
