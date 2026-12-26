//go:build !linux || server

package ui

import "foxterm/internal/adapter/remote/client"

// Clipboard returns nil: FoxTerm can copy nothing between two computers on this system yet.
func Clipboard() client.LocalClipboard { return nil }
