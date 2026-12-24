//go:build !windows

package client

const (
	testShell = "/bin/bash"
	flood     = "yes 0123456789\r" // prints until Ctrl+C
)
