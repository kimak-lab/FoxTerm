//go:build !linux

package lsp

// groupMemory is unknown here, so the memory of a server has no hard limit.
func groupMemory(int) int64 { return 0 }
