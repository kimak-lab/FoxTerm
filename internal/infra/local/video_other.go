//go:build !linux

package local

// SetupVideo does nothing: only WebKitGTK decodes with GStreamer.
func SetupVideo() {}
