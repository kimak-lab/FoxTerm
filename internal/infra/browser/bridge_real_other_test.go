//go:build !linux

package browser

import "testing"

// checkPortsAndSecrets reads /proc, which only Linux has.
func checkPortsAndSecrets(*testing.T, *real, *Session, *controlled) {}
