//go:build !windows

package host

// listDrives returns nil, because all folders are below "/".
func listDrives() []string { return nil }
