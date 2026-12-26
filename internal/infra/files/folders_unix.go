//go:build !windows

package files

// listDrives returns nil, because all folders are below "/".
func listDrives() []string { return nil }
