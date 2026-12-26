package control

import "golang.org/x/sys/windows"

// errRefused means that nothing listens on the socket.
const errRefused = windows.WSAECONNREFUSED
