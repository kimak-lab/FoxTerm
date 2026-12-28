//go:build !windows

package h3

import (
	"errors"
	"slices"
	"syscall"
)

// passes reports whether sending can work again later. EPERM is what a firewall on this computer causes.
func passes(err error) bool {
	return slices.ContainsFunc([]error{syscall.EPERM, syscall.ENETUNREACH, syscall.EHOSTUNREACH, syscall.ENETDOWN, syscall.EHOSTDOWN, syscall.EADDRNOTAVAIL, syscall.ENOBUFS},
		func(e error) bool { return errors.Is(err, e) })
}
