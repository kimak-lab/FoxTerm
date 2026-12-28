package h3

import (
	"errors"
	"slices"

	"golang.org/x/sys/windows"
)

// passes reports whether sending can work again later. WSAEACCES is what a firewall on this computer causes.
func passes(err error) bool {
	return slices.ContainsFunc([]error{windows.WSAEACCES, windows.WSAENETUNREACH, windows.WSAEHOSTUNREACH, windows.WSAENETDOWN, windows.WSAEHOSTDOWN, windows.WSAEADDRNOTAVAIL, windows.WSAENOBUFS},
		func(e error) bool { return errors.Is(err, e) })
}
