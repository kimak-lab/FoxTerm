//go:build !linux

package control

// runtimeDir is "": only Linux has a runtime folder, and the socket is in the cache folder elsewhere.
func runtimeDir() string { return "" }
