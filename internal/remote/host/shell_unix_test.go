//go:build !windows

package host

const (
	flood    = "yes 0123456789\r" // prints until Ctrl+C
	sayDone  = "echo do''ne\r"    // its output is not in the command
	anyShell = "SHELL=/bin/bash"
)
